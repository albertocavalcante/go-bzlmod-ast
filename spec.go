package ast

import (
	"strconv"
	"strings"
)

// AttrSpec describes a single attribute of a MODULE.bazel directive and
// its Bazel-version lifecycle metadata.
//
// # Why per-major slices
//
// Bazel ships parallel LTS lines (7.x, 8.x, 9.x ...). The Bazel team
// frequently cherry-picks changes across branches at independent
// cadences, so any given lifecycle transition can land at different
// version numbers on different majors -- and may never land at all on
// some of them. Examples:
//
//   - A change first written for 9.2.0 may be backported to 8.7.0 the
//     same week. A user on 8.7.0 sees the new behavior; a user on
//     8.6.x or 9.1.x does NOT.
//   - A breaking change in 9.2.0 leaves users on 9.0.1 untouched, since
//     9.0.x predates 9.2.0 and no 9.0.x patch release backports it.
//   - A deprecation can ship to one branch and never to another. Bazel
//     7.x will simply EOL in Dec 2026 without ever receiving the
//     compatibility_level deprecation, even though it shipped to 8.x in
//     8.6.0 and 9.x in 9.1.0.
//
// A flat "transitioned at X.Y.Z" model collapses all this into a
// single point and gets every query above wrong. Instead, each
// lifecycle field (AddedIn, DeprecatedIn, NoopSince, RemovedIn) is a
// SLICE: one entry per major LTS branch where the transition landed,
// holding the FIRST version on that branch where it took effect.
//
// # Encoding invariants
//
// Each lifecycle slice MUST obey:
//
//  1. At most one entry per major. If the transition reaches a branch,
//     one entry records the earliest version on that branch where it
//     took effect; subsequent patches inherit the state.
//  2. Each entry is parseable as major.minor.patch (pre-release and
//     build suffixes are tolerated but ignored).
//  3. A nil/empty slice means the transition has not landed on ANY
//     in-scope branch. Use this when the attribute is still in its
//     prior state everywhere we track.
//
// Examples:
//
//	DeprecatedIn: ["8.6.0", "9.1.0"]     -> deprecated since 8.6.0 on 8.x,
//	                                       since 9.1.0 on 9.x, never on 7.x.
//	DeprecatedIn: nil                    -> not deprecated anywhere in scope.
//	AddedIn:      ["8.7.0", "9.2.0"]     -> backported new kwarg; 8.7.0+ on
//	                                       8.x, 9.2.0+ on 9.x.
//	RemovedIn:    ["9.5.0"]              -> deleted on 9.x in 9.5.0; still
//	                                       present on 8.x.
//
// # Query semantics
//
// IsAvailableAt / IsDeprecatedAt / IsNoopAt / IsRemovedAt each match
// the target version's MAJOR against the slice. A transition takes
// effect at the recorded version on that branch. Majors newer than
// the entire spec inherit only transitions recorded on the newest
// tracked branch, not cherry-picks confined to older branches.
//
// IsAvailableAt is the most useful composite: an attribute is
// "available" iff its AddedIn check passes (or AddedIn is empty -> the
// attribute was always present in the in-scope range) AND its
// RemovedIn check has NOT been reached.
//
// # Scope
//
// As of June 2026 the in-scope Bazel releases are 7.x, 8.x, and 9.x.
// Bazel 5.x and 6.x are explicitly EOL per the upstream release model
// (https://bazel.build/release) and are NOT covered. AddedIn=nil
// therefore means "available in 7.0.0 onward". Prune 7.x entries once
// it leaves Maintenance (scheduled Dec 2026).
//
// # Source of truth
//
// Per-attribute data comes from reading
// src/main/java/com/google/devtools/build/lib/bazel/bzlmod/
// ModuleFileGlobals.java at each relevant Bazel release tag. Refresh
// when a new Bazel minor or LTS lands -- crucially, check ALL active
// LTS branches because cherry-picks happen on a different cadence than
// the master release.
type AttrSpec struct {
	Name         string
	Doc          string
	AddedIn      []string
	DeprecatedIn []string
	NoopSince    []string
	RemovedIn    []string
}

