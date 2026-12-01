package edit

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
)

func TestStaleSpansFromAnEarlierParseAreRefused(t *testing.T) {
	const src = "bazel_dep(name = \"aa\", version = \"1\")\nbazel_dep(name = \"bb\", version = \"1\")\nbazel_dep(name = \"cc\", version = \"1\")\n"
	f := parse(t, src)
	first, err := RemoveStatements([]byte(src), depsNamed(f, "aa")...)
	if err != nil {
		t.Fatal(err)
	}
	// bb's old span now covers cc's text; it must not be removed in its place.
	if got, err := RemoveStatements(first, depsNamed(f, "bb")...); !errors.Is(err, ErrStale) || got != nil {
		t.Errorf("RemoveStatements with a stale span = (%q, %v), want ErrStale", got, err)
	}
	swapped := "bazel_dep(name = \"bb\", version = \"1\")\nbazel_dep(name = \"aa\", version = \"1\")\nbazel_dep(name = \"cc\", version = \"1\")\n"
	if _, err := RemoveStatements([]byte(swapped), depsNamed(f, "aa")...); !errors.Is(err, ErrStale) {
		t.Errorf("swapped lines: error = %v, want ErrStale", err)
	}
}

func TestReplaceStringChecksTheOwnerAndTheLiteral(t *testing.T) {
	const src = "bazel_dep(name = \"aa\", version = \"1\")\nbazel_dep(name = \"cc\", version = \"1\")\n"
	f := parse(t, src)
	aa := depsNamed(f, "aa")[0].(*ast.BazelDep)
	cc := depsNamed(f, "cc")[0].(*ast.BazelDep)
	removed, err := RemoveStatements([]byte(src), aa)
	if err != nil {
		t.Fatal(err)
	}
	// Same value, now at aa's old offsets inside a different statement.
	if _, err := ReplaceString(removed, aa, aa.VersionArg, "2"); !errors.Is(err, ErrStale) {
		t.Errorf("owner no longer there: error = %v, want ErrStale", err)
	}
	// cc moved; its span from the first parse is stale too.
	if _, err := ReplaceString(removed, cc, cc.VersionArg, "2"); !errors.Is(err, ErrStale) {
		t.Errorf("owner moved: error = %v, want ErrStale", err)
	}

	esc := "bazel_dep(name = \"aa\", version = \"1\\x2e0\")\n"
	g := parse(t, esc)
	dep := depsNamed(g, "aa")[0].(*ast.BazelDep)
	changed := strings.Replace(esc, `\x2e0`, `\x2e9`, 1)
	if _, err := ReplaceString([]byte(changed), dep, dep.VersionArg, "2"); !errors.Is(err, ErrStale) {
		t.Errorf("changed escaped content: error = %v, want ErrStale", err)
	}
}

func TestReplaceStringRefusesTamperedSpans(t *testing.T) {
	const src = "bazel_dep(name = \"aa\", version = \"1.0\")\n"
	f := parse(t, src)
	dep := depsNamed(f, "aa")[0].(*ast.BazelDep)
	tests := map[string]func(a *ast.StringArg){
		"content starts at the literal":    func(a *ast.StringArg) { a.Content.Start.Offset = a.Literal.Start.Offset },
		"content ends at the literal":      func(a *ast.StringArg) { a.Content.End.Offset = a.Literal.End.Offset },
		"content ends past the source":     func(a *ast.StringArg) { a.Content.End.Offset = len(src) + 5; a.Literal.End.Offset = len(src) + 6 },
		"content ends before it starts":    func(a *ast.StringArg) { a.Content.End.Offset = a.Content.Start.Offset - 1 },
		"literal outside the owner":        func(a *ast.StringArg) { a.Literal.Start.Offset = 0 },
		"literal does not decode to value": func(a *ast.StringArg) { a.Value = "9" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			arg := dep.VersionArg
			mutate(&arg)
			if _, err := ReplaceString([]byte(src), dep, arg, "2"); !errors.Is(err, ErrStale) {
				t.Errorf("error = %v, want ErrStale", err)
			}
		})
	}
}

func TestReplaceStringRefusalNamesTheValue(t *testing.T) {
	const src = "bazel_dep(name = \"aa\", version = \"1\")\n"
	f := parse(t, src)
	dep := depsNamed(f, "aa")[0].(*ast.BazelDep)
	_, err := ReplaceString([]byte(src), dep, dep.VersionArg, "1\x00")
	if err == nil || err.Error() != `refusing to write "1\x00" into a string literal` {
		t.Errorf("error = %v", err)
	}
}

