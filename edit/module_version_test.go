package edit

import (
	"bytes"
	"errors"
	"testing"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
)

func TestSetModuleVersion(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"inline", `module(name = "m")`, `module(name = "m", version = "1.2")`},
		{"trailing comma", `module(name='m',)  # keep`, `module(name='m', version = '1.2',)  # keep`},
		{"more fields", `module(name='m', repo_name = 'repo')`, `module(name='m', version = '1.2', repo_name = 'repo')`},
		{"comment block",
			"module(\n    name = \"lib\",\n    # Leave version unset for overrides.\n)\n",
			"module(\n    name = \"lib\",\n    version = \"1.2\",\n    # Leave version unset for overrides.\n)\n"},
		{"CRLF and inline comment",
			"# café\r\nmodule(\r\n\tname = 'lib',  # café\r\n\tcompatibility_level = 1,\r\n)",
			"# café\r\nmodule(\r\n\tname = 'lib',  # café\r\n\tversion = '1.2',\r\n\tcompatibility_level = 1,\r\n)"},
		{"no comma before comment", "module(\n    name='m'  # keep\n)", "module(\n    name='m',  # keep\n    version = '1.2',\n)"},
		{"name last", `module(compatibility_level=2,name=r"m")`, `module(compatibility_level=2,name=r"m", version = "1.2")`},
		{"replace", `module(name='lib',version = r'''0.1'''); bazel_dep(name='x', version='0.1')`, `module(name='lib',version = r'''1.2'''); bazel_dep(name='x', version='0.1')`},
		{"escaped match", `module(name='lib', version='1\x2e2')`, `module(name='lib', version='1\x2e2')`},
		{"empty literal", `module(name="m",version="")`, `module(name="m",version="1.2")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.src)
			decl := parse(t, tc.src).Statements[0].(*ast.ModuleDecl)
			got, err := SetModuleVersion(src, decl, "1.2")
			if err != nil || string(got) != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
			again := parse(t, string(got)).Statements[0].(*ast.ModuleDecl)
			repeat, err := SetModuleVersion(got, again, "1.2")
			if err != nil || string(repeat) != tc.want {
				t.Fatalf("second edit: %q, %v", repeat, err)
			}
			repeat[0] = '!'
			if string(got) != tc.want || string(src) != tc.src {
				t.Fatal("edit aliases or changes its input")
			}
		})
	}
}

func TestSetModuleVersionRefusesAmbiguity(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"computed", `module(name="m", version = VERSION)`, "module() version must be a string literal"},
		{"expression", `module(name="m", version = "1."+minor)`, "module() version must be a string literal"},
		{"unpacked", `module(name="m", **kwargs)`, "module() requires explicit keyword arguments for a version edit"},
		{"unpacked with version", `module(name="m", version="1.2", **kwargs)`, "module() requires explicit keyword arguments for a version edit"},
		{"missing name", `module()`, "module() needs a literal name to insert a version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decl := parse(t, tc.src).Statements[0].(*ast.ModuleDecl)
			got, err := SetModuleVersion([]byte(tc.src), decl, "1.2")
			if got != nil || err == nil || err.Error() != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestSetModuleVersionChecksSource(t *testing.T) {
	const src = `module(name="m")`
	decl := parse(t, src).Statements[0].(*ast.ModuleDecl)
	for _, tc := range []struct {
		src, version string
		want         error
	}{
		{`module(name="n")`, "1.2", ErrStale},
		{src, `1.2", repo_name="other`, ErrInvalidResult},
		{src, "1..2", ErrInvalidResult},
	} {
		got, err := SetModuleVersion([]byte(tc.src), decl, tc.version)
		if got != nil || !errors.Is(err, tc.want) {
			t.Errorf("got %q, %v, want %v", got, err, tc.want)
		}
	}
}

func FuzzSetModuleVersion(f *testing.F) {
	f.Add([]byte("module(\n    name = \"rules_bz_demo\",\n    version = \"1.2.3\",\n)\n"))
	f.Add([]byte("module(\n  name = 'x',  # keep\n)"))
	f.Fuzz(func(t *testing.T, src []byte) {
		parsed, err := ast.ParseContent("MODULE.bazel", src)
		if err != nil || parsed.HasErrors() || len(parsed.File.Statements) == 0 {
			return
		}
		decl, ok := parsed.File.Statements[0].(*ast.ModuleDecl)
		if !ok {
			return
		}
		before := bytes.Clone(src)
		got, err := SetModuleVersion(src, decl, "1.2")
		if !bytes.Equal(src, before) {
			t.Fatal("input changed")
		}
		if err != nil {
			return
		}
		after, err := ast.ParseContent("MODULE.bazel", got)
		if err != nil || after.HasErrors() || len(after.File.Statements) != len(parsed.File.Statements) {
			t.Fatal("invalid edit")
		}
		updated, ok := after.File.Statements[0].(*ast.ModuleDecl)
		if !ok || updated.Name != decl.Name || updated.VersionArg.Value != "1.2" {
			t.Fatal("wrong declaration after edit")
		}
	})
}
