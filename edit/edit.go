// Package edit makes byte-exact edits to a MODULE.bazel source using the spans
// that package ast records. Everything outside the edited statement is
// preserved byte for byte, including comments, blank lines, quote style and
// line endings.
//
// Spans are checked, not trusted. A statement or argument passed to an edit
// must equal what a fresh parse of the same bytes produces at that span, so a
// span from an earlier parse of a file that has since changed is ErrStale
// instead of editing whatever now sits at its offsets; parse again after every
// edit. Each result is parsed too, and an edit that adds a parse error, loses
// or merges another top-level statement, or leaves a removed name referenced is
// refused with an error that is ErrInvalidResult and wraps the diagnostic.
package edit

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
	"github.com/albertocavalcante/go-bzlmod-ast/third_party/buildtools/build"
)

// ErrStale means a span does not match the source it is applied to, so the
// source changed since it was parsed (or belongs to another file).
var ErrStale = errors.New("span does not match the source")

// ErrInvalidResult means the edit would make the file invalid. Use errors.As
// with *InvalidResultError for the diagnostic.
var ErrInvalidResult = errors.New("edit would produce an invalid MODULE.bazel")

// InvalidResultError carries why an edit's result was refused: the first new
// parse error, or a description of the statement or reference that broke.
type InvalidResultError struct{ Cause error }

func (e *InvalidResultError) Error() string { return ErrInvalidResult.Error() + ": " + e.Cause.Error() }
func (e *InvalidResultError) Unwrap() error { return e.Cause }

// Is makes errors.Is(err, ErrInvalidResult) true.
func (e *InvalidResultError) Is(target error) bool { return target == ErrInvalidResult }

func invalid(format string, args ...any) error {
	return &InvalidResultError{Cause: fmt.Errorf(format, args...)}
}

// DetectEOL returns "\r\n" when CRLF is the dominant line ending in src and
// "\n" otherwise, including when src has no line endings or CRLF and LF tie.
func DetectEOL(src []byte) string {
	crlf := bytes.Count(src, []byte("\r\n"))
	lf := bytes.Count(src, []byte("\n")) - crlf
	if crlf > lf {
		return "\r\n"
	}
	return "\n"
}

type interval struct{ start, end int }

// parsedSource is a source with its typed statements and top-level syntax.
type parsedSource struct {
	file   *ast.ModuleFile
	raw    []build.Expr
	errors []*ast.ParseError
}

func parseSource(filename string, src []byte) (*parsedSource, error) {
	res, err := ast.ParseContent(filename, src)
	if err != nil {
		return nil, invalid("%v", err)
	}
	return &parsedSource{file: res.File, raw: res.File.Raw().Stmt, errors: res.Errors}, nil
}

// code returns the source text of every top-level statement except comment
// blocks, which are detached lines of comment and not statements.
func (p *parsedSource) code(src []byte, skip map[int]bool) []string {
	var out []string
	for i, x := range p.raw {
		if _, isComment := x.(*build.CommentBlock); isComment || skip[i] {
			continue
		}
		out = append(out, p.rawText(src, i))
	}
	return out
}

func (p *parsedSource) rawText(src []byte, i int) string {
	s, e := p.raw[i].Span()
	return string(src[s.Byte:e.Byte])
}

// rawContaining returns the index of the top-level statement whose bytes
// contain [start, end), or -1.
func (p *parsedSource) rawContaining(start, end int) int {
	for i, x := range p.raw {
		s, e := x.Span()
		if s.Byte <= start && end <= e.Byte {
			return i
		}
	}
	return -1
}

// confirm checks that stmt is what a fresh parse of src yields at its span.
func (p *parsedSource) confirm(stmt ast.Statement) error {
	sp := stmt.Span()
	for _, s := range p.file.Statements {
		if t := s.Span(); t.Start.Offset == sp.Start.Offset && t.End.Offset == sp.End.Offset {
			if reflect.DeepEqual(s, stmt) {
				return nil
			}
			break
		}
	}
	return fmt.Errorf("%w: %s:%d no longer holds that statement", ErrStale, sp.Start.Filename, sp.Start.Line)
}

