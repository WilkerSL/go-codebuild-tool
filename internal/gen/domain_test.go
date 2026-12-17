package gen

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WilkerSL/go-codebuild-tool/internal/contract"
	"github.com/WilkerSL/go-codebuild-tool/internal/dialect"
	"github.com/WilkerSL/go-codebuild-tool/internal/goversion"
	"github.com/WilkerSL/go-codebuild-tool/internal/naming"
	"github.com/WilkerSL/go-codebuild-tool/internal/schema"
	"github.com/WilkerSL/go-codebuild-tool/internal/spec"
)

// generateSpecs generates a Go 1.27 project from one spec per domain, whose
// struct tags are quoted with ' instead of a backtick, and returns its files
// by path.
func generateSpecs(t *testing.T, dialectName string, specs map[string]string) map[string]string {
	t.Helper()
	var sources []spec.Source
	for _, name := range slices.Sorted(maps.Keys(specs)) {
		body := "//go:build ignore\n\npackage specs\n\nimport \"github.com/google/uuid\"\n\n" + strings.ReplaceAll(specs[name], "'", "`")
		sources = append(sources, spec.Source{Name: "specs/" + name + ".go", Content: []byte(body)})
	}
	model, diags := spec.Parse(sources)
	if diags.HasErrors() {
		t.Fatal(diags.Error())
	}
	target, err := goversion.Resolve("1.27.0")
	if err != nil {
		t.Fatal(err)
	}
	d, err := dialect.Get(dialectName)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Generate(Options{Module: "example.com/app", GoVersion: "1.27.0", Caps: target.Caps, Dialect: d, Model: model,
		Pagination: Pagination{DefaultLimit: 20, MaxLimit: 100}, HasMigrations: true})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range files {
		out[f.Path] = string(f.Content)
	}
	return out
}

// funcBody returns the generated code from signature to the end of its
// function.
func funcBody(t *testing.T, src, signature string) string {
	t.Helper()
	_, body, ok := strings.Cut(src, signature)
	if !ok {
		t.Fatalf("no %s in:\n%s", signature, src)
	}
	body, _, _ = strings.Cut(body, "\n}\n")
	return body
}

func TestOptionalUniqueFieldIsSetForTheFilteredList(t *testing.T) {
	files := generateSpecs(t, "postgres", map[string]string{
		"files": `type File struct {
	ID          uuid.UUID 'gen:"pk,auto"'
	Name        string    'gen:"required,notempty,max=120"'
	StoragePath *string   'gen:"max=500,unique"'
}`,
	})
	src := files["internal/files/repository_gen_test.go"]
	if input := funcBody(t, src, "func fixtureFileInput("); !strings.Contains(input, "StoragePath: new(string(fixtureString(16))),") {
		t.Errorf("the input fixture leaves the optional unique field unset, so listing by it finds nothing:\n%s", input)
	}
	if crud := funcBody(t, src, "func TestRepositoryCRUD("); !strings.Contains(crud, "files.ListParams{Limit: 10, StoragePath: created.StoragePath}") {
		t.Errorf("the CRUD test does not list by the optional unique field as a *string:\n%s", crud)
	}
}

// messageSpecs are threads of soft-deleted messages whose references are left
// out of the create or the update input, as a pointer and as a value.
var messageSpecs = map[string]string{
	"threads": `type Thread struct {
	_     struct{}  'gen:"softdelete"'
	ID    uuid.UUID 'gen:"pk,auto"'
	Title string    'gen:"required,notempty,max=120"'
}`,
	"messages": `type Message struct {
	_               struct{}   'gen:"softdelete"'
	ID              uuid.UUID  'gen:"pk,auto"'
	ThreadID        uuid.UUID  'gen:"rel=belongs_to:Thread,ondelete=cascade,omit=update"'
	ReplyToID       *uuid.UUID 'gen:"rel=belongs_to:Message,ondelete=setnull,omit=update"'
	ForwardedFromID *uuid.UUID 'gen:"rel=belongs_to:Message,ondelete=setnull,omit=create"'
	Body            string     'gen:"required,notempty,max=2000"'
}`,
}

