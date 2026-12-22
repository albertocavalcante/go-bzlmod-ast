package ast

import (
	"fmt"
	"os"
	"reflect"

	"github.com/albertocavalcante/go-bzlmod-ast/bazelversion"
	"github.com/albertocavalcante/go-bzlmod-ast/buildutil"
	"github.com/albertocavalcante/go-bzlmod-ast/label"
	"github.com/albertocavalcante/go-bzlmod-ast/third_party/buildtools/build"
)

// ParseError represents a parsing error with position information.
type ParseError struct {
	Pos     Position
	Message string
	Wrapped error
}

func (e *ParseError) Error() string {
	if e.Pos.Line > 0 {
		return fmt.Sprintf("%s:%d:%d: %s", e.Pos.Filename, e.Pos.Line, e.Pos.Column, e.Message)
	}
	return e.Message
}

func (e *ParseError) Unwrap() error {
	return e.Wrapped
}

// ParseResult contains the parsed file and any diagnostics. Bazel refuses a
// file with any of the Errors, so callers that build a module graph should
// treat a non-empty Errors as fatal rather than use the statements that
// survived.
type ParseResult struct {
	File     *ModuleFile
	Errors   []*ParseError
	Warnings []*ParseError
}

// HasErrors returns true if there were parse errors.
func (r *ParseResult) HasErrors() bool {
	return len(r.Errors) > 0
}

// Parser parses MODULE.bazel files into AST.
type Parser struct {
	filename string
	errors   []*ParseError
	warnings []*ParseError
}

// ParseFile reads and parses a MODULE.bazel file from disk.
func ParseFile(filename string) (*ParseResult, error) {
	data, err := os.ReadFile(filename) // #nosec G304 -- intentional file read by caller-provided path
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", filename, err)
	}
	return ParseContent(filename, data)
}

// ParseContent parses MODULE.bazel content from bytes.
func ParseContent(filename string, content []byte) (*ParseResult, error) {
	p := &Parser{filename: filename}
	return p.parse(content)
}

// ParseSyntax reads the statements of a MODULE.bazel that is already a syntax
// tree, for a caller that has changed the tree before reading it: a resolver
// that replaced names by their values, for instance. The positions in the
// result are those of the nodes, so a node that took the position of another
// reports that one. filename names the file in errors.
func ParseSyntax(filename string, raw *build.File) (*ParseResult, error) {
	if raw == nil {
		return nil, &ParseError{Pos: Position{Filename: filename}, Message: "no syntax tree"}
	}
	p := &Parser{filename: filename}
	return p.parseTree(raw)
}

func (p *Parser) parse(content []byte) (*ParseResult, error) {
	raw, err := build.ParseModule(p.filename, content)
	if err != nil {
		return nil, &ParseError{
			Pos:     Position{Filename: p.filename},
			Message: fmt.Sprintf("syntax error: %v", err),
			Wrapped: err,
		}
	}
	return p.parseTree(raw)
}

func (p *Parser) parseTree(raw *build.File) (*ParseResult, error) {
	file := &ModuleFile{
		Path:       p.filename,
		Statements: make([]Statement, 0, len(raw.Stmt)),
		raw:        raw,
	}

	for _, stmt := range raw.Stmt {
		s := p.parseStatement(stmt)
		if s == nil {
			continue
		}
		// Defend against typed-nil: per-directive helpers (e.g.
		// parseBazelDep) return a typed nil pointer when an error
		// has been recorded into p.errors. Wrapping a (*T)(nil)
		// into the Statement interface yields a non-nil interface,
		// so the bare `s != nil` check above wouldn't catch it and
		// downstream handlers would dereference nil.
		if v := reflect.ValueOf(s); v.Kind() == reflect.Pointer && v.IsNil() {
			continue
		}
		file.Statements = append(file.Statements, s)
	}

	// Attach each ExtensionTagCall to its parent UseExtension.Tags
	// and drop it from the top-level statement list.
	file.Statements = linkExtensionTags(file.Statements)

	return &ParseResult{
		File:     file,
		Errors:   p.errors,
		Warnings: p.warnings,
	}, nil
}

