package edit

import (
	"errors"
	"strings"
	"testing"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
)

func parse(t *testing.T, src string) *ast.ModuleFile {
	t.Helper()
	res, err := ast.ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return res.File
}

// depsNamed returns the bazel_dep statements called names, in source order.
func depsNamed(f *ast.ModuleFile, names ...string) []ast.Statement {
	var out []ast.Statement
	for _, s := range f.Statements {
		if d, ok := s.(*ast.BazelDep); ok {
			for _, n := range names {
				if d.Name.String() == n {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

func TestRemoveStatements(t *testing.T) {
	const mod = "module(name = \"m\")\n"
	tests := []struct {
		name   string
		src    string
		remove []string
		want   string
	}{
		{"alone on its line", mod + "bazel_dep(name = \"a\", version = \"1\")\nbazel_dep(name = \"b\", version = \"2\")\n", []string{"a"}, mod + "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"trailing comment goes with it", mod + "bazel_dep(name = \"a\", version = \"1\")  # why\nbazel_dep(name = \"b\", version = \"2\")\n", []string{"a"}, mod + "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"comment on the previous line stays", mod + "# keep\nbazel_dep(name = \"a\", version = \"1\")\n", []string{"a"}, mod + "# keep\n"},
		{"multi-line call", mod + "bazel_dep(\n    name = \"a\",\n    version = \"1\",\n)\nbazel_dep(name = \"b\", version = \"2\")\n", []string{"a"}, mod + "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"crlf", "module(name = \"m\")\r\nbazel_dep(name = \"a\", version = \"1\")\r\nbazel_dep(name = \"b\", version = \"2\")\r\n", []string{"a"}, "module(name = \"m\")\r\nbazel_dep(name = \"b\", version = \"2\")\r\n"},
		{"missing final newline stays missing", mod + "bazel_dep(name = \"a\", version = \"1\")", []string{"a"}, "module(name = \"m\")"},
		{"semicolon: first of two", mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\")\n", []string{"a"}, mod + "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"semicolon: last of two", mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\")\n", []string{"b"}, mod + "bazel_dep(name = \"a\", version = \"1\")\n"},
		{"semicolon: middle of three", mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\"); bazel_dep(name = \"c\", version = \"3\")\n", []string{"b"}, mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"c\", version = \"3\")\n"},
		{"semicolon: both of two removes the line", mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\")\nbazel_dep(name = \"c\", version = \"3\")\n", []string{"a", "b"}, mod + "bazel_dep(name = \"c\", version = \"3\")\n"},
		{"semicolon: trailing separator", mod + "bazel_dep(name = \"a\", version = \"1\");\nbazel_dep(name = \"b\", version = \"2\")\n", []string{"a"}, mod + "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"semicolon in order b then a", mod + "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\")\n", []string{"b", "a"}, mod},
		{"two statements on separate lines", mod + "bazel_dep(name = \"a\", version = \"1\")\nbazel_dep(name = \"b\", version = \"2\")\n", []string{"a", "b"}, mod},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := parse(t, tt.src)
			got, err := RemoveStatements([]byte(tt.src), depsNamed(f, tt.remove...)...)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestRemoveStatementsRemovesTheAssignmentOfAnExtension(t *testing.T) {
	src := "module(name = \"m\")\ngo =  use_extension(\"@rules_go//go:extensions.bzl\", \"go\")\nhttp = use_repo_rule(\"@bazel_tools//tools/build_defs/repo:http.bzl\", \"http_archive\")\nbazel_dep(name = \"a\", version = \"1\")\n"
	f := parse(t, src)
	var stmts []ast.Statement
	for _, s := range f.Statements {
		switch s.(type) {
		case *ast.UseExtension, *ast.UseRepoRule:
			stmts = append(stmts, s)
		}
	}
	if len(stmts) != 2 {
		t.Fatalf("parsed %d assigned statements, want 2", len(stmts))
	}
	got, err := RemoveStatements([]byte(src), stmts...)
	if err != nil {
		t.Fatal(err)
	}
	if want := "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRemoveStatementsRejectsStaleSpans(t *testing.T) {
	src := "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n"
	f := parse(t, src)
	_, err := RemoveStatements([]byte("module(name = \"m\")\n"), depsNamed(f, "a")...)
	if !errors.Is(err, ErrStale) {
		t.Errorf("error = %v, want ErrStale", err)
	}
}

func TestReplaceStringKeepsQuoting(t *testing.T) {
	tests := []struct {
		src, want string
	}{
		{"bazel_dep(name = \"a\", version = \"1\")\n", "bazel_dep(name = \"a\", version = \"2.0\")\n"},
		{"bazel_dep(name = 'a', version = '1')\n", "bazel_dep(name = 'a', version = '2.0')\n"},
		{"bazel_dep(name = \"a\", version = r\"1\")\n", "bazel_dep(name = \"a\", version = r\"2.0\")\n"},
		{"bazel_dep(name = \"a\", version = \"\"\"1\"\"\")\n", "bazel_dep(name = \"a\", version = \"\"\"2.0\"\"\")\n"},
		{"# ä\r\nbazel_dep(\r\n    name = \"a\",\r\n    version = \"1\",  # pin\r\n)\r\n", "# ä\r\nbazel_dep(\r\n    name = \"a\",\r\n    version = \"2.0\",  # pin\r\n)\r\n"},
	}
	for _, tt := range tests {
		f := parse(t, tt.src)
		dep := depsNamed(f, "a")[0].(*ast.BazelDep)
		got, err := ReplaceString([]byte(tt.src), dep, dep.VersionArg, "2.0")
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestReplaceStringReplacesEscapedContent(t *testing.T) {
	src := "bazel_dep(name = \"a\", version = \"1\\x2e0\")\n"
	f := parse(t, src)
	dep := depsNamed(f, "a")[0].(*ast.BazelDep)
	got, err := ReplaceString([]byte(src), dep, dep.VersionArg, "2.0")
	if err != nil {
		t.Fatal(err)
	}
	if want := "bazel_dep(name = \"a\", version = \"2.0\")\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReplaceStringRefusals(t *testing.T) {
	src := "bazel_dep(name = \"a\", version = \"1\")\nbazel_dep(name = \"b\", version = VERSION)\n"
	f := parse(t, src)
	a := depsNamed(f, "a")[0].(*ast.BazelDep)
	b := depsNamed(f, "b")[0].(*ast.BazelDep)

	for _, bad := range []string{"1\"", "1'", "1\\", "1\n", "1\x00", "1\x7f"} {
		if _, err := ReplaceString([]byte(src), a, a.VersionArg, bad); err == nil {
			t.Errorf("value %q was accepted", bad)
		}
	}
	if _, err := ReplaceString([]byte(src), b, b.VersionArg, "2"); err == nil || !strings.Contains(err.Error(), "not a string literal") {
		t.Errorf("non-literal version: error = %v", err)
	}
	if _, err := ReplaceString([]byte(strings.Replace(src, `"1"`, `"9"`, 1)), a, a.VersionArg, "2"); !errors.Is(err, ErrStale) {
		t.Errorf("changed source: error = %v, want ErrStale", err)
	}
}

func TestAppend(t *testing.T) {
	tests := []struct {
		name, src, want string
		add             []string
	}{
		{"lf", "module(name = \"m\")\n", "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n", []string{`bazel_dep(name = "a", version = "1")`}},
		{"crlf", "module(name = \"m\")\r\n", "module(name = \"m\")\r\nbazel_dep(name = \"a\", version = \"1\")\r\n", []string{`bazel_dep(name = "a", version = "1")`}},
		{"missing final newline stays missing", "module(name = \"m\")", "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")", []string{`bazel_dep(name = "a", version = "1")`}},
		{"empty source", "", "bazel_dep(name = \"a\", version = \"1\")\n", []string{`bazel_dep(name = "a", version = "1")`}},
		{"several", "module(name = \"m\")\n", "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\nbazel_dep(name = \"b\", version = \"2\")\n", []string{`bazel_dep(name = "a", version = "1")`, `bazel_dep(name = "b", version = "2")`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Append([]byte(tt.src), tt.add...)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAppendRefusesInvalidResult(t *testing.T) {
	if _, err := Append([]byte("module(name = \"m\")\n"), "bazel_dep(name = "); !errors.Is(err, ErrInvalidResult) {
		t.Errorf("error = %v, want ErrInvalidResult", err)
	}
}

func TestDetectEOL(t *testing.T) {
	for src, want := range map[string]string{"": "\n", "a": "\n", "a\n": "\n", "a\r\nb\r\n": "\r\n", "a\r\nb\nc\n": "\n"} {
		if got := DetectEOL([]byte(src)); got != want {
			t.Errorf("DetectEOL(%q) = %q, want %q", src, got, want)
		}
	}
}