// ModuleAttrs returns the canonical attribute spec for module().
//
// Reference: ModuleFileGlobals.java @StarlarkMethod(name = "module").
// Lifecycle anchors:
//
//   - compatibility_level was a functional field from 7.0.0 through
//     8.5.x and 9.0.x. It was deprecated and made a no-op in 8.6.0
//     (2026-02-26) and forward-ported to 9.1.0 (2026-04-20).
func ModuleAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "name", Doc: "Module name. Required for non-root modules."},
		{Name: "version", Doc: "Module version. Required for non-root modules."},
		{
			Name:         "compatibility_level",
			Doc:          "Originally tracked breaking changes. Deprecated no-op since 8.6.0 / 9.1.0.",
			DeprecatedIn: []string{"8.6.0", "9.1.0"},
			NoopSince:    []string{"8.6.0", "9.1.0"},
		},
		{Name: "repo_name", Doc: "Override the repo name representing this module."},
		{Name: "bazel_compatibility", Doc: "Allowed Bazel versions (e.g. \">=7.0.0\"). Informational; does not affect resolution."},
	}
}

// BazelDepAttrs returns the canonical attribute spec for bazel_dep().
//
// Reference: ModuleFileGlobals.java @StarlarkMethod(name = "bazel_dep").
// Lifecycle anchors:
//
//   - max_compatibility_level paired with compatibility_level and shared
//     its lifecycle: functional through 8.5.x / 9.0.x, deprecated no-op
//     starting at 8.6.0 (2026-02-26), forward-ported to 9.1.0
//     (2026-04-20).
func BazelDepAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "name", Doc: "Module name to depend on. Required."},
		{Name: "version", Doc: "Minimum required version."},
		{
			Name:         "max_compatibility_level",
			Doc:          "Capped compatibility_level for the resolved version. Deprecated no-op since 8.6.0 / 9.1.0.",
			DeprecatedIn: []string{"8.6.0", "9.1.0"},
			NoopSince:    []string{"8.6.0", "9.1.0"},
		},
		{Name: "repo_name", Doc: "Apparent repo name to expose this dep under. Pass repo_name=None to mark as a nodep dependency."},
		{Name: "dev_dependency", Doc: "True if only needed in dev/test contexts."},
	}
}

// SingleVersionOverrideAttrs returns the canonical attribute spec for
// single_version_override(). Reference: ModuleFileGlobals.java
// @StarlarkMethod(name = "single_version_override").
func SingleVersionOverrideAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "module_name", Doc: "Module being overridden. Required."},
		{Name: "version", Doc: "Pinned version (optional; omit if only overriding registry or patches)."},
		{Name: "registry", Doc: "Override the registry URL for this module."},
		{Name: "patches", Doc: "List of label-string patches to apply."},
		{Name: "patch_cmds", Doc: "Shell commands run after patching (Linux/macOS)."},
		{Name: "patch_strip", Doc: "patch tool -p argument."},
	}
}

// MultipleVersionOverrideAttrs returns the canonical attribute spec for
// multiple_version_override(). Reference: ModuleFileGlobals.java
// @StarlarkMethod(name = "multiple_version_override").
func MultipleVersionOverrideAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "module_name", Doc: "Module being overridden. Required."},
		{Name: "versions", Doc: "Sorted list of allowed versions."},
		{Name: "registry", Doc: "Override the registry URL for this module."},
	}
}

// GitOverrideAttrs returns the commonly-used attribute spec for
// git_override(). NOTE: Bazel uses extraKeywords for git_override --
// all kwargs except module_name are forwarded to the underlying
// git_repository repo rule. The set listed here covers the typed
// fields on ast.GitOverride; anything else lands in ExtraKwargs.
// Reference: ModuleFileGlobals.java @StarlarkMethod(name = "git_override").
func GitOverrideAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "module_name", Doc: "Module being overridden. Required."},
		{Name: "remote", Doc: "Git repository URL."},
		{Name: "commit", Doc: "Commit hash to check out."},
		{Name: "tag", Doc: "Tag to check out."},
		{Name: "branch", Doc: "Branch to check out."},
		{Name: "patches", Doc: "List of label-string patches to apply."},
		{Name: "patch_cmds", Doc: "Shell commands run after patching (Linux/macOS)."},
		{Name: "patch_strip", Doc: "patch tool -p argument."},
		{Name: "init_submodules", Doc: "If true, initialize git submodules after checkout."},
		{Name: "strip_prefix", Doc: "Directory prefix to strip after checkout."},
		{Name: "verbose", Doc: "Verbose patch output."},
	}
}