func (p *Parser) parseStatement(expr build.Expr) Statement {
	// Handle assignment expressions like: go = use_extension(...) or http_archive = use_repo_rule(...)
	if assign, ok := expr.(*build.AssignExpr); ok {
		if call, ok := assign.RHS.(*build.CallExpr); ok {
			if ident, ok := call.X.(*build.Ident); ok {
				if p.reportRepeatedKeywords(call) {
					return nil
				}
				pos := p.span(call)
				switch ident.Name {
				case "use_extension":
					ue := p.parseUseExtension(call, pos)
					if ue != nil {
						// Capture LHS variable so downstream
						// ExtensionTagCall.Extension references can
						// resolve back to this UseExtension.
						if lhs, ok := assign.LHS.(*build.Ident); ok {
							ue.Variable = lhs.Name
						}
					}
					return ue
				case "use_repo_rule":
					return p.parseUseRepoRule(call, pos)
				}
			}
		}
		return nil
	}

	call, ok := expr.(*build.CallExpr)
	if !ok {
		return nil
	}

	if p.reportRepeatedKeywords(call) {
		return nil
	}
	pos := p.span(call)

	// Handle method calls like go_sdk.from_file(...) - extension tag calls
	if dotExpr, isDot := call.X.(*build.DotExpr); isDot {
		return p.parseExtensionTagCall(call, dotExpr, pos)
	}

	ident, isIdent := call.X.(*build.Ident)
	if !isIdent {
		return nil
	}

	switch ident.Name {
	case "module":
		return p.parseModule(call, pos)
	case "bazel_dep":
		return p.parseBazelDep(call, pos)
	case "use_extension":
		return p.parseUseExtension(call, pos)
	case "use_repo":
		return p.parseUseRepo(call, pos)
	case "single_version_override":
		return p.parseSingleVersionOverride(call, pos)
	case "multiple_version_override":
		return p.parseMultipleVersionOverride(call, pos)
	case "git_override":
		return p.parseGitOverride(call, pos)
	case "archive_override":
		return p.parseArchiveOverride(call, pos)
	case "local_path_override":
		return p.parseLocalPathOverride(call, pos)
	case "register_toolchains":
		return p.parseRegisterToolchains(call, pos)
	case "register_execution_platforms":
		return p.parseRegisterExecutionPlatforms(call, pos)
	case "include":
		return p.parseInclude(call, pos)
	case "use_repo_rule":
		return p.parseUseRepoRule(call, pos)
	case "inject_repo":
		return p.parseInjectRepo(call, pos)
	case "override_repo":
		return p.parseOverrideRepo(call, pos)
	case "flag_alias":
		return p.parseFlagAlias(call, pos)
	default:
		return &UnknownStatement{
			Pos:      pos,
			FuncName: ident.Name,
			Raw:      expr,
		}
	}
}

// reportRepeatedKeywords records a parse error for each keyword argument that
// a call names twice, at the repeated occurrence, and reports whether there
// was one. Bazel rejects such a call, so the statement is dropped rather than
// read with whichever occurrence a lookup finds first. A key of a literal
// `**{...}` argument counts as a keyword, because Bazel fails when it collides
// with another argument. Only the call's own arguments are checked: a repeat
// inside a nested call or in a `**` argument that is not a dict literal is not
// reported. The wording follows Bazel's "duplicate keyword argument: name".
func (p *Parser) reportRepeatedKeywords(call *build.CallExpr) bool {
	seen := make(map[string]bool)
	repeated := false
	note := func(name string, at build.Expr) {
		if seen[name] {
			p.addErrorf(p.span(at).Start, "%s: duplicate keyword argument: %s", callName(call), name)
			repeated = true
		}
		seen[name] = true
	}
	for _, arg := range call.List {
		switch a := arg.(type) {
		case *build.AssignExpr:
			if key, ok := a.LHS.(*build.Ident); ok {
				note(key.Name, a)
			}
		case *build.UnaryExpr:
			dict, ok := a.X.(*build.DictExpr)
			if !ok || a.Op != "**" {
				continue
			}
			for _, kv := range dict.List {
				if key, ok := kv.Key.(*build.StringExpr); ok {
					note(key.Value, kv)
				}
			}
		}
	}
	return repeated
}

