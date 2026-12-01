package edit

import (
	"errors"
	"strings"
	"testing"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
)

func TestCommentAboveARemovedStatementIsNotAStatement(t *testing.T) {
	const src = "module(name = \"m\")\n\n# Go\nbazel_dep(name = \"rules_go\", version = \"1\")\n\n# Python\nbazel_dep(name = \"rules_python\", version = \"1\")\n"
	f := parse(t, src)
	for _, name := range []string{"rules_go", "rules_python"} {
		got, err := RemoveStatements([]byte(src), depsNamed(f, name)...)
		if err != nil {
			t.Fatalf("removing %s: %v", name, err)
		}
		want := strings.Replace(src, depLine(name)+"\n", "", 1)
		if string(got) != want {
			t.Errorf("removing %s: got %q, want %q", name, got, want)
		}
	}
}

func depLine(name string) string { return `bazel_dep(name = "` + name + `", version = "1")` }

const threeTags = "go = use_extension(\"@rules_go//go:extensions.bzl\", \"go\")\ngo.download(version = \"1.20\")\ngo.download(version = \"1.21\")\ngo.download(version = \"1.22\")\nuse_repo(go, \"go_sdk\")\n"

func extensionOf(t *testing.T, f *ast.ModuleFile) *ast.UseExtension {
	t.Helper()
	for _, s := range f.Statements {
		if u, ok := s.(*ast.UseExtension); ok {
			return u
		}
	}
	t.Fatal("no use_extension parsed")
	return nil
}

func TestRemoveTagsComparesTheTagNotJustItsPosition(t *testing.T) {
	f := parse(t, threeTags)
	ue := extensionOf(t, f)
	if len(ue.Tags) != 3 {
		t.Fatalf("parsed %d tags, want 3", len(ue.Tags))
	}
	first, err := RemoveTags([]byte(threeTags), "MODULE.bazel", ue.Tags[0])
	if err != nil {
		t.Fatal(err)
	}
	// Tag 1 from the old parse now sits where tag 2's text starts; it must not be removed in its place.
	if got, err := RemoveTags(first, "MODULE.bazel", ue.Tags[1]); !errors.Is(err, ErrStale) || got != nil {
		t.Errorf("stale tag: (%q, %v), want ErrStale", got, err)
	}
	// The same span with a different end is not that tag either.
	bad := ue.Tags[2]
	bad.Pos.End.Offset--
	if _, err := RemoveTags([]byte(threeTags), "MODULE.bazel", bad); !errors.Is(err, ErrStale) {
		t.Errorf("shortened span: error = %v, want ErrStale", err)
	}
}

func TestRemoveExtensionRefusesAStaleExtension(t *testing.T) {
	f := parse(t, extSrc)
	ue := extensionOf(t, f)
	if _, err := RemoveExtension([]byte("# moved\n"+extSrc), f, ue); !errors.Is(err, ErrStale) {
		t.Errorf("error = %v, want ErrStale", err)
	}
}

