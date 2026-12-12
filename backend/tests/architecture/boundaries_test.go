// Package architecture checks the feature boundaries in docs/code-organization.md.
package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const internalPath = "github.com/runkora/kora/backend/internal/"

func TestFeatureBoundaries(t *testing.T) {
	checkBoundaries(t, os.DirFS("../../internal"), t.Errorf)
}

// Scan production sources across build tags. Imports and declarations suffice,
// so the check needs neither a platform-specific build nor external tools.
func checkBoundaries(t *testing.T, root fs.FS, report func(string, ...any)) {
	t.Helper()
	fset := token.NewFileSet()
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "testdata" {
			return fs.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		src, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		mode := parser.ImportsOnly | parser.SkipObjectResolution
		if strings.Contains(string(src), "Repository") {
			mode = parser.SkipObjectResolution
		}
		file, err := parser.ParseFile(fset, name, src, mode)
		if err != nil {
			return err
		}
		owner, _, _ := strings.Cut(name, "/")
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			rel, internal := strings.CutPrefix(imp, internalPath)
			target, _, _ := strings.Cut(rel, "/")
			if !internal || owner == target || target == "platform" {
				continue
			}
			// Both packages implement the egress-gateway binary.
			if path.Dir(name) == "egressgw" && rel == "credentials" {
				continue
			}
			report("%s: %s imports %s across feature boundaries. Share contracts through internal/platform or wire dependencies in cmd", fset.Position(spec.Pos()), owner, rel)
		}
		// Top-level feature packages reserve Repository for their wiring union.
		// Nested stores (e.g. policyservice/grants) have separate role contracts.
		if path.Dir(name) != owner || owner == "platform" {
			return nil
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			for _, field := range fn.Type.Params.List {
				id, ok := ast.Unparen(field.Type).(*ast.Ident)
				if ok && id.Name == "Repository" {
					report("%s: %s takes the feature Repository. Declare a consumer interface with only the methods called, as in internal/example/service.go", fset.Position(id.Pos()), fn.Name.Name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"agents/service.go", "import other \"" + internalPath + "triggers/worker\"", "across feature boundaries"},
		{"platform/lib.go", "import `" + internalPath + "agents`", "across feature boundaries"},
		{"egressgw/service.go", "import \"" + internalPath + "credentials\"", ""},
		{"egressgw/service.go", "import \"" + internalPath + "credentials/adapters\"", "across feature boundaries"},
		{"credentials/service.go", "import \"" + internalPath + "egressgw\"", "across feature boundaries"},
		{"agents/service.go", "import \"" + internalPath + "platform/api\"", ""},
		{"agents/sub/service.go", "import \"" + internalPath + "agents/model\"", ""},
		{"agents/service.go", "func New(x int, repo Repository) {}", "takes the feature Repository"},
		{"agents/service.go", "func (s *Service) Set(repo (Repository)) {}", "takes the feature Repository"},
		{"agents/service.go", "func New(x userStore) Repository { return nil }", ""},
		{"agents/service_test.go", "func fake(repo Repository) {}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := fstest.MapFS{tc.name: {Data: []byte("package fixture\n" + tc.src)}}
			var got []string
			checkBoundaries(t, root, func(format string, args ...any) { got = append(got, format) })
			if tc.want == "" && len(got) == 0 {
				return
			}
			if tc.want == "" || len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Errorf("%s: got %v, want %q", tc.src, got, tc.want)
			}
		})
	}
}
