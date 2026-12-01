# Changelog

All notable changes to go-bzlmod-ast are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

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

- `ParseContent` now records a parse error for a call that names a keyword
  argument twice (`bazel_dep(name = "a", name = "b")`), at the repeated
  occurrence, and drops that statement, because Bazel rejects it. Before, the
  first occurrence won silently.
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
