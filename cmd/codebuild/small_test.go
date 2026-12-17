package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func noteSpec(marker string) string {
	tag := ""
	if marker != "" {
		tag = "\t_    struct{} `gen:\"" + marker + "\"`\n"
	}
	return "//go:build ignore\n\npackage specs\n\ntype Note struct {\n" + tag + "\tID   int64  `gen:\"pk,auto\"`\n\tText string `gen:\"required\"`\n}\n"
}

// uuidSpec is a spec file that imports uuid, with its struct tags quoted with
// ' instead of a backtick.
func uuidSpec(body string) string {
	return "//go:build ignore\n\npackage specs\n\nimport \"github.com/google/uuid\"\n\n" + strings.ReplaceAll(body, "'", "`")
}

// referenceSpecs combine optional, unique and omitted fields with references
// in ways the golden projects do not.
var referenceSpecs = map[string]string{
	"files.go": uuidSpec(`type File struct {
	ID          uuid.UUID 'gen:"pk,auto"'
	Name        string    'gen:"required,notempty,max=120"'
	StoragePath *string   'gen:"max=500,unique"'
}
`),
	"threads.go": uuidSpec(`type Thread struct {
	_     struct{}  'gen:"softdelete"'
	ID    uuid.UUID 'gen:"pk,auto"'
	Title string    'gen:"required,notempty,max=120"'
}
`),
	"messages.go": uuidSpec(`type Message struct {
	_               struct{}   'gen:"softdelete"'
	ID              uuid.UUID  'gen:"pk,auto"'
	ThreadID        uuid.UUID  'gen:"rel=belongs_to:Thread,ondelete=cascade,omit=update"'
	ReplyToID       *uuid.UUID 'gen:"rel=belongs_to:Message,ondelete=setnull,omit=update"'
	ForwardedFromID *uuid.UUID 'gen:"rel=belongs_to:Message,ondelete=setnull,omit=create"'
	Body            string     'gen:"required,notempty,max=2000"'
}
`),
}

// The golden projects all have routes that write; these are the projects at
// the other end, which the wiring must not assume anything about, and
// combinations of markers that the golden projects leave out.
func TestEndToEndSmallProjects(t *testing.T) {
	if testing.Short() {
		t.Skip("the end-to-end test downloads modules and builds generated projects")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not available")
	}
	bin := buildTool(t)
	projects := []struct {
		name  string
		specs map[string]string
		args  []string
	}{
		{name: "no-specs"},
		{name: "no-specs-minimal", args: []string{"--minimal"}},
		{name: "noroutes", specs: map[string]string{"notes.go": noteSpec("noroutes")}},
		{name: "readonly", specs: map[string]string{"notes.go": noteSpec("readonly")}},
		{name: "routes", specs: map[string]string{"notes.go": noteSpec("")}},
		{name: "references", specs: referenceSpecs},
	}
	for _, p := range projects {
		t.Run(p.name, func(t *testing.T) {
			dir := t.TempDir()
			if len(p.specs) > 0 {
				if err := os.MkdirAll(filepath.Join(dir, "specs"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for name, spec := range p.specs {
				if err := os.WriteFile(filepath.Join(dir, "specs", name), []byte(spec), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			args := append([]string{"build", "--starter", "--module", "example.com/small", "--dialect", "sqlite"}, p.args...)
			command(t, dir, nil, bin, args...)
			command(t, dir, nil, "go", "mod", "tidy")
			command(t, dir, nil, "go", "build", "./...")
			command(t, dir, nil, "go", "vet", "./...")
			command(t, dir, nil, "go", "test", "-count=1", "./...")
		})
	}
}

// TestKnownVulnerabilities scans what a new project actually depends on, which
// the pinned versions decide. New advisories appear without any commit, so CI
// also runs it on a schedule.
func TestKnownVulnerabilities(t *testing.T) {
	if os.Getenv("CODEBUILD_CHECK_VULNS") != "1" {
		t.Skip("set CODEBUILD_CHECK_VULNS=1 to run govulncheck on generated projects and workspaces")
	}
	const govulncheck = "golang.org/x/vuln/cmd/govulncheck@latest"
	bin := buildTool(t)
	for _, dialect := range listFromEnv("CODEBUILD_E2E_DIALECTS", []string{"postgres", "sqlserver", "mysql", "sqlite"}) {
		t.Run("project/"+dialect, func(t *testing.T) {
			dir := t.TempDir()
			copyDir(t, filepath.Join(repoRoot(t), "testdata", "specs", "saas"), filepath.Join(dir, "specs"))
			command(t, dir, nil, bin, "build", "--starter", "--module", "example.com/saas", "--dialect", dialect)
			command(t, dir, nil, "go", "mod", "tidy")
			command(t, dir, nil, "go", "run", govulncheck, "./...")
		})
		t.Run("workspace/"+dialect, func(t *testing.T) {
			dir := t.TempDir()
			copyDir(t, filepath.Join(repoRoot(t), "testdata", "specs", "shop"), filepath.Join(dir, "specs"))
			command(t, dir, nil, bin, "build", "--starter", "--module", "example.com/shop", "--dialect", dialect)
			for _, m := range workspaceModules {
				command(t, filepath.Join(dir, filepath.FromSlash(m)), nil, "go", "mod", "tidy")
			}
			for _, m := range workspaceModules {
				command(t, filepath.Join(dir, filepath.FromSlash(m)), nil, "go", "run", govulncheck, "./...")
			}
		})
	}
}