// ArchiveOverrideAttrs returns the commonly-used attribute spec for
// archive_override(). NOTE: Bazel uses extraKeywords for
// archive_override -- all kwargs except module_name are forwarded to
// the underlying http_archive repo rule. The set listed here covers
// the typed fields on ast.ArchiveOverride; anything else lands in
// ExtraKwargs. Reference: ModuleFileGlobals.java @StarlarkMethod(name
// = "archive_override").
func ArchiveOverrideAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "module_name", Doc: "Module being overridden. Required."},
		{Name: "urls", Doc: "Download URLs to try in order."},
		{Name: "integrity", Doc: "Subresource Integrity hash."},
		{Name: "strip_prefix", Doc: "Directory prefix to strip after extraction."},
		{Name: "patches", Doc: "List of label-string patches to apply."},
		{Name: "patch_cmds", Doc: "Shell commands run after patching (Linux/macOS)."},
		{Name: "patch_strip", Doc: "patch tool -p argument."},
	}
}

// LocalPathOverrideAttrs returns the canonical attribute spec for
// local_path_override(). Reference: ModuleFileGlobals.java
// @StarlarkMethod(name = "local_path_override").
func LocalPathOverrideAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "module_name", Doc: "Module being overridden. Required."},
		{Name: "path", Doc: "Local filesystem path to the module source. Required."},
	}
}

// UseExtensionAttrs returns the canonical attribute spec for
// use_extension(). Reference: ModuleFileGlobals.java
// @StarlarkMethod(name = "use_extension").
//
// All listed attributes have been part of use_extension since the
// earliest in-scope Bazel release (7.0.0), so AddedIn is empty.
func UseExtensionAttrs() []AttrSpec {
	return []AttrSpec{
		{Name: "extension_bzl_file", Doc: "Label of the .bzl file that defines the extension. Required."},
		{Name: "extension_name", Doc: "Name of the extension as defined in extension_bzl_file. Required."},
		{Name: "dev_dependency", Doc: "True if the extension's results should be confined to dev/test."},
		{Name: "isolate", Doc: "If true, isolate this usage from all other usages of the same extension."},
	}
}

// IncludeAttrs returns the canonical attribute spec for include().
// Reference: ModuleFileGlobals.java @StarlarkMethod(name =
// CompiledModuleFile.INCLUDE_IDENTIFIER) and CompiledModuleFile.java.
//
// include() landed in Bazel 7.2.0 on the 7.x branch. The 8.x and 9.x
// branches inherit it from their initial 8.0.0 / 9.0.0 releases. The
// directive doesn't have a per-attribute lifecycle of its own beyond
// "the directive exists": we record AddedIn on the single 'label'
// kwarg as a proxy for directive availability.
func IncludeAttrs() []AttrSpec {
	return []AttrSpec{
		{
			Name:    "label",
			Doc:     "Label of the MODULE.bazel fragment to include. Required (positional).",
			AddedIn: []string{"7.2.0", "8.0.0", "9.0.0"},
		},
		{
			Name:    "dev_dependency",
			Doc:     "If True, the include is ignored unless this is the root module and --ignore_dev_dependency is unset. Must be a literal True or False.",
			AddedIn: []string{"9.3.0"},
		},
	}
}

// OverrideRepoAttrs returns the canonical attribute spec for
// override_repo(). Reference: ModuleFileGlobals.java @StarlarkMethod(name
// = "override_repo").
//
// override_repo() landed in 7.4.0 on the 7.x branch and was carried
// into the 8.x line at 8.0.0 and the 9.x line at 9.0.0.
func OverrideRepoAttrs() []AttrSpec {
	return []AttrSpec{
		{
			Name:    "extension_proxy",
			Doc:     "use_extension proxy whose repo namespace is being overridden. Required (positional).",
			AddedIn: []string{"7.4.0", "8.0.0", "9.0.0"},
		},
	}
}

