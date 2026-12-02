// Package ast provides AST types for MODULE.bazel files.
// It wraps the vendored buildtools parser with higher-level types.
package ast

import (
	"github.com/albertocavalcante/go-bzlmod-ast/bazelversion"
	"github.com/albertocavalcante/go-bzlmod-ast/label"
	"github.com/albertocavalcante/go-bzlmod-ast/third_party/buildtools/build"
)

// Position represents a source position for diagnostics. A point;
// pair it with [Span] when both ends of a token / statement are
// useful.
//
// Offset is the zero-based byte offset into the file's source, so
// src[Span.Start.Offset:Span.End.Offset] is the spanned text. It is
// relative to the file named by Filename, which for a statement from
// an included file is that file, not the root. Line and Column are
// one-based; Column counts runes, not bytes.
type Position struct {
	Filename string
	Line     int
	Column   int
	Offset   int
}

// Span is a half-open source range [Start, End). Both ends carry
// Filename, Line, Column, and Offset, suitable for rendering underlines,
// fold ranges, or links back to the source.
//
// Statements expose their Span via the [Statement] interface; the
// same span is reachable as the typed struct's Pos field.
type Span struct {
	Start Position
	End   Position
}

// StringArg locates the string literal that is the value of a keyword
// argument, so an editor can replace it in place. The zero value means the
// argument is absent or its value is not a string literal.
type StringArg struct {
	// Value is the decoded string.
	Value string
	// Literal spans the whole literal: any r prefix, the quotes and the text
	// between them.
	Literal Span
	// Content spans the raw source text between the quotes, excluding the
	// quotes and any r prefix. Escapes are not decoded there: for
	// "1\x2e0" the Content text is `1\x2e0` while Value is "1.0". Replacing
	// src[Content.Start.Offset:Content.End.Offset] keeps the author's quote
	// style, but the new text is written verbatim, so it must be valid for that
	// quote style (no unescaped quote or backslash, no newline in a
	// single-line literal).
	Content Span
}

// IsZero reports whether the argument is absent or not a string literal.
func (a StringArg) IsZero() bool { return a.Literal.Start.Line == 0 }

// ModuleFile represents a parsed MODULE.bazel file.
type ModuleFile struct {
	Path       string
	Statements []Statement
	Comments   []*Comment
	raw        *build.File
}

// Raw returns the underlying buildtools File for advanced use cases.
func (f *ModuleFile) Raw() *build.File {
	return f.raw
}

// Statement is the interface for all MODULE.bazel statements.
type Statement interface {
	Span() Span
	isStatement()
}

// Comment represents a comment in the source.
type Comment struct {
	Pos  Span
	Text string
}

// KwargEntry is one keyword argument captured verbatim from source.
// Used by git_override and archive_override, which Bazel forwards
// to git_repository / http_archive as open kwargs — there's no
// closed kwarg set to type-check against. KwargEntry preserves
// the source-order list, the raw value (string / int / bool /
// []string / nested map), and the span for diagnostics.
type KwargEntry struct {
	Pos   Span
	Name  string
	Value any
}

// ModuleDecl represents a module() declaration.
type ModuleDecl struct {
	Pos  Span
	Name label.Module
	// Version is the version as a label.Version, which needs a numeric first
	// identifier; it is the zero value for a version Bazel accepts but
	// label.Version cannot hold, such as "snapshot". BazelVersion is always the
	// parsed version when one is declared.
	Version            label.Version
	BazelVersion       bazelversion.Version
	CompatibilityLevel int
	RepoName           label.ApparentRepo
	BazelCompatibility []string
	// NameArg and VersionArg locate the name and version string literals.
	NameArg, VersionArg StringArg
}

func (m *ModuleDecl) Span() Span   { return m.Pos }
func (m *ModuleDecl) isStatement() {}

// BazelDep represents a bazel_dep() declaration.
type BazelDep struct {
	Pos Span
	// NameArg and VersionArg locate the name and version string literals.
	NameArg, VersionArg StringArg
	Name                label.Module
	// Version is the version as a label.Version, which needs a numeric first
	// identifier; it is the zero value for a version Bazel accepts but
	// label.Version cannot hold, such as "snapshot", and for a bazel_dep with
	// no version. BazelVersion is the parsed version, empty when none is declared.
	Version               label.Version
	BazelVersion          bazelversion.Version
	MaxCompatibilityLevel int
	RepoName              label.ApparentRepo
	DevDependency         bool
	// IsNodepDep is true when the source declared repo_name=None
	// literally, signaling a nodep dependency: the version flows
	// into module selection but no repo edge is created. An
	// omitted repo_name yields a regular bazel_dep with empty
	// RepoName, not a nodep dep.
	IsNodepDep bool
}

func (b *BazelDep) Span() Span   { return b.Pos }
func (b *BazelDep) isStatement() {}