// confirmTag checks that a fresh parse has an extension tag equal to t at its
// span and returns the index of the top-level statement that holds it.
func (p *parsedSource) confirmTag(t ast.ExtensionTag) (int, error) {
	stale := fmt.Errorf("%w: %s:%d no longer holds that tag", ErrStale, t.Pos.Start.Filename, t.Pos.Start.Line)
	found := false
	for _, s := range p.file.Statements {
		if ue, ok := s.(*ast.UseExtension); ok {
			for _, ft := range ue.Tags {
				if ft.Pos.Start.Offset == t.Pos.Start.Offset && ft.Pos.End.Offset == t.Pos.End.Offset && reflect.DeepEqual(ft, t) {
					found = true
				}
			}
		}
	}
	if !found {
		return -1, stale
	}
	for i, x := range p.raw {
		s, e := x.Span()
		if s.Byte == t.Pos.Start.Offset && e.Byte == t.Pos.End.Offset {
			return i, nil
		}
	}
	return -1, stale
}

func filenameOf(stmts []ast.Statement) string {
	for _, s := range stmts {
		if f := s.Span().Start.Filename; f != "" {
			return f
		}
	}
	return "MODULE.bazel"
}

// RemoveStatements removes the given statements. A statement alone on its
// lines goes with those lines, a trailing comment and the line terminator. A
// statement sharing a line with others (`a(); b()`) goes with one adjacent ";"
// and the spaces beside it, so no stray separator is left; if every statement
// on such a line is removed the whole line goes. For `name = use_extension(...)`
// and `name = use_repo_rule(...)` the assignment is removed with the call. The
// edit is refused with ErrInvalidResult if a remaining statement still refers
// to a removed name; [RemoveExtension] removes an extension with its tags and
// use_repo calls.
func RemoveStatements(src []byte, stmts ...ast.Statement) ([]byte, error) {
	p, err := parseSource(filenameOf(stmts), src)
	if err != nil {
		return nil, err
	}
	var idx []int
	for _, s := range stmts {
		if err := p.confirm(s); err != nil {
			return nil, err
		}
		sp := s.Span()
		i := p.rawContaining(sp.Start.Offset, sp.End.Offset)
		if i < 0 {
			return nil, fmt.Errorf("%w: %s:%d", ErrStale, sp.Start.Filename, sp.Start.Line)
		}
		idx = append(idx, i)
	}
	return p.remove(src, idx)
}

// RemoveTags removes extension tag calls such as `go.download(...)`, located
// by their Pos in a UseExtension's Tags. Like [RemoveStatements] it refuses a
// stale span.
func RemoveTags(src []byte, filename string, tags ...ast.ExtensionTag) ([]byte, error) {
	p, err := parseSource(filename, src)
	if err != nil {
		return nil, err
	}
	var idx []int
	for _, t := range tags {
		i, err := p.confirmTag(t)
		if err != nil {
			return nil, err
		}
		idx = append(idx, i)
	}
	return p.remove(src, idx)
}

// RemoveExtension removes a use_extension() together with its assignment, its
// tag calls and the use_repo() calls that name it, found in file, which must be
// the parse of src.
func RemoveExtension(src []byte, file *ast.ModuleFile, ue *ast.UseExtension) ([]byte, error) {
	name := file.Path
	p, err := parseSource(name, src)
	if err != nil {
		return nil, err
	}
	if err := p.confirm(ue); err != nil {
		return nil, err
	}
	spans := []ast.Span{ue.Span()}
	for _, t := range ue.Tags {
		spans = append(spans, t.Pos)
	}
	if ue.Variable != "" {
		for _, s := range file.Statements {
			if r, ok := s.(*ast.UseRepo); ok && r.ExtensionVariable == ue.Variable {
				if err := p.confirm(r); err != nil {
					return nil, err
				}
				spans = append(spans, r.Span())
			}
		}
	}
	var idx []int
	for _, sp := range spans {
		i := p.rawContaining(sp.Start.Offset, sp.End.Offset)
		if i < 0 {
			return nil, fmt.Errorf("%w: %s:%d", ErrStale, sp.Start.Filename, sp.Start.Line)
		}
		idx = append(idx, i)
	}
	return p.remove(src, idx)
}