// callName renders the callee of call for diagnostics.
func callName(call *build.CallExpr) string {
	switch x := call.X.(type) {
	case *build.Ident:
		return x.Name
	case *build.DotExpr:
		if base, ok := x.X.(*build.Ident); ok {
			return base.Name + "." + x.Name
		}
		return x.Name
	}
	return "call"
}

func (p *Parser) parseInclude(call *build.CallExpr, pos Span) *Include {
	inc := &Include{Pos: pos}

	// include() takes a single positional string argument (label)
	if len(call.List) > 0 {
		if str, ok := call.List[0].(*build.StringExpr); ok {
			inc.Label = str.Value
		}
	}

	// Also check for named "label" parameter
	if labelStr := buildutil.String(call, "label"); labelStr != "" {
		inc.Label = labelStr
	}

	if inc.Label == "" {
		p.addErrorf(pos.Start, "include: missing required label argument")
	}

	if inc.Label != "" && !isWellFormedInclude(call) {
		// Bazel rejects any other shape as a syntax error; drop the
		// statement so nothing follows a label Bazel would not.
		p.addErrorf(pos.Start, "include: must be called with one positional string literal and optionally dev_dependency = True/False")
		return nil
	}
	inc.DevDependency = buildutil.Bool(call, "dev_dependency")

	return inc
}

// isWellFormedInclude reports whether call has the only shape Bazel
// accepts: one positional string literal, optionally followed by
// dev_dependency = True/False (CompiledModuleFile.checkModuleFileSyntax).
func isWellFormedInclude(call *build.CallExpr) bool {
	if len(call.List) == 0 || len(call.List) > 2 {
		return false
	}
	if _, ok := call.List[0].(*build.StringExpr); !ok {
		return false
	}
	if len(call.List) == 1 {
		return true
	}
	kw, ok := call.List[1].(*build.AssignExpr)
	if !ok {
		return false
	}
	lhs, lok := kw.LHS.(*build.Ident)
	rhs, rok := kw.RHS.(*build.Ident)
	return lok && rok && lhs.Name == "dev_dependency" && (rhs.Name == "True" || rhs.Name == "False")
}

func (p *Parser) parseExtensionTagCall(call *build.CallExpr, dotExpr *build.DotExpr, pos Span) *ExtensionTagCall {
	tag := &ExtensionTagCall{
		Pos:        pos,
		Attributes: make(map[string]any),
		Raw:        call,
	}

	// Extract extension name (e.g., "go_sdk" from go_sdk.from_file)
	if ident, ok := dotExpr.X.(*build.Ident); ok {
		tag.Extension = ident.Name
	}

	// Extract tag/method name (e.g., "from_file")
	tag.TagName = dotExpr.Name

	// Extract all named attributes
	for _, arg := range call.List {
		if assign, ok := arg.(*build.AssignExpr); ok {
			if lhs, ok := assign.LHS.(*build.Ident); ok {
				tag.Attributes[lhs.Name] = buildutil.ExtractValue(assign.RHS)
			}
		}
	}

	return tag
}

func (p *Parser) parseModule(call *build.CallExpr, pos Span) *ModuleDecl {
	decl := &ModuleDecl{Pos: pos, NameArg: p.stringArg(call, "name"), VersionArg: p.stringArg(call, "version")}

	if name := buildutil.String(call, "name"); name != "" {
		m, err := label.NewModule(name)
		if err != nil {
			p.addErrorf(pos.Start, "invalid module name: %v", err)
		} else {
			decl.Name = m
		}
	}

	if version := buildutil.String(call, "version"); version != "" {
		bv, err := bazelversion.Parse(version)
		if err != nil {
			p.addErrorf(pos.Start, "invalid module version: %v", err)
		} else {
			decl.BazelVersion = bv
			decl.Version = labelVersion(version)
		}
	}

	decl.CompatibilityLevel = buildutil.Int(call, "compatibility_level")

	if repoName := buildutil.String(call, "repo_name"); repoName != "" {
		r, err := label.NewApparentRepo(repoName)
		if err != nil {
			p.addErrorf(pos.Start, "invalid repo_name: %v", err)
		} else {
			decl.RepoName = r
		}
	}

	decl.BazelCompatibility = buildutil.StringList(call, "bazel_compatibility")

	return decl
}

