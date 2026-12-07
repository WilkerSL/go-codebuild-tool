package gen

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/WilkerSL/go-codebuild-tool/internal/contract"
	"github.com/WilkerSL/go-codebuild-tool/internal/dialect"
	"github.com/WilkerSL/go-codebuild-tool/internal/goversion"
	"github.com/WilkerSL/go-codebuild-tool/internal/schema"
	"github.com/WilkerSL/go-codebuild-tool/internal/spec"
)

var dumpWorkspace = flag.String("dump-workspace", "", "write the generated shop workspace to this directory")

func TestGenerateShopWorkspace(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	sources, err := spec.LoadDir(filepath.Join(filepath.Dir(file), "..", "..", "testdata"), "specs/shop")
	if err != nil {
		t.Fatal(err)
	}
	model, diags := spec.Parse(sources)
	if diags.HasErrors() {
		t.Fatal(diags.Error())
	}
	target, _ := goversion.Resolve("1.27.0")
	d, _ := dialect.Get(os.Getenv("CODEBUILD_DUMP_DIALECT"))
	if d == nil {
		d, _ = dialect.Get("sqlite")
	}
	databases := schema.BuildDatabases(model)
	migrations := map[string]bool{}
	for name := range databases {
		migrations[name] = true
	}
	ws, err := GenerateWorkspace(WorkspaceOptions{
		Module:     "example.com/shop",
		GoVersion:  "1.27.0",
		Caps:       target.Caps,
		Dialect:    d,
		Model:      model,
		Pagination: Pagination{DefaultLimit: 50, MaxLimit: 200},
		Contracts:  contract.Build("example.com/shop", model, nil),
		Migrations: migrations,
		Parts:      AllParts(),
	})
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, f := range ws.Files {
		paths[f.Path] = true
	}
	for _, p := range []string{"services/billing/internal/invoices/grpc_gen.go", "services/identity/internal/users/auth_grpc_gen.go", "contracts/billing/v1/billing_grpc.pb.go", "databases/shared/migrations/embed_gen.go", "gateway/internal/invoices/handler_gen.go", "gateway/internal/users/auth_handler_gen.go", "gateway/cmd/devcerts/main_gen.go"} {
		if !paths[p] {
			t.Errorf("missing %s", p)
		}
	}
	for _, f := range ws.Files {
		if f.Path != "services/inventory/internal/stocks/grpc_gen.go" && f.Path != "services/billing/internal/invoices/grpc_gen.go" {
			continue
		}
		_, exists, _ := strings.Cut(string(f.Content), "func (s *GRPCServer) Exists(")
		exists, _, _ = strings.Cut(exists, "\n}\n")
		owned := strings.Contains(f.Path, "invoices")
		if strings.Contains(exists, "grpcx.Authorize(ctx)") != owned || strings.Contains(exists, `"admin"`) {
			t.Errorf("%s: Exists must only require a caller for owned entities and never a role:\n%s", f.Path, exists)
		}
	}
	if *dumpWorkspace == "" {
		return
	}
	for _, f := range ws.Files {
		if f.ServiceMethod != "" {
			continue
		}
		full := filepath.Join(*dumpWorkspace, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, f.Content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, db := range databases {
		dir := "services/" + name + "/migrations"
		if name == schema.SharedDatabase {
			dir = SharedDir + "/migrations"
		}
		diff := schema.Diff(nil, db, schema.DiffOptions{})
		up := d.Migration(diff.Changes, nil, db)
		down := d.Migration(diff.Down(), db, nil)
		for suffix, sql := range map[string]string{".up.sql": up, ".down.sql": down} {
			if err := os.WriteFile(filepath.Join(*dumpWorkspace, filepath.FromSlash(dir), "0001_init"+suffix), []byte(sql), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var use []string
	for _, m := range ws.Modules {
		use = append(use, "./"+m.Dir)
		var b strings.Builder
		b.WriteString("module " + m.Path + "\n\ngo 1.27.0\n\nrequire (\n")
		for _, r := range m.Requires {
			b.WriteString("\t" + r[0] + " " + r[1] + "\n")
		}
		for _, l := range m.Locals {
			b.WriteString("\texample.com/shop/" + l + " v0.0.0\n")
		}
		b.WriteString(")\n")
		for _, l := range m.Locals {
			rel, _ := filepath.Rel(m.Dir, l)
			b.WriteString("\nreplace example.com/shop/" + l + " => " + filepath.ToSlash(rel) + "\n")
		}
		if err := os.WriteFile(filepath.Join(*dumpWorkspace, filepath.FromSlash(m.Dir), "go.mod"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	work := "go 1.27.0\n\nuse (\n\t" + strings.Join(use, "\n\t") + "\n)\n"
	if err := os.WriteFile(filepath.Join(*dumpWorkspace, "go.work"), []byte(work), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Comment and Post both live in the content service and reference User, which lives in
// the identity service and its own database, so both check the reference through the
// identity client. The reference of Comment is nullable.
func TestWorkspaceRemoteReferenceChecks(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	sources, err := spec.LoadDir(filepath.Join(filepath.Dir(file), "..", "..", "testdata"), "specs/social")
	if err != nil {
		t.Fatal(err)
	}
	model, diags := spec.Parse(sources)
	if diags.HasErrors() {
		t.Fatal(diags.Error())
	}
	target, _ := goversion.Resolve("1.27.0")
	d, _ := dialect.Get("sqlite")
	migrations := map[string]bool{}
	for name := range schema.BuildDatabases(model) {
		migrations[name] = true
	}
	ws, err := GenerateWorkspace(WorkspaceOptions{
		Module:     "example.com/social",
		GoVersion:  "1.27.0",
		Caps:       target.Caps,
		Dialect:    d,
		Model:      model,
		Pagination: Pagination{DefaultLimit: 50, MaxLimit: 200},
		Contracts:  contract.Build("example.com/social", model, nil),
		Migrations: migrations,
		Parts:      AllParts(),
	})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, f := range ws.Files {
		if f.Path != "services/content/internal/comments/grpc_gen.go" && f.Path != "services/content/internal/posts/grpc_gen.go" {
			continue
		}
		checked++
		for _, problem := range remoteCheckProblems(t, f.Path, f.Content) {
			t.Errorf("%s: %s", f.Path, problem)
		}
	}
	if checked != 2 {
		t.Fatalf("checked %d gRPC servers of the content service, want 2", checked)
	}
}

// remoteCheckProblems reports the remote reference checks of a generated gRPC server that
// cannot compile: a peer client that is not a field of GRPCServer, a request type from a
// package that is not imported, and a dereference of the string returned by String().
func remoteCheckProblems(t *testing.T, name string, src []byte) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	imported := map[string]bool{}
	for _, imp := range f.Imports {
		if imp.Name != nil {
			imported[imp.Name.Name] = true
			continue
		}
		p, _ := strconv.Unquote(imp.Path.Value)
		imported[path.Base(p)] = true
	}
	fields := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "GRPCServer" {
			return true
		}
		if st, ok := ts.Type.(*ast.StructType); ok {
			for _, field := range st.Fields.List {
				for _, id := range field.Names {
					fields[id.Name] = true
				}
			}
		}
		return false
	})
	text := func(n ast.Node) string {
		return string(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset])
	}
	var problems []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			method, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Exists" {
				return true
			}
			client, ok := method.X.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if recv, ok := client.X.(*ast.Ident); !ok || recv.Name != "s" {
				return true
			}
			if !fields[client.Sel.Name] {
				problems = append(problems, fmt.Sprintf("line %d calls s.%s, which is not a field of GRPCServer", fset.Position(n.Pos()).Line, client.Sel.Name))
			}
			for _, arg := range n.Args {
				ref, ok := arg.(*ast.UnaryExpr)
				if !ok {
					continue
				}
				lit, ok := ref.X.(*ast.CompositeLit)
				if !ok {
					continue
				}
				if typ, ok := lit.Type.(*ast.SelectorExpr); ok {
					if pkg, ok := typ.X.(*ast.Ident); ok && !imported[pkg.Name] {
						problems = append(problems, fmt.Sprintf("line %d uses %s, but %s is not imported", fset.Position(n.Pos()).Line, text(typ), pkg.Name))
					}
				}
			}
		case *ast.StarExpr:
			call, ok := n.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			if method, ok := call.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "String" {
				problems = append(problems, fmt.Sprintf("line %d dereferences the string returned by String(): %s", fset.Position(n.Pos()).Line, text(n)))
			}
		}
		return true
	})
	return problems
}