// InjectRepoAttrs returns the canonical attribute spec for
// inject_repo(). Reference: ModuleFileGlobals.java @StarlarkMethod(name
// = "inject_repo").
//
// inject_repo() landed in 7.4.0 on the 7.x branch and was carried into
// the 8.x line at 8.0.0 and the 9.x line at 9.0.0.
func InjectRepoAttrs() []AttrSpec {
	return []AttrSpec{
		{
			Name:    "extension_proxy",
			Doc:     "use_extension proxy whose repo namespace is being extended. Required (positional).",
			AddedIn: []string{"7.4.0", "8.0.0", "9.0.0"},
		},
	}
}

// FlagAliasAttrs returns the canonical attribute spec for flag_alias().
// Reference: ModuleFileGlobals.java @StarlarkMethod(name = "flag_alias").
//
// flag_alias() has a non-monotone history: it was added to the 7.x
// branch in 7.7.0, REMOVED from the 8.x branch in 8.0.0 (so 8.0.x
// through 8.4.x do not have it), then RE-ADDED in 8.5.0, and present
// in 9.0.0 onward. The per-major AddedIn slice captures the actual
// earliest-presence on each branch.
//
// The kwarg is `starlark_flag` (not `flag` as one might guess) -- this
// pairs the public CLI flag name with the underlying Starlark
// build-setting label, e.g. flag_alias(name="foo", starlark_flag=
// "//defs:foo"). The directive itself was a documented no-op on 7.x
// and is wired up for real on 9.x.
func FlagAliasAttrs() []AttrSpec {
	return []AttrSpec{
		{
			Name:    "name",
			Doc:     "Local alias name exposed on the Bazel command line. Required.",
			AddedIn: []string{"7.7.0", "8.5.0", "9.0.0"},
		},
		{
			Name:    "starlark_flag",
			Doc:     "Label of the Starlark build-setting flag the alias targets. Required.",
			AddedIn: []string{"7.7.0", "8.5.0", "9.0.0"},
		},
	}
}

// directiveAttrs maps a directive name (as it appears in MODULE.bazel
// source) to its attribute spec function.
var directiveAttrs = map[string]func() []AttrSpec{
	"module":                    ModuleAttrs,
	"bazel_dep":                 BazelDepAttrs,
	"single_version_override":   SingleVersionOverrideAttrs,
	"multiple_version_override": MultipleVersionOverrideAttrs,
	"git_override":              GitOverrideAttrs,
	"archive_override":          ArchiveOverrideAttrs,
	"local_path_override":       LocalPathOverrideAttrs,
	"use_extension":             UseExtensionAttrs,
	"include":                   IncludeAttrs,
	"override_repo":             OverrideRepoAttrs,
	"inject_repo":               InjectRepoAttrs,
	"flag_alias":                FlagAliasAttrs,
}

// Use one cutoff for all stages, even if a particular stage only
// has entries on older branches.
var newestTrackedMajor = func() int {
	var newest int
	for _, attrs := range directiveAttrs {
		for _, s := range attrs() {
			for _, stage := range [][]string{s.AddedIn, s.DeprecatedIn, s.NoopSince, s.RemovedIn} {
				for _, v := range stage {
					newest = max(newest, parseSemver3(v)[0])
				}
			}
		}
	}
	return newest
}()

// LookupAttr returns the AttrSpec for an attribute of a directive,
// or (zero, false) when the directive or attribute is unknown.
func LookupAttr(directive, attr string) (AttrSpec, bool) {
	fn, ok := directiveAttrs[directive]
	if !ok {
		return AttrSpec{}, false
	}
	for _, s := range fn() {
		if s.Name == attr {
			return s, true
		}
	}
	return AttrSpec{}, false
}