func TestEditsKeepTheFilenameOfAnIncludedFile(t *testing.T) {
	const src = "bazel_dep(name = \"a\", version = \"1\")\nbazel_dep(name = \"b\", version = \"2\")\n"
	res, err := ast.ParseContent("pkg/x.MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var a ast.Statement
	for _, s := range res.File.Statements {
		if d := s.(*ast.BazelDep); d.Name.String() == "a" {
			a = s
		}
	}
	got, err := RemoveStatements([]byte(src), a)
	if err != nil {
		t.Fatalf("RemoveStatements on an included file: %v", err)
	}
	if want := "bazel_dep(name = \"b\", version = \"2\")\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	dep := a.(*ast.BazelDep)
	if _, err := ReplaceString([]byte(src), dep, dep.VersionArg, "9"); err != nil {
		t.Errorf("ReplaceString on an included file: %v", err)
	}
}

func TestANewParseErrorIsReportedEvenWhenAnOldOneComesLater(t *testing.T) {
	// Line 3 already has an error; replacing the version on line 1 adds one on line 1.
	const src = "bazel_dep(name = \"a\", version = \"1\")\nmodule(name = \"m\")\nbazel_dep(name = \"b\", name = \"c\")\n"
	f := parse(t, src)
	dep := depsNamed(f, "a")[0].(*ast.BazelDep)
	_, err := ReplaceString([]byte(src), dep, dep.VersionArg, "1..0")
	var pe *ast.ParseError
	if !errors.Is(err, ErrInvalidResult) || !errors.As(err, &pe) {
		t.Fatalf("error = %v, want ErrInvalidResult wrapping a parse error", err)
	}
	if pe.Pos.Line != 1 || !strings.Contains(pe.Message, "invalid version") {
		t.Errorf("reported %d:%d %q, want the new error on line 1", pe.Pos.Line, pe.Pos.Column, pe.Message)
	}
}

func TestCheckRemainingRefusesLostOrMergedStatements(t *testing.T) {
	if err := checkRemaining([]string{"a()", "b()"}, []string{"a()", "b()"}); err != nil {
		t.Errorf("equal lists: %v", err)
	}
	for name, got := range map[string][]string{
		"lost":   {"a()"},
		"merged": {"a(); b()"},
		"edited": {"a()", "b(1)"},
	} {
		if err := checkRemaining([]string{"a()", "b()"}, got); !errors.Is(err, ErrInvalidResult) {
			t.Errorf("%s: error = %v, want ErrInvalidResult", name, err)
		}
	}
}

func TestRemovalProperty_CommentsBeforeStatements(t *testing.T) {
	const src = "# one\nbazel_dep(name = \"a\", version = \"1\")  # trailing\n\n# two\n# more\nbazel_dep(name = \"b\", version = \"1\"); bazel_dep(name = \"c\", version = \"1\")\n# three\nbazel_dep(name = \"d\", version = \"1\")\n"
	f := parse(t, src)
	names := []string{"a", "b", "c", "d"}
	for mask := 1; mask < 1<<len(names); mask++ {
		var pick []string
		for i, n := range names {
			if mask&(1<<i) != 0 {
				pick = append(pick, n)
			}
		}
		got, err := RemoveStatements([]byte(src), depsNamed(f, pick...)...)
		if err != nil {
			t.Fatalf("removing %v: %v", pick, err)
		}
		after := parse(t, string(got))
		if len(after.Statements) != len(names)-len(pick) {
			t.Errorf("removing %v left %d statements in %q", pick, len(after.Statements), got)
		}
	}
}

func TestRemoveExtensionRefusesAStaleUnassignedExtension(t *testing.T) {
	// No assignment and no use_repo, so no later check would notice a wrong
	// removal: only the comparison with a fresh parse can.
	const src = "use_extension(\"//:e.bzl\", \"e\")\n"
	f := parse(t, src)
	ue := extensionOf(t, f)
	changed := "bazel_dep(name = \"abcdefghijklmnop\", version = \"1\")\n"
	got, err := RemoveExtension([]byte(changed), f, ue)
	if !errors.Is(err, ErrStale) || got != nil {
		t.Errorf("RemoveExtension on changed source = (%q, %v), want ErrStale", got, err)
	}
}

func TestAppendNamesAnUnparseableSource(t *testing.T) {
	_, parseErr := ast.ParseContent("MODULE.bazel", []byte("bazel_dep("))
	if parseErr == nil {
		t.Fatal("fixture parses")
	}
	_, err := Append([]byte("bazel_dep("), `bazel_dep(name = "a", version = "1")`)
	if err == nil || err.Error() != "the source does not parse: "+parseErr.Error() {
		t.Errorf("error = %v, want %q", err, "the source does not parse: "+parseErr.Error())
	}
	if errors.Is(err, ErrInvalidResult) {
		t.Error("an unparseable source is not the edit's fault")
	}
}
