package label

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/albertocavalcante/go-bzlmod-ast/bazelversion"
)

// Version represents a validated Bazel module version.
//
// The version format is: RELEASE[-PRERELEASE][+BUILD]
// Where RELEASE is a sequence of dot-separated identifiers.
//
// Empty versions are valid and compare as the HIGHEST version,
// used by Bazel to signal NonRegistryOverride modules.
//
// Reference: https://github.com/bazelbuild/bazel/blob/master/src/main/java/com/google/devtools/build/lib/bazel/bzlmod/Version.java
type Version struct {
	raw        string
	major      int
	minor      int
	patch      int
	suffix     string // Optional suffix like ".1" or ".bcr.7"
	prerelease string
	build      string
	order      bazelversion.Version
	fallback   string // Nonempty only for versions outside Bazel's grammar.
}

// versionRegex matches Bazel module versions.
// Bazel allows more flexible versions than strict semver:
// - Single-part versions: 1
// - Two-part versions: 29.0
// - Three-part versions: 1.2.3
// - Four-part versions: 8.2.1.1 (common for buildifier, etc.)
// - BCR suffix versions: 1.3.1.bcr.7, 8.2.bcr.3 (BCR-specific patches)
// - Optional v-prefix: v1.2.3 (non-standard but found in BCR)
// - Prerelease with any format: 0.0.0-20241220-5e258e33
// - Build metadata: 1.2.3+build
//
// The regex captures: major, minor (optional), patch (optional), extra suffix (optional), prerelease, build
var versionRegex = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?((?:\.[a-zA-Z0-9]+)*)?(?:-([a-zA-Z0-9._-]+))?(?:\+([a-zA-Z0-9._-]+))?$`)

// commitSHARegex matches git commit SHAs used as versions (40 hex chars)
var commitSHARegex = regexp.MustCompile(`^[0-9a-f]{40}$`)

// NewVersion creates a validated Version from a string.
func NewVersion(s string) (Version, error) {
	if s == "" {
		return Version{}, nil // Empty version is valid for some contexts
	}

	v := Version{raw: s}
	// The label grammar also permits underscores in build metadata.
	// Strip it before parsing so it never affects the comparison key.
	key, _, _ := strings.Cut(s, "+")
	if !commitSHARegex.MatchString(s) {
		matches := versionRegex.FindStringSubmatch(s)
		if matches == nil {
			return Version{}, fmt.Errorf("invalid version %q: must follow version format", s)
		}

		v.major, _ = strconv.Atoi(matches[1])
		if matches[2] != "" {
			v.minor, _ = strconv.Atoi(matches[2])
		}
		if matches[3] != "" {
			v.patch, _ = strconv.Atoi(matches[3])
		}
		v.suffix = matches[4]
		v.prerelease = matches[5]
		v.build = matches[6]

		// Pad each short numeric release independently, so 1.2 and 1.2.0
		// also compare alike against a third version such as 1.2.0-rc.
		if matches[3] == "" && v.suffix == "" && s[0] != 'v' {
			key = matches[1] + "." + cmp.Or(matches[2], "0") + ".0"
			if v.prerelease != "" {
				key += "-" + v.prerelease
			}
		}
	}

	order, err := bazelversion.Parse(key)
	if err != nil {
		v.fallback = key
	} else {
		v.order = order
	}
	return v, nil
}

// MustVersion creates a Version or panics. Use only for constants/tests.
func MustVersion(s string) Version {
	v, err := NewVersion(s)
	if err != nil {
		panic(err)
	}
	return v
}

// String returns the version string.
func (v Version) String() string {
	return v.raw
}

// IsEmpty returns true if this is a zero-value Version.
func (v Version) IsEmpty() bool {
	return v.raw == ""
}

// Major returns the major version number.
func (v Version) Major() int {
	return v.major
}

// Minor returns the minor version number.
func (v Version) Minor() int {
	return v.minor
}

// Patch returns the patch version number.
func (v Version) Patch() int {
	return v.patch
}

// Suffix returns the optional version suffix (e.g., ".1" or ".bcr.7").
func (v Version) Suffix() string {
	return v.suffix
}

// HasSuffix returns true if this version has a suffix.
func (v Version) HasSuffix() bool {
	return v.suffix != ""
}

// Prerelease returns the pre-release identifier (e.g., "rc1", "alpha.1").
func (v Version) Prerelease() string {
	return v.prerelease
}

// Build returns the build metadata (e.g., "build.123").
func (v Version) Build() string {
	return v.build
}

// IsPrerelease returns true if this is a pre-release version.
func (v Version) IsPrerelease() bool {
	return v.prerelease != ""
}

// Compare returns -1, 0 or 1 as v is less than, equal to or greater
// than other. It uses Bazel's identifier order, ignoring build metadata
// and sorting the empty version highest. For compatibility, purely numeric
// releases with fewer than three components are padded with zeros, so
// 1.2 and 1.2.0 compare equal. This does not pad 1.bcr.2 or strip a v.
//
// Versions accepted only by label (such as 1.0.0-rc_1) sort by their
// comparison text before all Bazel versions.
func (v Version) Compare(other Version) int {
	// Keep the fallback group separate: switching to lexical comparison
	// whenever either operand fails to parse would break transitivity.
	switch {
	case v.fallback != "" && other.fallback != "":
		return strings.Compare(v.fallback, other.fallback)
	case v.fallback != "":
		return -1
	case other.fallback != "":
		return 1
	default:
		return v.order.Compare(other.order)
	}
}

// Less returns true if v < other.
func (v Version) Less(other Version) bool {
	return v.Compare(other) < 0
}

// Versions is a sortable slice of Version.
type Versions []Version

func (v Versions) Len() int           { return len(v) }
func (v Versions) Swap(i, j int)      { v[i], v[j] = v[j], v[i] }
func (v Versions) Less(i, j int) bool { return v[i].Less(v[j]) }