// IsAvailableAt reports whether the attribute is documented as present
// for the supplied Bazel version. An attribute is considered available
// when:
//
//   - AddedIn is empty or the addition has been reached, AND
//   - the removal has not been reached.
//
// Both checks follow the branch rules in [AttrSpec]. Returns false
// for unknown directive/attr.
func IsAvailableAt(directive, attr, bazelVersion string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	added := len(s.AddedIn) == 0 || reachedStageAt(s.AddedIn, bazelVersion)
	if !added {
		return false
	}
	if reachedStageAt(s.RemovedIn, bazelVersion) {
		return false
	}
	return true
}

// IsDeprecatedAt reports whether the attribute of the given directive
// is documented as deprecated for the supplied Bazel version. Resolution
// is per-major-branch: a 9.0.0 query matches the entry on the 9.x branch
// (if any), not whichever entry has the smallest version string. Returns
// false for unknown directive/attr and for attrs that have never been
// deprecated on the queried major branch. Newer majors inherit the
// newest tracked branch's deprecations as described in [AttrSpec].
//
// bazelVersion is in major.minor.patch form (e.g. "8.5.0"). Malformed
// input parses as (0,0,0), which is older than any real Bazel and so
// returns false unless the attribute was deprecated on the (nonexistent)
// 0.x branch.
func IsDeprecatedAt(directive, attr, bazelVersion string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return reachedStageAt(s.DeprecatedIn, bazelVersion)
}

// IsNoopAt reports whether the attribute of the given directive is
// documented as a no-op for the supplied Bazel version. Same per-major
// semantics as IsDeprecatedAt.
func IsNoopAt(directive, attr, bazelVersion string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return reachedStageAt(s.NoopSince, bazelVersion)
}

// IsRemovedAt reports whether the attribute is documented as removed
// for the supplied Bazel version (gone from the directive surface;
// passing it would be a Starlark evaluation error). Same per-major
// semantics as IsDeprecatedAt.
func IsRemovedAt(directive, attr, bazelVersion string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return reachedStageAt(s.RemovedIn, bazelVersion)
}

// IsDeprecatedAtHead is the policy-free query: "is this attribute
// deprecated in any in-scope release branch?". Useful for tools that
// don't pin a target Bazel version.
func IsDeprecatedAtHead(directive, attr string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return len(s.DeprecatedIn) > 0
}

// IsNoopAtHead is the policy-free counterpart for no-op status.
func IsNoopAtHead(directive, attr string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return len(s.NoopSince) > 0
}

// IsRemovedAtHead reports whether the attribute is documented as
// removed on any in-scope branch.
func IsRemovedAtHead(directive, attr string) bool {
	s, ok := LookupAttr(directive, attr)
	if !ok {
		return false
	}
	return len(s.RemovedIn) > 0
}

// reachedStageAt is the shared per-major-branch comparator. It picks
// the entry for the queried branch (or the newest tracked branch for
// later majors) and reports whether bazelVersion >= that entry.
//
// Invariant: stage has at most one entry per major. The first match
// wins; multiple entries with the same major are a malformed spec.
func reachedStageAt(stage []string, bazelVersion string) bool {
	target := parseSemver3(bazelVersion)
	// Cap only the branch lookup: 10.0.0 is later than even 9.3.0.
	branch := min(target[0], newestTrackedMajor)
	for _, v := range stage {
		entry := parseSemver3(v)
		if entry[0] != branch {
			continue
		}
		return compareSemverParts(target, entry) >= 0
	}
	return false
}

// compareSemver returns -1, 0, or +1 ordering a against b under simple
// major.minor.patch semantics. Pre-release suffixes ("-rc1", "+build")
// are ignored, matching how Bazel tags releases. An unparsable component
// is treated as 0, so malformed input compares as the smallest version.
func compareSemver(a, b string) int {
	return compareSemverParts(parseSemver3(a), parseSemver3(b))
}

func compareSemverParts(a, b [3]int) int {
	for i := range 3 {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func parseSemver3(v string) [3]int {
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.SplitN(v, ".", 3)
	var out [3]int
	for i := range 3 {
		if i >= len(parts) {
			break
		}
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		out[i] = n
	}
	return out
}
