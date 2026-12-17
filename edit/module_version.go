package edit

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	ast "github.com/albertocavalcante/go-bzlmod-ast"
	"github.com/albertocavalcante/go-bzlmod-ast/bazelversion"
	"github.com/albertocavalcante/go-bzlmod-ast/third_party/buildtools/build"
)

// SetModuleVersion replaces a literal version or inserts one after the literal
// name. It refuses computed versions and argument expansion. An unchanged
// version returns a copy with the original spelling, including escapes.
func SetModuleVersion(src []byte, decl *ast.ModuleDecl, version string) ([]byte, error) {
	if decl == nil {
		return nil, ErrStale
	}
	if _, err := bazelversion.Parse(version); err != nil {
		return nil, &InvalidResultError{Cause: err}
	}

	p, err := parseSource(decl.Pos.Start.Filename, src)
	if err != nil {
		return nil, err
	}
	if err = p.confirm(decl); err != nil {
		return nil, err
	}
	i := p.rawContaining(decl.Pos.Start.Offset, decl.Pos.End.Offset)
	if i < 0 {
		return nil, ErrStale
	}
	call, ok := p.raw[i].(*build.CallExpr)
	if !ok {
		return nil, ErrStale
	}

	name, err := moduleArguments(call, decl)
	if err != nil {
		return nil, err
	}
	if !decl.VersionArg.IsZero() {
		if decl.VersionArg.Value == version {
			return bytes.Clone(src), nil
		}
		return p.replaceString(src, decl, decl.VersionArg, version)
	}
	if name < 0 || decl.NameArg.IsZero() {
		return nil, errors.New("module() needs a literal name to insert a version")
	}

	quote := src[decl.NameArg.Content.Start.Offset-1]
	field := fmt.Sprintf("version = %c%s%c", quote, version, quote)
	result := insertAfterName(src, call, name, field)
	after, err := parseSource(p.file.Path, result)
	if err != nil {
		return nil, err
	}
	if err = p.checkNoNewErrors(after); err != nil {
		return nil, err
	}
	skip := map[int]bool{i: true}
	if err = checkRemaining(p.code(src, skip), after.code(result, skip)); err != nil {
		return nil, err
	}
	return result, nil
}

// VersionArg is zero for both an omitted keyword and a computed value.
func moduleArguments(call *build.CallExpr, decl *ast.ModuleDecl) (int, error) {
	const explicit = "module() requires explicit keyword arguments for a version edit"
	name := -1
	for i, expr := range call.List {
		arg, ok := expr.(*build.AssignExpr)
		if !ok {
			return -1, errors.New(explicit)
		}
		id, ok := arg.LHS.(*build.Ident)
		if !ok {
			return -1, errors.New(explicit)
		}
		switch id.Name {
		case "name":
			name = i
		case "version":
			if decl.VersionArg.IsZero() {
				return -1, errors.New("module() version must be a string literal")
			}
		}
	}
	return name, nil
}

func insertAfterName(src []byte, call *build.CallExpr, name int, field string) []byte {
	start, end := call.List[name].Span()
	next := call.Pos
	if name+1 < len(call.List) {
		next, _ = call.List[name+1].Span()
	}
	gap := src[end.Byte:next.Byte]
	newline := bytes.IndexByte(gap, '\n')
	if newline < 0 {
		return slices.Concat(src[:end.Byte], []byte(", "+field), src[end.Byte:])
	}

	// Keep any end-of-line comment on the name. Add a missing comma before it.
	line := gap[:newline+1]
	comma := ","
	if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte(",")) {
		comma = ""
	}
	indent := src[bytes.LastIndexByte(src[:start.Byte], '\n')+1 : start.Byte]
	if len(bytes.Trim(indent, " \t")) != 0 {
		indent = []byte("    ")
	}
	eol := "\n"
	if bytes.HasSuffix(line, []byte("\r\n")) {
		eol = "\r\n"
	}
	return slices.Concat(src[:end.Byte], []byte(comma), line, indent, []byte(field+","+eol), src[end.Byte+len(line):])
}
