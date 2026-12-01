package ast

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStringArgSpansLocateLiteralAndContent(t *testing.T) {
	tests := []struct {
		name        string
		src         string
		wantLiteral string
		wantContent string
		wantValue   string
	}{
		{"double quotes", "bazel_dep(name = \"a\", version = \"1.2\")\n", `"1.2"`, "1.2", "1.2"},
		{"single quotes", "bazel_dep(name = 'a', version = '1.2')\n", `'1.2'`, "1.2", "1.2"},
		{"raw string", "bazel_dep(name = \"a\", version = r\"1.2\")\n", `r"1.2"`, "1.2", "1.2"},
		{"triple quotes", "bazel_dep(name = \"a\", version = \"\"\"1.2\"\"\")\n", `"""1.2"""`, "1.2", "1.2"},
		{"multibyte earlier on the line", "# ä\nbazel_dep(repo_name = \"ö\", name = \"a\", version = \"1.2\")\n", `"1.2"`, "1.2", "1.2"},
		{"multi-line call", "bazel_dep(\n    name = \"a\",\n    version = \"1.2\",\n)\n", `"1.2"`, "1.2", "1.2"},
		{"crlf", "bazel_dep(name = \"a\",\r\n    version = \"1.2\")\r\n", `"1.2"`, "1.2", "1.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseContent("MODULE.bazel", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var dep *BazelDep
			for _, s := range res.File.Statements {
				if d, ok := s.(*BazelDep); ok {
					dep = d
				}
			}
			if dep == nil {
				t.Fatalf("no bazel_dep parsed: %v", res.Errors)
			}
			arg := dep.VersionArg
			if arg.IsZero() || arg.Value != tt.wantValue {
				t.Fatalf("VersionArg = %+v", arg)
			}
			if got := tt.src[arg.Literal.Start.Offset:arg.Literal.End.Offset]; got != tt.wantLiteral {
				t.Errorf("literal = %q, want %q", got, tt.wantLiteral)
			}
			if got := tt.src[arg.Content.Start.Offset:arg.Content.End.Offset]; got != tt.wantContent {
				t.Errorf("content = %q, want %q", got, tt.wantContent)
			}
			if arg.Content.Start.Line != arg.Literal.Start.Line || arg.Content.End.Line != arg.Literal.End.Line {
				t.Errorf("content lines %d-%d differ from literal lines %d-%d", arg.Content.Start.Line, arg.Content.End.Line, arg.Literal.Start.Line, arg.Literal.End.Line)
			}
			if got := tt.src[dep.NameArg.Content.Start.Offset:dep.NameArg.Content.End.Offset]; got != "a" && got != "ö" {
				t.Errorf("name content = %q", got)
			}
		})
	}
}

func TestStringArgIsZeroWhenAbsentOrNotALiteral(t *testing.T) {
	src := "VERSION = \"1\"\nmodule(name = \"m\")\nbazel_dep(name = \"a\", version = VERSION)\nbazel_dep(name = \"b\")\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var deps []*BazelDep
	var mod *ModuleDecl
	for _, s := range res.File.Statements {
		switch v := s.(type) {
		case *BazelDep:
			deps = append(deps, v)
		case *ModuleDecl:
			mod = v
		}
	}
	if mod == nil || mod.NameArg.IsZero() || !mod.VersionArg.IsZero() {
		t.Errorf("module NameArg zero=%v VersionArg zero=%v, want literal name and no version", mod.NameArg.IsZero(), mod.VersionArg.IsZero())
	}
	if len(deps) != 2 {
		t.Fatalf("deps = %d, want 2", len(deps))
	}
	for _, d := range deps {
		if d.NameArg.IsZero() || !d.VersionArg.IsZero() {
			t.Errorf("%s: NameArg zero=%v VersionArg zero=%v", d.Name, d.NameArg.IsZero(), d.VersionArg.IsZero())
		}
	}
}

func TestStringArgContentIsRawSourceText(t *testing.T) {
	tests := []struct {
		name, src   string
		wantContent string
		wantValue   string
	}{
		{"escape is not decoded", "bazel_dep(name = \"a\", version = \"1\\x2e0\")\n", `1\x2e0`, "1.0"},
		{"empty string", "bazel_dep(name = \"a\", version = \"\")\n", "", ""},
		{"raw single quotes", "bazel_dep(name = \"a\", version = r'1.0')\n", "1.0", "1.0"},
		{"trailing comment", "bazel_dep(name = \"a\", version = \"1.0\")  # pin\n", "1.0", "1.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseContent("MODULE.bazel", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var dep *BazelDep
			for _, s := range res.File.Statements {
				if d, ok := s.(*BazelDep); ok {
					dep = d
				}
			}
			if dep == nil {
				t.Fatalf("no bazel_dep parsed: %v", res.Errors)
			}
			arg := dep.VersionArg
			if arg.IsZero() || arg.Value != tt.wantValue {
				t.Fatalf("VersionArg = %+v, want value %q", arg, tt.wantValue)
			}
			if got := tt.src[arg.Content.Start.Offset:arg.Content.End.Offset]; got != tt.wantContent {
				t.Errorf("content = %q, want %q", got, tt.wantContent)
			}
		})
	}
}

func TestStringArgColumnsCountRunesAndOffsetsCountBytes(t *testing.T) {
	prefix := "bazel_dep(repo_name = \"ö\", name = \"a\", version = "
	src := prefix + "\"1.2\")\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	dep := res.File.Statements[0].(*BazelDep)
	arg := dep.VersionArg
	wantColumn := utf8.RuneCountInString(prefix) + 1
	if arg.Literal.Start.Column != wantColumn || arg.Content.Start.Column != wantColumn+1 {
		t.Errorf("literal column %d, content column %d; want %d and %d", arg.Literal.Start.Column, arg.Content.Start.Column, wantColumn, wantColumn+1)
	}
	if arg.Literal.Start.Offset != len(prefix) || arg.Content.Start.Offset != len(prefix)+1 {
		t.Errorf("literal offset %d, content offset %d; want %d and %d", arg.Literal.Start.Offset, arg.Content.Start.Offset, len(prefix), len(prefix)+1)
	}
	if len(prefix) == utf8.RuneCountInString(prefix) || !strings.Contains(prefix, "ö") {
		t.Fatal("fixture does not distinguish runes from bytes")
	}
	if arg.Content.End.Column != arg.Content.Start.Column+len("1.2") {
		t.Errorf("content end column %d, want %d", arg.Content.End.Column, arg.Content.Start.Column+len("1.2"))
	}
}