func TestRemoveStatementsRefusesAnEmptySpan(t *testing.T) {
	const src = "bazel_dep(name = \"aa\", version = \"1\")\n"
	_, err := RemoveStatements([]byte(src), &ast.BazelDep{})
	if !errors.Is(err, ErrStale) {
		t.Errorf("error = %v, want ErrStale", err)
	}
}

func TestLineContinuationBeforeAnExtensionCallIsRemovedWhole(t *testing.T) {
	src := "module(name = \"m\")\ngo = \\\n    use_extension(\"@rules_go//go:extensions.bzl\", \"go\")\nbazel_dep(name = \"a\", version = \"1\")\n"
	f := parse(t, src)
	var ue *ast.UseExtension
	for _, s := range f.Statements {
		if u, ok := s.(*ast.UseExtension); ok {
			ue = u
		}
	}
	got, err := RemoveStatements([]byte(src), ue)
	if err != nil {
		t.Fatal(err)
	}
	if want := "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

const extSrc = "module(name = \"m\")\ngo = use_extension(\"@rules_go//go:extensions.bzl\", \"go\")\ngo.download(version = \"1.22\")\nuse_repo(go, \"go_sdk\")  # sdk\nbazel_dep(name = \"a\", version = \"1\")\n"

func TestRemovingAnAssignedExtensionAloneIsRefusedWhileNamesRemain(t *testing.T) {
	f := parse(t, extSrc)
	var ue *ast.UseExtension
	for _, s := range f.Statements {
		if u, ok := s.(*ast.UseExtension); ok {
			ue = u
		}
	}
	_, err := RemoveStatements([]byte(extSrc), ue)
	var inv *InvalidResultError
	if !errors.Is(err, ErrInvalidResult) || !errors.As(err, &inv) || !strings.Contains(err.Error(), `"go" is still referenced at line 2 of the result`) {
		t.Errorf("error = %v, want ErrInvalidResult naming go at line 2", err)
	}
}

func TestRemoveExtensionTakesItsTagsAndUseRepo(t *testing.T) {
	f := parse(t, extSrc)
	var ue *ast.UseExtension
	for _, s := range f.Statements {
		if u, ok := s.(*ast.UseExtension); ok {
			ue = u
		}
	}
	got, err := RemoveExtension([]byte(extSrc), f, ue)
	if err != nil {
		t.Fatal(err)
	}
	if want := "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRemoveTagsRemovesOnlyThoseCalls(t *testing.T) {
	f := parse(t, extSrc)
	var ue *ast.UseExtension
	for _, s := range f.Statements {
		if u, ok := s.(*ast.UseExtension); ok {
			ue = u
		}
	}
	got, err := RemoveTags([]byte(extSrc), "MODULE.bazel", ue.Tags...)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(extSrc, "go.download(version = \"1.22\")\n", "", 1); string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := RemoveTags([]byte(extSrc[1:]), "MODULE.bazel", ue.Tags...); !errors.Is(err, ErrStale) {
		t.Errorf("shifted source: error = %v, want ErrStale", err)
	}
}

func TestInvalidResultWrapsTheFirstNewDiagnostic(t *testing.T) {
	_, err := Append([]byte("module(name = \"m\")\n"), `bazel_dep(name = "a", name = "b")`)
	var pe *ast.ParseError
	if !errors.Is(err, ErrInvalidResult) || !errors.As(err, &pe) {
		t.Fatalf("error = %v, want ErrInvalidResult wrapping a *ast.ParseError", err)
	}
	if want := "bazel_dep: duplicate keyword argument: name"; pe.Message != want {
		t.Errorf("diagnostic = %q, want %q", pe.Message, want)
	}
	if !strings.HasSuffix(err.Error(), "MODULE.bazel:2:23: bazel_dep: duplicate keyword argument: name") {
		t.Errorf("error text = %q", err.Error())
	}
}

func TestRemoveStatementsDeduplicatesRepeatedStatements(t *testing.T) {
	const src = "module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\")\n"
	f := parse(t, src)
	a := depsNamed(f, "a")[0]
	got, err := RemoveStatements([]byte(src), a, a)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "module(name = \"m\")\n" {
		t.Errorf("got %q", got)
	}
}

func TestRemoveStatementsLayouts(t *testing.T) {
	tests := []struct {
		name, src, remove, want string
	}{
		{"semicolon then comment", "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\") # why\n", "b", "bazel_dep(name = \"a\", version = \"1\") # why\n"},
		{"trailing semicolon on the last statement", "bazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\");\n", "b", "bazel_dep(name = \"a\", version = \"1\")\n"},
		{"tabs and spaces around the separator", "bazel_dep(name = \"a\", version = \"1\") \t;\t bazel_dep(name = \"b\", version = \"2\")\n", "a", "bazel_dep(name = \"b\", version = \"2\")\n"},
		{"a lone CR stays inside the comment", "bazel_dep(name = \"a\", version = \"1\") # c\rstill comment\nbazel_dep(name = \"b\", version = \"2\")\n", "a", "bazel_dep(name = \"b\", version = \"2\")\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := parse(t, tt.src)
			got, err := RemoveStatements([]byte(tt.src), depsNamed(f, tt.remove)...)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestDetectEOLTieIsLF(t *testing.T) {
	if got := DetectEOL([]byte("a\r\nb\n")); got != "\n" {
		t.Errorf("DetectEOL on a tie = %q, want LF", got)
	}
}

func TestAppendConvertsNewlinesInsideAStatement(t *testing.T) {
	got, err := Append([]byte("module(name = \"m\")\r\n"), "bazel_dep(\n    name = \"a\",\n    version = \"1\",\n)\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "module(name = \"m\")\r\nbazel_dep(\r\n    name = \"a\",\r\n    version = \"1\",\r\n)\r\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRemovalProperty removes random subsets of statements from generated
// sources, laid out with random separators and comments, and checks the result
// parses to exactly the statements that were not removed.
func TestRemovalProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	seps := []string{"\n", "\n\n", " # c\n", "; ", ";\n", " ;\t", "\r\n"}
	for range 400 {
		n := 2 + rng.Intn(5)
		var b strings.Builder
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("m%d", i)
			fmt.Fprintf(&b, "bazel_dep(name = %q, version = \"1\")", names[i])
			if i < n-1 {
				b.WriteString(seps[rng.Intn(len(seps))])
			} else {
				b.WriteString("\n")
			}
		}
		src := b.String()
		res, err := ast.ParseContent("MODULE.bazel", []byte(src))
		if err != nil || len(res.Errors) != 0 {
			continue // a separator mix that is not valid; not what is being tested
		}
		var remove []ast.Statement
		keep := map[string]bool{}
		for _, s := range res.File.Statements {
			d := s.(*ast.BazelDep)
			if rng.Intn(2) == 0 {
				remove = append(remove, s)
			} else {
				keep[d.Name.String()] = true
			}
		}
		if len(remove) == 0 {
			continue
		}
		got, err := RemoveStatements([]byte(src), remove...)
		if err != nil {
			t.Fatalf("RemoveStatements(%q) = %v", src, err)
		}
		after, err := ast.ParseContent("MODULE.bazel", got)
		if err != nil || len(after.Errors) != 0 {
			t.Fatalf("result %q does not parse: %v %v", got, err, after.Errors)
		}
		if len(after.File.Statements) != len(keep) {
			t.Fatalf("source %q result %q keeps %d statements, want %d", src, got, len(after.File.Statements), len(keep))
		}
		for _, s := range after.File.Statements {
			if !keep[s.(*ast.BazelDep).Name.String()] {
				t.Fatalf("source %q result %q kept a removed statement", src, got)
			}
		}
	}
}

func FuzzRemoveStatements(f *testing.F) {
	f.Add("module(name = \"m\")\nbazel_dep(name = \"a\", version = \"1\"); bazel_dep(name = \"b\", version = \"2\") # c\n", uint8(1))
	f.Add("go = use_extension(\"//:e.bzl\", \"e\")\ngo.t(x = \"1\")\nuse_repo(go, \"r\")\n", uint8(2))
	f.Fuzz(func(t *testing.T, src string, mask uint8) {
		res, err := ast.ParseContent("MODULE.bazel", []byte(src))
		if err != nil {
			return
		}
		var remove []ast.Statement
		for i, s := range res.File.Statements {
			if mask&(1<<(uint(i)%8)) != 0 {
				remove = append(remove, s)
			}
		}
		got, err := RemoveStatements([]byte(src), remove...)
		if err != nil {
			return // refusing is allowed; a wrong edit is not
		}
		after, perr := ast.ParseContent("MODULE.bazel", got)
		if perr != nil || len(after.Errors) > len(res.Errors) {
			t.Fatalf("edit of %q produced an invalid file %q", src, got)
		}
	})
}
