# Changelog

All notable changes to go-bzlmod-ast are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `ParseSyntax` reads a syntax tree that was changed after parsing, for
  example by a caller that replaced names with their values. Results keep the
  positions of the nodes.
- `edit.SetModuleVersion` adds a version after the module name or replaces
  a literal version while preserving surrounding comments and line endings.
  It rejects computed versions and calls with unpacked arguments.
- `SingleVersionOverride.BazelVersion` and `MultipleVersionOverride.BazelVersions`
  — the override versions parsed with `bazelversion`. `Version` and `Versions`
  stay `label.Version`, hold only versions it can represent, and should be
  replaced by the new fields.
- `BazelDep.BazelVersion` and `ModuleDecl.BazelVersion` — the declared version
  parsed with `bazelversion`. `Version` (a `label.Version`) stays for
  compatibility and is the zero value when `label.Version` cannot hold the
  version, such as `snapshot`. Consumers should read `BazelVersion` instead of
  `Version`: with `Version`, a `snapshot` dependency looks like one with no
  version.
- `edit` — byte-exact edits driven by the spans of package ast:
  `RemoveStatements`, `RemoveExtension`, `ReplaceString`, `Append` and
  `DetectEOL`. Spans are verified against a fresh parse of the source (a
  stale span is `ErrStale`), every result is parsed again, and an edit that
  adds a parse error, loses or merges another statement, or leaves a removed
  extension name referenced is refused with `ErrInvalidResult`.
- `bazelversion` — parse and order Bazel module versions as Bazel's
  `Version.parse` and `compareTo` do: text-first releases such as `snapshot`,
  unsigned 64-bit numeric identifiers, the empty version above all others, and
  `1.2` below `1.2.0`. `label.Version` is unchanged. The frozen corpus in
  `testdata/bazelversion/corpus.json` records which cases come from Bazel's
  `VersionTest` and which were derived by reading `Version.java`.
- `StringArg` and the `NameArg` / `VersionArg` fields of `ModuleDecl` and
  `BazelDep` — spans of the name and version string literals (whole literal
  and the text between the quotes), so an editor can replace a version in
  place and keep the author's quoting. Zero when absent or not a literal. The
  new fields break unkeyed composite literals of `ModuleDecl` and `BazelDep`.
- `Position.Offset` — zero-based byte offset of a position into its
  file, so `src[Span.Start.Offset:Span.End.Offset]` is the spanned text.
  Additive; code that builds `Position` with unkeyed fields must add the
  new field.
- `include.go` — `ExpandIncludes` / `ParseWithIncludes` splice
  `include()` files (read from an `io/fs.FS`) into a flat, bounded,
  provenance-carrying statement list; `IncludePath` resolves an
  include label to a root-relative path. `Include.DevDependency`
  mirrors Bazel 9.3's `dev_dependency` argument, which `spec.go` now
  lists.

### Changed

- `ParseContent` records a parse error for a `multiple_version_override` whose
  `versions` is a list of string literals with fewer than two entries, as Bazel
  9.3.3 rejects it (`ModuleFileGlobals.multipleVersionOverride`). A `versions`
  argument that is not such a literal list is left to Bazel. The statement is
  kept, like one with an invalid version, so treat a non-empty `Errors` as fatal.
- `single_version_override` and `multiple_version_override` validate their
  versions with `bazelversion`, as `bazel_dep` and `module` do: `snapshot` is
  accepted, and a version Bazel rejects (such as `1.0-a_b`) is an error.
- `ParseContent` validates the version of `bazel_dep` and `module` with
  `bazelversion` (Bazel 9.3.3's `Version.parse`) instead of `label.NewVersion`.
  Text-first versions such as `snapshot` or `A` are now accepted; versions Bazel
  rejects but `label.NewVersion` accepted (an underscore in a prerelease or
  build part, as in `1.0-a_b`) are now errors, with the `bazelversion` message.
  Overrides still use `label.Version`.
- `bazelversion.Version` is now comparable with `==` (equal exactly when
  `Compare` is 0) and usable as a map key; `Compare`, `Parse` and the accessors
  behave as before.
- `ParseContent` now records a parse error for a call that names a keyword
  argument twice (`bazel_dep(name = "a", name = "b")`, or a literal
  `**{"name": ...}` that collides with one), at the repeated occurrence, as
  `<callee>: duplicate keyword argument: <name>`, and drops that statement.
  Bazel rejects the whole file, so treat `len(result.Errors) > 0` as fatal:
  using the remaining statements silently changes the module graph. Before,
  the first occurrence won silently. Repeats inside nested calls or a
  non-literal `**` argument are not reported.
- `ParseContent` now records a parse error for an `include()` call that
  is not one positional string literal (plus an optional literal
  `dev_dependency`), such as `include(label = "...")`, and drops that
  statement, because Bazel rejects it as a syntax error.

Initial release:

- `parser.go` — `ParseFile(path)` and `ParseContent(filename, data)`
  returning a `*ParseResult` with the typed `*ModuleFile`, plus
  parse errors and warnings.
- `types.go` — `Statement` interface and concrete types for every
  recognized MODULE.bazel directive (`ModuleDecl`, `BazelDep`,
  `UseExtension`, `UseRepo`, the five `*Override` variants,
  `RegisterToolchains`, `RegisterExecutionPlatforms`, `Include`,
  `ExtensionTagCall`, `UseRepoRule`, `InjectRepo`, `OverrideRepo`,
  `FlagAlias`, `UnknownStatement`).
- `handler.go` — `Handler` interface, `Walk(file, handler)`,
  `BaseHandler` no-op embed, and two ready-made collectors
  (`DependencyCollector`, `OverrideCollector`).
- `label/` — typed `Module`, `Version`, `ApparentRepo`,
  `ApparentLabel`, `StarlarkIdentifier`.
- `buildutil/` — generic attribute-extraction helpers over the
  buildtools AST (`String`, `Bool`, `Int`, `StringList`,
  `ExtractValue`).
- `third_party/buildtools/` — vendored `bazelbuild/buildtools`
  parser (Apache-2.0).