// labelVersion converts a version Bazel accepts to a label.Version, which is
// narrower (it needs a numeric first identifier), and is the zero Version when
// it cannot represent it.
func labelVersion(s string) label.Version {
	v, err := label.NewVersion(s)
	if err != nil {
		return label.Version{}
	}
	return v
}

func (p *Parser) parseBazelDep(call *build.CallExpr, pos Span) *BazelDep {
	dep := &BazelDep{Pos: pos, NameArg: p.stringArg(call, "name"), VersionArg: p.stringArg(call, "version")}

	name := buildutil.String(call, "name")
	if name == "" {
		p.addErrorf(pos.Start, "bazel_dep: missing required 'name' attribute")
		return nil
	}

	m, err := label.NewModule(name)
	if err != nil {
		p.addErrorf(pos.Start, "bazel_dep: invalid name: %v", err)
		return nil
	}
	dep.Name = m

	version := buildutil.String(call, "version")
	if version == "" {
		// Missing version is valid when using local_path_override or other overrides
		p.addWarningf(pos.Start, "bazel_dep: missing 'version' attribute for %s (valid if using override)", name)
	} else {
		bv, err := bazelversion.Parse(version)
		if err != nil {
			p.addErrorf(pos.Start, "bazel_dep: invalid version for %s: %v", name, err)
			return nil
		}
		dep.BazelVersion = bv
		dep.Version = labelVersion(version)
	}

	dep.MaxCompatibilityLevel = buildutil.Int(call, "max_compatibility_level")
	dep.DevDependency = buildutil.Bool(call, "dev_dependency")

	if buildutil.IsNone(call, "repo_name") {
		dep.IsNodepDep = true
	} else if repoName := buildutil.String(call, "repo_name"); repoName != "" {
		r, err := label.NewApparentRepo(repoName)
		if err != nil {
			p.addErrorf(pos.Start, "bazel_dep: invalid repo_name for %s: %v", name, err)
		} else {
			dep.RepoName = r
		}
	}

	return dep
}

func (p *Parser) parseUseExtension(call *build.CallExpr, pos Span) *UseExtension {
	ext := &UseExtension{Pos: pos}

	// First positional arg is the .bzl file
	if len(call.List) > 0 {
		if str, ok := call.List[0].(*build.StringExpr); ok {
			lbl, err := label.ParseApparentLabel(str.Value)
			if err != nil {
				p.addErrorf(pos.Start, "use_extension: invalid extension file: %v", err)
			} else {
				ext.ExtensionFile = lbl
			}
		}
	}

	// Second positional arg is the extension name
	if len(call.List) > 1 {
		if str, ok := call.List[1].(*build.StringExpr); ok {
			id, err := label.NewStarlarkIdentifier(str.Value)
			if err != nil {
				p.addErrorf(pos.Start, "use_extension: invalid extension name: %v", err)
			} else {
				ext.ExtensionName = id
			}
		}
	}

	ext.DevDependency = buildutil.Bool(call, "dev_dependency")
	ext.Isolate = buildutil.Bool(call, "isolate")

	return ext
}

