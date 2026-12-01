package ast

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"
)

func TestSpanOffsetsSliceTheSource(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"one per line", "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n", []string{`module(name = "m")`, `bazel_dep(name = "a", version = "1")`}},
		{"multi-line call", "module(name = \"m\")\nbazel_dep(\n    name = \"a\",\n    version = \"1\",\n)\n", []string{`module(name = "m")`, "bazel_dep(\n    name = \"a\",\n    version = \"1\",\n)"}},
		{"semicolon joined", "module(name = \"m\"); bazel_dep(name = \"a\", version = \"1\")\n", []string{`module(name = "m")`, `bazel_dep(name = "a", version = "1")`}},
		{"multibyte before the call", "# héllo wörld\nmodule(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n", []string{`module(name = "m")`, `bazel_dep(name = "a", version = "1")`}},
		{"crlf", "module(name = \"m\")\r\nbazel_dep(name = \"a\", version = \"1\")\r\n", []string{`module(name = "m")`, `bazel_dep(name = "a", version = "1")`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseContent("MODULE.bazel", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range res.File.Statements {
				sp := s.Span()
				if sp.Start.Filename != "MODULE.bazel" || sp.End.Filename != "MODULE.bazel" {
					t.Errorf("span filename = %q/%q", sp.Start.Filename, sp.End.Filename)
				}
				got = append(got, tt.src[sp.Start.Offset:sp.End.Offset])
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("spanned text = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSpanColumnCountsRunesWhileOffsetCountsBytes(t *testing.T) {
	prefix := "# ä\nregister_toolchains(\"//ä:all\"); "
	src := prefix + "module(name = \"m\")\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var mod Span
	for _, s := range res.File.Statements {
		if _, ok := s.(*ModuleDecl); ok {
			mod = s.Span()
		}
	}
	lineStart := strings.Index(prefix, "\n") + 1
	wantColumn := utf8.RuneCountInString(prefix[lineStart:]) + 1
	if mod.Start.Line != 2 || mod.Start.Column != wantColumn || mod.Start.Offset != len(prefix) {
		t.Errorf("module start = %+v, want line 2 column %d offset %d", mod.Start, wantColumn, len(prefix))
	}
	if wantColumn == len(prefix)-lineStart+1 {
		t.Fatal("fixture does not distinguish runes from bytes")
	}
}

func TestSpanOffsetsInIncludedFilesAreRelativeToThatFile(t *testing.T) {
	included := "# ünï ö\nbazel_dep(name = \"a\", version = \"1\")\n"
	fsys := fstest.MapFS{
		"MODULE.bazel":   {Data: []byte("# rööt\nmodule(name = \"m\")\ninclude(\"//:x.MODULE.bazel\")\n")},
		"x.MODULE.bazel": {Data: []byte(included)},
	}
	res, err := ParseWithIncludes(context.Background(), fsys, IncludeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, es := range res.Statements {
		dep, ok := es.Statement.(*BazelDep)
		if !ok {
			continue
		}
		found = true
		sp := dep.Span()
		if sp.Start.Filename != "x.MODULE.bazel" {
			t.Errorf("filename = %q, want x.MODULE.bazel", sp.Start.Filename)
		}
		if got := included[sp.Start.Offset:sp.End.Offset]; got != `bazel_dep(name = "a", version = "1")` {
			t.Errorf("spanned text = %q", got)
		}
	}
	if !found {
		t.Fatal("included bazel_dep not found")
	}
}