// UseExtension represents a use_extension() call.
type UseExtension struct {
	// Pos spans only the use_extension(...) call, not an assignment
	// around it: for `go = use_extension(...)` the span starts at
	// `use_extension`, after `go = `. An editor removing the statement
	// must also remove the assignment.
	Pos           Span
	ExtensionFile label.ApparentLabel
	ExtensionName label.StarlarkIdentifier
	// Variable is the LHS identifier of the use_extension assignment
	// (e.g. for `gosdk = use_extension(...)`, Variable is "gosdk").
	// Subsequent use_repo / tag calls reference this name to link
	// back to the use_extension declaration. Empty when the call is
	// at the top level without an assignment (rare but valid).
	Variable      string
	DevDependency bool
	Isolate       bool
	// Tags contains the tag calls made on this extension proxy.
	Tags []ExtensionTag
}

func (u *UseExtension) Span() Span   { return u.Pos }
func (u *UseExtension) isStatement() {}

// ExtensionTag represents a tag call on a module extension proxy.
type ExtensionTag struct {
	Pos        Span
	Name       string
	Attributes map[string]any
}

// UseRepo represents a use_repo() call.
type UseRepo struct {
	Pos Span
	// ExtensionVariable is the LHS identifier of the use_extension
	// whose proxy this use_repo references (the first positional
	// arg to use_repo). Empty when the first arg isn't a bare
	// identifier (rare; the call would be invalid anyway).
	ExtensionVariable string
	// Repos are the positional repo names imported by this use_repo
	// (the simple `use_repo(ext, "repo_a", "repo_b")` form).
	Repos []string
	// Renames are the named-kwarg aliases imported by this use_repo
	// (`use_repo(ext, my_alias = "remote_repo")` shape). Key is the
	// local alias, value is the upstream repo name. Empty when no
	// kwargs are used.
	Renames       map[string]string
	DevDependency bool
}

func (u *UseRepo) Span() Span   { return u.Pos }
func (u *UseRepo) isStatement() {}

// Override is the interface for all override types.
type Override interface {
	Statement
	ModuleName() label.Module
	isOverride()
}

// SingleVersionOverride represents single_version_override().
type SingleVersionOverride struct {
	Pos    Span
	Module label.Module
	// Version is the pinned version as a label.Version, the zero value when
	// label.Version cannot hold it (such as "snapshot") or none is set.
	// BazelVersion is the parsed version, empty when none is set; prefer it.
	Version      label.Version
	BazelVersion bazelversion.Version
	Registry     string
	Patches      []string
	PatchCmds    []string
	PatchStrip   int
}

func (o *SingleVersionOverride) Span() Span               { return o.Pos }
func (o *SingleVersionOverride) ModuleName() label.Module { return o.Module }
func (o *SingleVersionOverride) isStatement()             {}
func (o *SingleVersionOverride) isOverride()              {}

// MultipleVersionOverride represents multiple_version_override().
type MultipleVersionOverride struct {
	Pos    Span
	Module label.Module
	// Versions holds the allowed versions label.Version can represent, so it
	// can be shorter than the declaration. BazelVersions holds every allowed
	// version, in order; prefer it.
	Versions      []label.Version
	BazelVersions []bazelversion.Version
	Registry      string
}

func (o *MultipleVersionOverride) Span() Span               { return o.Pos }
func (o *MultipleVersionOverride) ModuleName() label.Module { return o.Module }
func (o *MultipleVersionOverride) isStatement()             {}
func (o *MultipleVersionOverride) isOverride()              {}

// GitOverride represents git_override().
//
// Bazel forwards all kwargs except module_name to the underlying
// git_repository repo rule via extraKeywords. The fields below cover
// the commonly-used kwargs; anything else lands in ExtraKwargs so
// no information is lost.
type GitOverride struct {
	Pos            Span
	Module         label.Module
	Remote         string
	Commit         string
	Tag            string
	Branch         string
	Patches        []string
	PatchCmds      []string
	PatchStrip     int
	InitSubmodules bool
	StripPrefix    string
	// Verbose mirrors the verbose= kwarg, enabling verbose patch
	// output when Bazel applies the override.
	Verbose bool
	// ExtraKwargs preserves any kwargs not represented by the typed
	// fields above. Source order is preserved. Bazel itself accepts
	// arbitrary kwargs here (forwarded to git_repository), so the
	// set isn't closed.
	ExtraKwargs []KwargEntry
}

func (o *GitOverride) Span() Span               { return o.Pos }
func (o *GitOverride) ModuleName() label.Module { return o.Module }
func (o *GitOverride) isStatement()             {}
func (o *GitOverride) isOverride()              {}

// ArchiveOverride represents archive_override().
//
// Bazel forwards all kwargs except module_name to the underlying
// http_archive repo rule via extraKeywords. The fields below cover
// the commonly-used kwargs; anything else lands in ExtraKwargs so
// no information is lost.
type ArchiveOverride struct {
	Pos         Span
	Module      label.Module
	URLs        []string
	Integrity   string
	StripPrefix string
	Patches     []string
	PatchCmds   []string
	PatchStrip  int
	// ExtraKwargs preserves any kwargs not represented by the typed
	// fields above. Source order is preserved. Bazel itself accepts
	// arbitrary kwargs here (forwarded to http_archive), so the
	// set isn't closed.
	ExtraKwargs []KwargEntry
}