func (p *Parser) parseUseRepo(call *build.CallExpr, pos Span) *UseRepo {
	repo := &UseRepo{Pos: pos, Repos: make([]string, 0)}

	// First positional arg is the extension proxy ident; capture
	// its name so Handler.UseRepo can link this call back to the
	// originating use_extension without holding a parallel map.
	if len(call.List) > 0 {
		if ident, ok := call.List[0].(*build.Ident); ok {
			repo.ExtensionVariable = ident.Name
		}
	}

	// Walk positional repos + kwarg renames after the proxy ident.
	for i := 1; i < len(call.List); i++ {
		arg := call.List[i]
		switch a := arg.(type) {
		case *build.StringExpr:
			// use_repo(ext, "repo_a", "repo_b") — positional names.
			repo.Repos = append(repo.Repos, a.Value)
		case *build.AssignExpr:
			// use_repo(ext, my_alias = "remote_repo") — rename kwarg.
			lhs, lhsOK := a.LHS.(*build.Ident)
			rhs, rhsOK := a.RHS.(*build.StringExpr)
			if !lhsOK || !rhsOK {
				continue
			}
			if repo.Renames == nil {
				repo.Renames = map[string]string{}
			}
			repo.Renames[lhs.Name] = rhs.Value
		}
	}

	return repo
}

func (p *Parser) parseSingleVersionOverride(call *build.CallExpr, pos Span) *SingleVersionOverride {
	m, ok := p.parseRequiredModuleName(call, pos, "single_version_override")
	if !ok {
		return nil
	}

	override := &SingleVersionOverride{Pos: pos, Module: m}

	if version := buildutil.String(call, "version"); version != "" {
		bv, err := bazelversion.Parse(version)
		if err != nil {
			p.addErrorf(pos.Start, "single_version_override: invalid version: %v", err)
		} else {
			override.BazelVersion = bv
			override.Version = labelVersion(version)
		}
	}

	override.Registry = buildutil.String(call, "registry")
	override.Patches = buildutil.StringList(call, "patches")
	override.PatchCmds = buildutil.StringList(call, "patch_cmds")
	override.PatchStrip = buildutil.Int(call, "patch_strip")

	return override
}

func (p *Parser) parseMultipleVersionOverride(call *build.CallExpr, pos Span) *MultipleVersionOverride {
	m, ok := p.parseRequiredModuleName(call, pos, "multiple_version_override")
	if !ok {
		return nil
	}

	override := &MultipleVersionOverride{Pos: pos, Module: m}

	invalid := 0
	for _, vs := range buildutil.StringList(call, "versions") {
		bv, err := bazelversion.Parse(vs)
		if err != nil {
			p.addErrorf(pos.Start, "multiple_version_override: invalid version %q: %v", vs, err)
			invalid++
			continue
		}
		override.BazelVersions = append(override.BazelVersions, bv)
		if v := labelVersion(vs); v != (label.Version{}) {
			override.Versions = append(override.Versions, v)
		}
	}

	// Bazel 9.3.3 (ModuleFileGlobals.multipleVersionOverride) counts the parsed
	// versions after parsing them, so a call with an invalid version fails on
	// that, not on the count. A call whose arguments Bazel has to evaluate
	// cannot be counted here.
	if invalid == 0 && listIsCountable(call, "versions") && len(override.BazelVersions) < 2 {
		p.addErrorf(pos.Start, "multiple_version_override: must specify at least 2 versions, found %d", len(override.BazelVersions))
	}

	override.Registry = buildutil.String(call, "registry")

	return override
}

// listIsCountable reports whether the keyword argument called name is absent
// or a list of string literals, and the call has no * or ** argument that
// could supply it.
func listIsCountable(call *build.CallExpr, name string) bool {
	for _, arg := range call.List {
		if _, star := arg.(*build.UnaryExpr); star {
			return false
		}
		assign, ok := arg.(*build.AssignExpr)
		if !ok {
			continue
		}
		key, isIdent := assign.LHS.(*build.Ident)
		if !isIdent || key.Name != name {
			continue
		}
		list, isList := assign.RHS.(*build.ListExpr)
		if !isList {
			return false
		}
		for _, elem := range list.List {
			if _, isString := elem.(*build.StringExpr); !isString {
				return false
			}
		}
		return true
	}
	return true
}

