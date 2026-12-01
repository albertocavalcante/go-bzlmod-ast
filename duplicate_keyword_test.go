package ast

import "testing"

func TestRepeatedKeywordArgumentIsAParseError(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string // exact message, at the line and column below
		line    int
		column  int
	}{
		{"bazel_dep name", "bazel_dep(name = \"a\", version = \"1\", name = \"b\")\n", `bazel_dep: duplicate keyword argument: name`, 1, 38},
		{"bazel_dep version", "bazel_dep(name = \"a\", version = \"1\", version = \"2\")\n", `bazel_dep: duplicate keyword argument: version`, 1, 38},
		{"module", "module(name = \"m\", name = \"n\")\n", `module: duplicate keyword argument: name`, 1, 20},
		{"override", "git_override(module_name = \"a\", remote = \"r\", commit = \"c\", commit = \"d\")\n", `git_override: duplicate keyword argument: commit`, 1, 61},
		{"use_extension assigned", "go = use_extension(\"//:e.bzl\", \"e\", dev_dependency = True, dev_dependency = False)\n", `use_extension: duplicate keyword argument: dev_dependency`, 1, 60},
		{"tag call", "go.download(version = \"1\", version = \"2\")\n", `go.download: duplicate keyword argument: version`, 1, 28},
		{"literal ** dict collides with a keyword", "bazel_dep(name = \"a\", **{\"name\": \"b\"})\n", `bazel_dep: duplicate keyword argument: name`, 1, 26},
		{"literal ** dict repeats its own key", "bazel_dep(**{\"name\": \"a\", \"name\": \"b\"})\n", `bazel_dep: duplicate keyword argument: name`, 1, 27},
		{"second line", "module(name = \"m\")\nbazel_dep(\n    name = \"a\",\n    name = \"b\",\n)\n", `bazel_dep: duplicate keyword argument: name`, 4, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseContent("MODULE.bazel", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != 1 {
				t.Fatalf("errors = %v, want exactly one", res.Errors)
			}
			e := res.Errors[0]
			if e.Message != tt.wantErr || e.Pos.Line != tt.line || e.Pos.Column != tt.column {
				t.Errorf("error = %q at %d:%d, want %q at %d:%d", e.Message, e.Pos.Line, e.Pos.Column, tt.wantErr, tt.line, tt.column)
			}
			for _, s := range res.File.Statements {
				switch s.(type) {
				case *BazelDep, *UseExtension, *SingleVersionOverride, *GitOverride, *ExtensionTagCall:
					t.Errorf("statement %T was kept despite the repeated keyword", s)
				}
			}
		})
	}
}

func TestDistinctKeywordsAndExpansionsAreNotRepeats(t *testing.T) {
	src := "bazel_dep(name = \"a\", version = \"1\", repo_name = \"b\")\nbazel_dep(**{\"name\": \"c\", \"version\": \"1\"})\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Errors {
		if e.Message == `bazel_dep: duplicate keyword argument: name` {
			t.Errorf("unexpected repeat error: %v", e)
		}
	}
}