func TestOmittedReferencesAreLeftOutOfTheirOperation(t *testing.T) {
	files := generateSpecs(t, "postgres", messageSpecs)
	repo := files["internal/messages/repository_gen.go"]
	dto := files["internal/messages/dto_gen.go"]
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(files[OpenAPIPath]), &doc); err != nil {
		t.Fatal(err)
	}
	for _, op := range []struct {
		signature, input, schema string
		in, out                  []string
	}{
		{"func (r *Repository) Create(", "type CreateInput struct {", "MessageCreate", []string{"ThreadID", "ReplyToID"}, []string{"ForwardedFromID"}},
		{"func (r *Repository) Update(", "type UpdateInput struct {", "MessageUpdate", []string{"ForwardedFromID"}, []string{"ThreadID", "ReplyToID"}},
	} {
		body := funcBody(t, repo, op.signature)
		input := funcBody(t, dto, op.input)
		properties := doc.Components.Schemas[op.schema].Properties
		for _, name := range op.in {
			if !strings.Contains(body, "in."+name) || !strings.Contains(input, name) || properties[naming.LowerCamel(name)] == nil {
				t.Errorf("%s does not check, take or document %s:\n%s", op.signature, name, body)
			}
		}
		for _, name := range op.out {
			if strings.Contains(body, "in."+name) || strings.Contains(input, name) || properties[naming.LowerCamel(name)] != nil {
				t.Errorf("%s checks, takes or documents %s, which its input leaves out:\n%s", op.signature, name, body)
			}
		}
	}
}

func TestOmittedRemoteReferencesAreLeftOutOfTheirOperation(t *testing.T) {
	opts := specOptions(t, "shop", "example.com/shop", func(s *spec.Source) {
		s.Content = []byte(strings.Replace(string(s.Content), `gen:"rel=belongs_to:Product"`, `gen:"rel=belongs_to:Product,omit=update"`, 1))
	})
	migrations := map[string]bool{}
	for name := range schema.BuildDatabases(opts.Model) {
		migrations[name] = true
	}
	ws, err := GenerateWorkspace(WorkspaceOptions{
		Module: opts.Module, GoVersion: opts.GoVersion, Caps: opts.Caps, Dialect: opts.Dialect, Model: opts.Model,
		Pagination: opts.Pagination, Contracts: contract.Build(opts.Module, opts.Model, nil), Migrations: migrations,
	})
	if err != nil {
		t.Fatal(err)
	}
	var src string
	for _, f := range ws.Files {
		if f.Path == "services/billing/internal/invoiceitems/grpc_gen.go" {
			src = string(f.Content)
		}
	}
	if body := funcBody(t, src, "func (s *GRPCServer) Create("); !strings.Contains(body, "in.ProductID") {
		t.Errorf("Create does not check the product:\n%s", body)
	}
	for _, signature := range []string{"func (s *GRPCServer) Update(", "func (s *GRPCServer) Patch("} {
		if body := funcBody(t, src, signature); strings.Contains(body, "in.ProductID") {
			t.Errorf("%s checks the product, which its input leaves out:\n%s", signature, body)
		}
	}
}

func TestSoftDeleteKeepsSetNullReferences(t *testing.T) {
	specs := maps.Clone(messageSpecs)
	specs["attachments"] = `type Attachment struct {
	ID        uuid.UUID 'gen:"pk,auto"'
	MessageID uuid.UUID 'gen:"rel=belongs_to:Message"'
}`
	for _, name := range dialect.Names() {
		if name == "sqlserver" {
			continue // SQL Server rejects the self-referencing setnull keys of these specs.
		}
		t.Run(name, func(t *testing.T) {
			files := generateSpecs(t, name, specs)
			queries := files["internal/messages/queries_gen.go"]
			repo := files["internal/messages/repository_gen.go"]
			if strings.Contains(queries, "= NULL") {
				t.Errorf("the soft delete of a message clears the references to it:\n%s", queries)
			}
			if body := funcBody(t, repo, "func (r *Repository) Delete("); !strings.Contains(body, "restrictAttachmentsMessageIDQuery") {
				t.Errorf("the soft delete of a message no longer counts the attachments that restrict it:\n%s", body)
			}
			body := funcBody(t, repo, "func (r *Repository) Update(")
			if !strings.Contains(body, "r.reference(ctx, keptForwardedFromIDQuery,") || !strings.Contains(queries, "const keptForwardedFromIDQuery") {
				t.Errorf("an update cannot keep the reference a message already has to a deleted one:\n%s", body)
			}
		})
	}
}