// gitOverrideKnownKwargs lists the kwargs that GitOverride captures as
// typed fields. Any other kwarg is forwarded to git_repository by
// Bazel; we preserve them in GitOverride.ExtraKwargs.
var gitOverrideKnownKwargs = map[string]bool{
	"module_name":     true,
	"remote":          true,
	"commit":          true,
	"tag":             true,
	"branch":          true,
	"patches":         true,
	"patch_cmds":      true,
	"patch_strip":     true,
	"init_submodules": true,
	"strip_prefix":    true,
	"verbose":         true,
}

func (p *Parser) parseGitOverride(call *build.CallExpr, pos Span) *GitOverride {
	m, ok := p.parseRequiredModuleName(call, pos, "git_override")
	if !ok {
		return nil
	}

	return &GitOverride{
		Pos:            pos,
		Module:         m,
		Remote:         buildutil.String(call, "remote"),
		Commit:         buildutil.String(call, "commit"),
		Tag:            buildutil.String(call, "tag"),
		Branch:         buildutil.String(call, "branch"),
		Patches:        buildutil.StringList(call, "patches"),
		PatchCmds:      buildutil.StringList(call, "patch_cmds"),
		PatchStrip:     buildutil.Int(call, "patch_strip"),
		InitSubmodules: buildutil.Bool(call, "init_submodules"),
		StripPrefix:    buildutil.String(call, "strip_prefix"),
		Verbose:        buildutil.Bool(call, "verbose"),
		ExtraKwargs:    p.collectExtraKwargs(call, gitOverrideKnownKwargs),
	}
}

// archiveOverrideKnownKwargs lists the kwargs that ArchiveOverride captures
// as typed fields. Any other kwarg is forwarded to http_archive by Bazel;
// we preserve them in ArchiveOverride.ExtraKwargs.
var archiveOverrideKnownKwargs = map[string]bool{
	"module_name":  true,
	"urls":         true,
	"integrity":    true,
	"strip_prefix": true,
	"patches":      true,
	"patch_cmds":   true,
	"patch_strip":  true,
}

func (p *Parser) parseArchiveOverride(call *build.CallExpr, pos Span) *ArchiveOverride {
	m, ok := p.parseRequiredModuleName(call, pos, "archive_override")
	if !ok {
		return nil
	}

	return &ArchiveOverride{
		Pos:         pos,
		Module:      m,
		URLs:        buildutil.StringList(call, "urls"),
		Integrity:   buildutil.String(call, "integrity"),
		StripPrefix: buildutil.String(call, "strip_prefix"),
		Patches:     buildutil.StringList(call, "patches"),
		PatchCmds:   buildutil.StringList(call, "patch_cmds"),
		PatchStrip:  buildutil.Int(call, "patch_strip"),
		ExtraKwargs: p.collectExtraKwargs(call, archiveOverrideKnownKwargs),
	}
}

// collectExtraKwargs returns every named kwarg in the call that isn't
// in the known set, in source order. Use this for directives like
// git_override / archive_override that Bazel forwards as open kwargs
// to underlying repo rules.
func (p *Parser) collectExtraKwargs(call *build.CallExpr, known map[string]bool) []KwargEntry {
	var out []KwargEntry
	for _, arg := range call.List {
		assign, ok := arg.(*build.AssignExpr)
		if !ok {
			continue
		}
		lhs, ok := assign.LHS.(*build.Ident)
		if !ok {
			continue
		}
		if known[lhs.Name] {
			continue
		}
		out = append(out, KwargEntry{
			Pos:   p.span(assign),
			Name:  lhs.Name,
			Value: buildutil.ExtractValue(assign.RHS),
		})
	}
	return out
}

func (p *Parser) parseLocalPathOverride(call *build.CallExpr, pos Span) *LocalPathOverride {
	m, ok := p.parseRequiredModuleName(call, pos, "local_path_override")
	if !ok {
		return nil
	}

	path := buildutil.String(call, "path")
	if path == "" {
		p.addErrorf(pos.Start, "local_path_override: missing required 'path'")
	}

	return &LocalPathOverride{
		Pos:    pos,
		Module: m,
		Path:   path,
	}
}