// remove deletes the top-level statements at the given indexes of p.raw.
func (p *parsedSource) remove(src []byte, indexes []int) ([]byte, error) {
	slices.Sort(indexes)
	indexes = slices.Compact(indexes)

	cores := make([]interval, 0, len(indexes))
	for _, i := range indexes {
		s, e := p.raw[i].Span()
		cores = append(cores, interval{s.Byte, e.Byte})
	}

	// Statements joined on one line by ";" are removed as one group.
	var groups []interval
	for _, c := range cores {
		if n := len(groups); n > 0 && sameLineSeparator(src[groups[n-1].end:c.start]) {
			groups[n-1].end = c.end
			continue
		}
		groups = append(groups, c)
	}

	var out bytes.Buffer
	pos := 0
	for _, g := range groups {
		iv := removalInterval(src, g)
		out.Write(src[pos:iv.start])
		pos = iv.end
	}
	out.Write(src[pos:])
	res := out.Bytes()

	if len(src) > 0 && src[len(src)-1] != '\n' {
		res = bytes.TrimSuffix(bytes.TrimSuffix(res, []byte("\n")), []byte("\r"))
	}

	removed := make(map[int]bool, len(indexes))
	var removedNames []string
	for _, i := range indexes {
		removed[i] = true
		if a, ok := p.raw[i].(*build.AssignExpr); ok {
			if id, ok := a.LHS.(*build.Ident); ok {
				removedNames = append(removedNames, id.Name)
			}
		}
	}
	after, err := parseSource(p.file.Path, res)
	if err != nil {
		return nil, err
	}
	if err := p.checkNoNewErrors(after); err != nil {
		return nil, err
	}
	if err := checkRemaining(p.code(src, removed), after.code(res, nil)); err != nil {
		return nil, err
	}
	for _, name := range removedNames {
		if line := after.referenceTo(name); line > 0 {
			return nil, invalid("%q is still referenced at line %d of the result after its assignment was removed", name, line)
		}
	}
	return res, nil
}

// checkRemaining requires the statements left after an edit to be exactly the
// ones expected, so a removal can neither lose nor merge another statement.
func checkRemaining(want, got []string) error {
	if !slices.Equal(got, want) {
		return invalid("the remaining statements changed: %d expected, %d found", len(want), len(got))
	}
	return nil
}

// checkNoNewErrors returns the first parse error of after that p did not
// already have. Errors are matched by message, not by position, because an
// edit moves lines and errors are in source order.
func (p *parsedSource) checkNoNewErrors(after *parsedSource) error {
	known := make(map[string]int, len(p.errors))
	for _, e := range p.errors {
		known[e.Message]++
	}
	for _, e := range after.errors {
		if known[e.Message] > 0 {
			known[e.Message]--
			continue
		}
		return &InvalidResultError{Cause: e}
	}
	return nil
}

// referenceTo returns the line of the first identifier called name in any
// top-level statement, or 0.
func (p *parsedSource) referenceTo(name string) int {
	line := 0
	for _, x := range p.raw {
		if _, isAssign := x.(*build.AssignExpr); isAssign {
			// A new assignment to name is not a reference, but its value may be.
			x = x.(*build.AssignExpr).RHS
		}
		build.Walk(x, func(e build.Expr, _ []build.Expr) {
			if id, ok := e.(*build.Ident); ok && id.Name == name && line == 0 {
				s, _ := id.Span()
				line = s.Line
			}
		})
		if line != 0 {
			return line
		}
	}
	return 0
}

// sameLineSeparator reports whether gap is only spaces, tabs and ";", with at
// least one ";" (two statements on a line must be separated by one).
func sameLineSeparator(gap []byte) bool {
	return bytes.Contains(gap, []byte(";")) && len(bytes.Trim(gap, " \t;")) == 0
}

// removalInterval widens the statement group g to what must go with it.
func removalInterval(src []byte, g interval) interval {
	e := g.end
	semi := false
	for e < len(src) && (src[e] == ' ' || src[e] == '\t') {
		e++
	}
	if e < len(src) && src[e] == ';' {
		semi = true
		e++
		for e < len(src) && (src[e] == ' ' || src[e] == '\t') {
			e++
		}
	} else {
		e = g.end
	}

	b := g.start
	for b > 0 && (src[b-1] == ' ' || src[b-1] == '\t') {
		b--
	}
	atLineStart := b == 0 || src[b-1] == '\n'

	rest := e
	for rest < len(src) && (src[rest] == ' ' || src[rest] == '\t') {
		rest++
	}
	endsLine := rest >= len(src) || src[rest] == '\n' || src[rest] == '#' || (src[rest] == '\r' && rest+1 < len(src) && src[rest+1] == '\n')

	switch {
	case atLineStart && endsLine:
		// The lexer ends a comment only at "\n", so a "\r" belongs to it.
		if rest < len(src) && src[rest] == '#' {
			for rest < len(src) && src[rest] != '\n' {
				rest++
			}
		}
		switch {
		case rest >= len(src):
		case src[rest] == '\n':
			rest++
		case src[rest] == '\r' && rest+1 < len(src) && src[rest+1] == '\n':
			rest += 2
		}
		return interval{b, rest}
	case !atLineStart && endsLine:
		// Last on a line after other code: take the ";" before it.
		p := g.start
		for p > 0 && (src[p-1] == ' ' || src[p-1] == '\t') {
			p--
		}
		if p > 0 && src[p-1] == ';' {
			end := g.end
			if semi {
				end = e
				for end > g.end && (src[end-1] == ' ' || src[end-1] == '\t') {
					end--
				}
			}
			return interval{p - 1, end}
		}
		return interval{g.start, g.end}
	default:
		// Other code follows on the line: take the ";" and spaces after.
		if !semi {
			return interval{g.start, g.end}
		}
		return interval{g.start, e}
	}
}