func (o *ArchiveOverride) Span() Span               { return o.Pos }
func (o *ArchiveOverride) ModuleName() label.Module { return o.Module }
func (o *ArchiveOverride) isStatement()             {}
func (o *ArchiveOverride) isOverride()              {}

// LocalPathOverride represents local_path_override().
type LocalPathOverride struct {
	Pos    Span
	Module label.Module
	Path   string
}

func (o *LocalPathOverride) Span() Span               { return o.Pos }
func (o *LocalPathOverride) ModuleName() label.Module { return o.Module }
func (o *LocalPathOverride) isStatement()             {}
func (o *LocalPathOverride) isOverride()              {}

// RegisterToolchains represents register_toolchains().
type RegisterToolchains struct {
	Pos           Span
	Patterns      []string
	DevDependency bool
}

func (r *RegisterToolchains) Span() Span   { return r.Pos }
func (r *RegisterToolchains) isStatement() {}

// RegisterExecutionPlatforms represents register_execution_platforms().
type RegisterExecutionPlatforms struct {
	Pos           Span
	Patterns      []string
	DevDependency bool
}

func (r *RegisterExecutionPlatforms) Span() Span   { return r.Pos }
func (r *RegisterExecutionPlatforms) isStatement() {}

// Include represents an include() statement (Bazel 7.2+).
// Only root modules and modules with non-registry overrides can use include().
// [ExpandIncludes] splices the included files into an [ExpandedFile].
type Include struct {
	Pos   Span
	Label string
	// DevDependency mirrors include(..., dev_dependency = True) (Bazel 9.3+).
	DevDependency bool
}

func (i *Include) Span() Span   { return i.Pos }
func (i *Include) isStatement() {}

// ExtensionTagCall represents a method call on an extension proxy.
// e.g., go_sdk.from_file(name = "...", go_mod = "...")
type ExtensionTagCall struct {
	Pos        Span
	Extension  string         // The extension variable name (e.g., "go_sdk")
	TagName    string         // The method/tag name (e.g., "from_file")
	Attributes map[string]any // Named attributes
	Raw        build.Expr     // Original expression for advanced parsing
}

func (e *ExtensionTagCall) Span() Span   { return e.Pos }
func (e *ExtensionTagCall) isStatement() {}

// UseRepoRule represents a use_repo_rule() call.
// Returns a proxy for directly invoking a repository rule.
type UseRepoRule struct {
	// Pos spans only the use_repo_rule(...) call, not an assignment
	// around it: for `http = use_repo_rule(...)` the span starts at
	// `use_repo_rule`, after `http = `. An editor removing the statement
	// must also remove the assignment.
	Pos      Span
	RuleFile string // The .bzl file containing the rule
	RuleName string // The repository rule name
}

func (u *UseRepoRule) Span() Span   { return u.Pos }
func (u *UseRepoRule) isStatement() {}

// RepoRuleCall represents an invocation of a repo rule proxy from use_repo_rule().
// e.g., http_archive = use_repo_rule("@bazel_tools//tools/build_defs/repo:http.bzl", "http_archive")
//
//	http_archive(name = "foo", ...)
type RepoRuleCall struct {
	Pos        Span
	RuleName   string         // The repo rule being invoked
	RepoName   string         // The name attribute (required)
	Attributes map[string]any // All other attributes
	Raw        build.Expr
}

func (r *RepoRuleCall) Span() Span   { return r.Pos }
func (r *RepoRuleCall) isStatement() {}

// InjectRepo represents an inject_repo() call.
// Adds new repos to an extension's scope.
type InjectRepo struct {
	Pos       Span
	Extension string            // The extension proxy name
	Repos     map[string]string // Map of apparent name to injected repo
}

func (i *InjectRepo) Span() Span   { return i.Pos }
func (i *InjectRepo) isStatement() {}

// OverrideRepo represents an override_repo() call.
// Overrides repos defined by an extension with other repos.
type OverrideRepo struct {
	Pos       Span
	Extension string            // The extension proxy name
	Repos     map[string]string // Map of repo to override to replacement repo
}

func (o *OverrideRepo) Span() Span   { return o.Pos }
func (o *OverrideRepo) isStatement() {}

// FlagAlias represents a flag_alias() call (Bazel 8+).
// Maps a command-line flag to a Starlark flag.
type FlagAlias struct {
	Pos          Span
	Name         string // The flag name (without --)
	StarlarkFlag string // The Starlark flag label
}

func (f *FlagAlias) Span() Span   { return f.Pos }
func (f *FlagAlias) isStatement() {}

// UnknownStatement represents an unrecognized statement for forward compatibility.
type UnknownStatement struct {
	Pos      Span
	FuncName string
	Raw      build.Expr
}

func (u *UnknownStatement) Span() Span   { return u.Pos }
func (u *UnknownStatement) isStatement() {}
