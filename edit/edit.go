// Package edit makes byte-exact edits to a MODULE.bazel source using the spans
// that package ast records. Everything outside the edited statement is
// preserved byte for byte, including comments, blank lines, quote style and
// line endings, and each result is parsed again: an edit that would add a
// parse error is refused.
//
// The spans a caller passes must come from parsing the same bytes; a mismatch
// is reported as ErrStale rather than editing the wrong text.
package edit

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
)

// ErrStale means a span does not match the source it is applied to, so the
// source changed since it was parsed (or belongs to another file).
var ErrStale = errors.New("span does not match the source")

// ErrInvalidResult means the edit would make the file fail to parse.
var ErrInvalidResult = errors.New("edit would produce an invalid MODULE.bazel")

// DetectEOL returns "\r\n" when CRLF is the dominant line ending in src and
// "\n" otherwise, including when src has no line endings.
func DetectEOL(src []byte) string {
	crlf := bytes.Count(src, []byte("\r\n"))
	lf := bytes.Count(src, []byte("\n")) - crlf
	if crlf > lf {
		return "\r\n"
	}
	return "\n"
}

type interval struct{ start, end int }

// RemoveStatements removes the given statements. A statement alone on its
// lines goes with those lines, a trailing comment and the line terminator. A
// statement sharing a line with others (`a(); b()`) goes with one adjacent
// ";" and the spaces beside it, so no stray separator is left; if every
// statement on such a line is removed the whole line goes. For
// `name = use_extension(...)` and `name = use_repo_rule(...)` the assignment
// is removed too, because the statement's span covers only the call; the
// caller is responsible for the statements that use name.
func RemoveStatements(src []byte, stmts ...ast.Statement) ([]byte, error) {
	cores := make([]interval, 0, len(stmts))
	for _, s := range stmts {
		sp := s.Span()
		if sp.Start.Offset < 0 || sp.End.Offset > len(src) || sp.Start.Offset >= sp.End.Offset {
			return nil, fmt.Errorf("%w: %s:%d", ErrStale, sp.Start.Filename, sp.Start.Line)
		}
		start := sp.Start.Offset
		switch s.(type) {
		case *ast.UseExtension, *ast.UseRepoRule:
			start = assignmentStart(src, start)
		}
		cores = append(cores, interval{start, sp.End.Offset})
	}
	slices.SortFunc(cores, func(a, b interval) int { return a.start - b.start })

	// Statements joined on one line by ";" are removed as one group.
	var groups []interval
	for _, c := range cores {
		if n := len(groups); n > 0 && c.start >= groups[n-1].end && sameLineSeparator(src[groups[n-1].end:c.start]) {
			groups[n-1].end = c.end
			continue
		}
		if n := len(groups); n > 0 && c.start < groups[n-1].end {
			return nil, fmt.Errorf("%w: overlapping statements", ErrStale)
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
	return validated(src, res)
}

// sameLineSeparator reports whether gap is only spaces, tabs and ";", with at
// least one ";" (two statements on a line must be separated by one).
func sameLineSeparator(gap []byte) bool {
	return bytes.Contains(gap, []byte(";")) && len(bytes.Trim(gap, " \t;")) == 0
}

// assignmentStart moves start back over `identifier =` when the call at start
// is the right-hand side of a simple assignment that begins its statement.
func assignmentStart(src []byte, start int) int {
	i := start
	for i > 0 && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	if i == 0 || src[i-1] != '=' || (i >= 2 && strings.ContainsRune("=!<>", rune(src[i-2]))) {
		return start
	}
	i--
	for i > 0 && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	j := i
	for j > 0 && isIdentByte(src[j-1]) {
		j--
	}
	if j == i || (src[j] >= '0' && src[j] <= '9') {
		return start
	}
	if j > 0 && src[j-1] != '\n' && src[j-1] != ';' && src[j-1] != ' ' && src[j-1] != '\t' {
		return start
	}
	return j
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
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
	endsLine := rest >= len(src) || src[rest] == '\n' || src[rest] == '\r' || src[rest] == '#'

	switch {
	case atLineStart && endsLine:
		if rest < len(src) && src[rest] == '#' {
			for rest < len(src) && src[rest] != '\n' && src[rest] != '\r' {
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
// argument located by package ast (a StringArg of a ModuleDecl or BazelDep),
// keeping the quote style. The Content span is raw source text, so an escape
// in the old literal is replaced along with the rest. value is written
// verbatim and so needs no escaping for any quote style, which is why it must
// not contain a quote, a backslash or a control character; anything else is
// refused.
func ReplaceString(src []byte, arg ast.StringArg, value string) ([]byte, error) {
	if arg.IsZero() {
		return nil, errors.New("argument is absent or not a string literal")
	}
	for _, r := range value {
		if r == '"' || r == '\'' || r == '\\' || r < 0x20 || r == 0x7f {
			return nil, fmt.Errorf("refusing to write %q into a string literal", value)
		}
	}
	s, e := arg.Content.Start.Offset, arg.Content.End.Offset
	if s < 0 || e > len(src) || s > e {
		return nil, fmt.Errorf("%w: %s:%d", ErrStale, arg.Literal.Start.Filename, arg.Literal.Start.Line)
	}
	// With no escape the raw text is the decoded value; with one it is not,
	// so the check falls back to the quotes around the content.
	if raw := src[s:e]; !bytes.Contains(raw, []byte(`\`)) && !bytes.Equal(raw, []byte(arg.Value)) {
		return nil, fmt.Errorf("%w: %s:%d holds %q, expected %q", ErrStale, arg.Literal.Start.Filename, arg.Literal.Start.Line, raw, arg.Value)
	}
	if !quotesAround(src, arg) {
		return nil, fmt.Errorf("%w: %s:%d is no longer a string literal", ErrStale, arg.Literal.Start.Filename, arg.Literal.Start.Line)
	}
	res := slices.Concat(src[:s], []byte(value), src[e:])
	return validated(src, res)
}

// quotesAround reports whether the bytes just outside the content span are
// quote characters, and the literal begins and ends where the span says.
func quotesAround(src []byte, arg ast.StringArg) bool {
	ls, le := arg.Literal.Start.Offset, arg.Literal.End.Offset
	cs, ce := arg.Content.Start.Offset, arg.Content.End.Offset
	if ls < 0 || le > len(src) || cs <= ls || ce >= le {
		return false
	}
	before, after := src[cs-1], src[ce]
	return (before == '"' || before == '\'') && before == after
}

// Append adds statements, each given without its line terminator, after the
// last line of src using src's dominant line ending. A missing final newline
// stays missing.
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
		out.WriteString(s)
		out.WriteString(eol)
	}
	res := out.Bytes()
	if !hadFinalNewline {
		res = bytes.TrimSuffix(bytes.TrimSuffix(res, []byte("\n")), []byte("\r"))
	}
	return validated(src, res)
}

// validated returns res when it parses with no more errors than src did.
func validated(src, res []byte) ([]byte, error) {
	before := parseErrors(src)
	after := parseErrors(res)
	if after < 0 || (before >= 0 && after > before) {
		return nil, ErrInvalidResult
	}
	return res, nil
}

// parseErrors counts the parse errors of src, or -1 when it does not parse.
func parseErrors(src []byte) int {
	r, err := ast.ParseContent("MODULE.bazel", src)
	if err != nil {
		return -1
	}
	return len(r.Errors)
}