// ReplaceString replaces the text between the quotes of a string literal
// argument of owner (a StringArg of a ModuleDecl or BazelDep), keeping the
// quote style. owner and arg are checked against a fresh parse of src. The
// Content span is raw source text, so an escape in the old literal is replaced
// along with the rest. value is written verbatim and so needs no escaping for
// any quote style, which is why it must not contain a quote, a backslash or a
// control character; anything else is refused.
func ReplaceString(src []byte, owner ast.Statement, arg ast.StringArg, value string) ([]byte, error) {
	if arg.IsZero() {
		return nil, errors.New("argument is absent or not a string literal")
	}
	for _, r := range value {
		if r == '"' || r == '\'' || r == '\\' || r < 0x20 || r == 0x7f {
			return nil, fmt.Errorf("refusing to write %q into a string literal", value)
		}
	}
	p, err := parseSource(owner.Span().Start.Filename, src)
	if err != nil {
		return nil, err
	}
	if err = p.confirm(owner); err != nil {
		return nil, err
	}
	return p.replaceString(src, owner, arg, value)
}

// The caller has confirmed the owner and checked that value needs no escaping.
func (p *parsedSource) replaceString(src []byte, owner ast.Statement, arg ast.StringArg, value string) ([]byte, error) {
	stale := fmt.Errorf("%w: %s:%d is not that literal any more", ErrStale, arg.Literal.Start.Filename, arg.Literal.Start.Line)
	ls, le := arg.Literal.Start.Offset, arg.Literal.End.Offset
	cs, ce := arg.Content.Start.Offset, arg.Content.End.Offset
	o := owner.Span()
	if ls < o.Start.Offset || le > o.End.Offset || ls >= le || cs <= ls || ce >= le || cs > ce {
		return nil, stale
	}
	if decoded, _, unquoteErr := build.Unquote(string(src[ls:le])); unquoteErr != nil || decoded != arg.Value {
		return nil, stale
	}
	res := slices.Concat(src[:cs], []byte(value), src[ce:])
	after, err := parseSource(p.file.Path, res)
	if err != nil {
		return nil, err
	}
	if err := p.checkNoNewErrors(after); err != nil {
		return nil, err
	}
	if before, now := len(p.code(src, nil)), len(after.code(res, nil)); before != now {
		return nil, invalid("the number of top-level statements changed from %d to %d", before, now)
	}
	return res, nil
}

// Append adds statements after the last line of src using src's dominant line
// ending; newlines inside a statement are converted to it. A missing final
// newline stays missing.
func Append(src []byte, statements ...string) ([]byte, error) {
	if len(statements) == 0 {
		return bytes.Clone(src), nil
	}
	eol := DetectEOL(src)
	hadFinalNewline := len(src) == 0 || src[len(src)-1] == '\n'
	var out bytes.Buffer
	out.Write(src)
	if !hadFinalNewline {
		out.WriteString(eol)
	}
	for _, s := range statements {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
		s = strings.TrimRight(s, "\n")
		out.WriteString(strings.ReplaceAll(s, "\n", eol))
		out.WriteString(eol)
	}
	res := out.Bytes()
	if !hadFinalNewline {
		res = bytes.TrimSuffix(bytes.TrimSuffix(res, []byte("\n")), []byte("\r"))
	}
	before, err := parseSource("MODULE.bazel", src)
	if err != nil {
		return nil, fmt.Errorf("the source does not parse: %w", errors.Unwrap(err))
	}
	after, err := parseSource("MODULE.bazel", res)
	if err != nil {
		return nil, err
	}
	if err := before.checkNoNewErrors(after); err != nil {
		return nil, err
	}
	return res, nil
}