func (p *Parser) parseRegisterToolchains(call *build.CallExpr, pos Span) *RegisterToolchains {
	reg := &RegisterToolchains{Pos: pos}

	// Positional args are the toolchain patterns
	for _, arg := range call.List {
		if str, ok := arg.(*build.StringExpr); ok {
			reg.Patterns = append(reg.Patterns, str.Value)
		}
	}

	reg.DevDependency = buildutil.Bool(call, "dev_dependency")
	return reg
}

func (p *Parser) parseRegisterExecutionPlatforms(call *build.CallExpr, pos Span) *RegisterExecutionPlatforms {
	reg := &RegisterExecutionPlatforms{Pos: pos}

	// Positional args are the platform patterns
	for _, arg := range call.List {
		if str, ok := arg.(*build.StringExpr); ok {
			reg.Patterns = append(reg.Patterns, str.Value)
		}
	}

	reg.DevDependency = buildutil.Bool(call, "dev_dependency")
	return reg
}

func (p *Parser) parseUseRepoRule(call *build.CallExpr, pos Span) *UseRepoRule {
	rule := &UseRepoRule{Pos: pos}

	// use_repo_rule takes two positional args: bzl_file and rule_name
	if len(call.List) >= 1 {
		if str, ok := call.List[0].(*build.StringExpr); ok {
			rule.RuleFile = str.Value
		}
	}
	if len(call.List) >= 2 {
		if str, ok := call.List[1].(*build.StringExpr); ok {
			rule.RuleName = str.Value
		}
	}

	// Also check named parameters
	if file := buildutil.String(call, "repo_rule_bzl_file"); file != "" {
		rule.RuleFile = file
	}
	if name := buildutil.String(call, "repo_rule_name"); name != "" {
		rule.RuleName = name
	}

	return rule
}

func (p *Parser) parseInjectRepo(call *build.CallExpr, pos Span) *InjectRepo {
	extension, repos := extensionRepoMappings(call)
	return &InjectRepo{Pos: pos, Extension: extension, Repos: repos}
}

func (p *Parser) parseOverrideRepo(call *build.CallExpr, pos Span) *OverrideRepo {
	extension, repos := extensionRepoMappings(call)
	return &OverrideRepo{Pos: pos, Extension: extension, Repos: repos}
}

// extensionRepoMappings reads the extension proxy and the literal mappings
// shared by inject_repo and override_repo. Positional names are self-mappings;
// a literal **dict can name repos that aren't Starlark identifiers.
func extensionRepoMappings(call *build.CallExpr) (string, map[string]string) {
	repos := make(map[string]string)
	if len(call.List) == 0 {
		return "", repos
	}
	var extension string
	if ident, ok := call.List[0].(*build.Ident); ok {
		extension = ident.Name
	}
	for _, arg := range call.List[1:] {
		switch a := arg.(type) {
		case *build.StringExpr:
			repos[a.Value] = a.Value
		case *build.AssignExpr:
			key, keyOK := a.LHS.(*build.Ident)
			value, valueOK := a.RHS.(*build.StringExpr)
			if keyOK && valueOK {
				repos[key.Name] = value.Value
			}
		case *build.UnaryExpr:
			dict, ok := a.X.(*build.DictExpr)
			if !ok || a.Op != "**" {
				continue
			}
			for _, kv := range dict.List {
				key, keyOK := kv.Key.(*build.StringExpr)
				value, valueOK := kv.Value.(*build.StringExpr)
				if keyOK && valueOK {
					repos[key.Value] = value.Value
				}
			}
		}
	}
	return extension, repos
}

func (p *Parser) parseFlagAlias(call *build.CallExpr, pos Span) *FlagAlias {
	alias := &FlagAlias{Pos: pos}

	alias.Name = buildutil.String(call, "name")
	alias.StarlarkFlag = buildutil.String(call, "starlark_flag")

	if alias.Name == "" {
		p.addErrorf(pos.Start, "flag_alias: missing required 'name' attribute")
	}
	if alias.StarlarkFlag == "" {
		p.addErrorf(pos.Start, "flag_alias: missing required 'starlark_flag' attribute")
	}

	return alias
}

