package gen

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WilkerSL/go-codebuild-tool/internal/dialect"
	"github.com/WilkerSL/go-codebuild-tool/internal/goversion"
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