// Helper methods for extracting attributes

// span returns the half-open [start, end) source range of expr.
// Used to populate the Pos field of every typed statement so
// downstream tooling can render underlines and fold ranges.
func (p *Parser) span(expr build.Expr) Span {
	start, end := expr.Span()
	return Span{
		Start: Position{Filename: p.filename, Line: start.Line, Column: start.LineRune, Offset: start.Byte},
		End:   Position{Filename: p.filename, Line: end.Line, Column: end.LineRune, Offset: end.Byte},
	}
}

// stringArg locates the string literal value of the first keyword argument
// called name, or returns the zero StringArg when there is none.
func (p *Parser) stringArg(call *build.CallExpr, name string) StringArg {
	for _, arg := range call.List {
		assign, ok := arg.(*build.AssignExpr)
		if !ok {
			continue
		}
		key, isIdent := assign.LHS.(*build.Ident)
		if !isIdent || key.Name != name {
			continue
		}
		str, isString := assign.RHS.(*build.StringExpr)
		if !isString {
			return StringArg{}
		}
		literal := p.span(str)
		skip := 1
		if str.TripleQuote {
			skip = 3
		}
		if tok := str.Token; tok != "" && (tok[0] == 'r' || tok[0] == 'R') {
			skip++
		}
		closing := 1
		if str.TripleQuote {
			closing = 3
		}
		content := literal
		content.Start.Column += skip
		content.Start.Offset += skip
		content.End.Column -= closing
		content.End.Offset -= closing
		return StringArg{Value: str.Value, Literal: literal, Content: content}
	}
	return StringArg{}
}

func (p *Parser) addErrorf(pos Position, format string, args ...any) {
	p.errors = append(p.errors, &ParseError{
		Pos:     pos,
		Message: fmt.Sprintf(format, args...),
	})
}

func (p *Parser) addWarningf(pos Position, format string, args ...any) {
	p.warnings = append(p.warnings, &ParseError{
		Pos:     pos,
		Message: fmt.Sprintf(format, args...),
	})
}

// parseRequiredModuleName extracts and validates the module_name attribute.
// Returns the module and true on success, or zero value and false on error.
// Errors are added to the parser's error list.
func (p *Parser) parseRequiredModuleName(call *build.CallExpr, pos Span, funcName string) (label.Module, bool) {
	moduleName := buildutil.String(call, "module_name")
	if moduleName == "" {
		p.addErrorf(pos.Start, "%s: missing required 'module_name'", funcName)
		return label.Module{}, false
	}

	m, err := label.NewModule(moduleName)
	if err != nil {
		p.addErrorf(pos.Start, "%s: invalid module_name: %v", funcName, err)
		return label.Module{}, false
	}
	return m, true
}

// linkExtensionTags attaches each ExtensionTagCall to the
// UseExtension whose Variable matches and returns the statement
// slice with the consumed calls removed. Orphan calls (no matching
// use_extension) stay in place.
func linkExtensionTags(stmts []Statement) []Statement {
	extByVar := map[string]*UseExtension{}
	for _, s := range stmts {
		if ue, ok := s.(*UseExtension); ok {
			if _, exists := extByVar[ue.Variable]; !exists {
				extByVar[ue.Variable] = ue
			}
		}
	}
	out := stmts[:0]
	for _, s := range stmts {
		tc, isTagCall := s.(*ExtensionTagCall)
		if !isTagCall {
			out = append(out, s)
			continue
		}
		ue, ok := extByVar[tc.Extension]
		if !ok {
			out = append(out, s)
			continue
		}
		ue.Tags = append(ue.Tags, ExtensionTag{
			Pos:        tc.Pos,
			Name:       tc.TagName,
			Attributes: tc.Attributes,
		})
	}
	return out
}
