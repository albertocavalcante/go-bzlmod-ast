// Package bazelversion parses and orders Bazel module versions as Bazel's
// Version.parse and compareTo do
// (src/main/java/com/google/devtools/build/lib/bazel/bzlmod/Version.java).
// It is kept apart from package label, whose Version has a different
// contract: it requires a numeric first identifier and treats 1.2 and 1.2.0
// alike, while Bazel orders 1.2 before 1.2.0.
//
// A version is RELEASE[-PRERELEASE][+BUILD]. RELEASE is dot-separated
// identifiers of [a-zA-Z0-9] and need not start with a digit ("snapshot" and
// "1.0.patch.3" are valid); PRERELEASE is dot-separated identifiers of
// [a-zA-Z0-9-]; BUILD is ignored. The empty string is a valid version that
// sorts above every other, which Bazel uses for a module taken from a
// non-registry override.
//
// "As Bazel does" holds for Bazel 7.6.0 and later in 7.x, 8.2.0 and later in
// 8.x, and 9.x; earlier releases overflowed on a numeric identifier above
// 2^31-1. The grammar and order have not changed since.
package bazelversion

import (
	"regexp"
	"strconv"
	"strings"
)

// pattern is Version.PATTERN. Release and prerelease are matched separately
// by group, so the release cannot contain '-' and the first '-' starts the
// prerelease.
var pattern = regexp.MustCompile(`^([a-zA-Z0-9.]+)(?:-([a-zA-Z0-9.-]+))?(?:\+[a-zA-Z0-9.-]+)?$`)

// ParseError describes a string that is not a Bazel version.
type ParseError struct {
	Version string
	Message string
}

func (e *ParseError) Error() string { return "bad version " + e.Version + ": " + e.Message }

// Identifier is one dot-separated segment of a release or prerelease.
type Identifier struct {
	numeric bool
	number  uint64
	text    string
}

// IsNumeric reports whether the identifier is all ASCII digits, in which case
// Number holds its value.
func (i Identifier) IsNumeric() bool { return i.numeric }

// Number returns the value of a numeric identifier, and 0 for any other.
func (i Identifier) Number() uint64 { return i.number }

// String returns the identifier as written, including leading zeros.
func (i Identifier) String() string { return i.text }

// Version is a parsed Bazel module version. The zero value is the empty
// version. A Version is comparable with ==, which is true exactly when
// Compare is 0 (the normalized strings are equal), so it can be a map key.
type Version struct {
	normalized string
	releaseLen int // length of the release part of normalized
}

// Parse parses s. It returns *ParseError for anything Bazel's Version.parse
// rejects, including an empty identifier ("1..0") and a numeric identifier
// that does not fit in 64 bits. On error the Version is the zero value, which
// is the empty version and sorts highest, so check the error before comparing.
func Parse(s string) (Version, error) {
	if s == "" {
		return Version{}, nil
	}
	m := pattern.FindStringSubmatch(s)
	if m == nil {
		return Version{}, &ParseError{Version: s, Message: "does not match version pattern"}
	}
	if _, err := parseIdentifiers(s, m[1]); err != nil {
		return Version{}, err
	}
	normalized := m[1]
	if m[2] != "" {
		if _, err := parseIdentifiers(s, m[2]); err != nil {
			return Version{}, err
		}
		normalized += "-" + m[2]
	}
	return Version{normalized: normalized, releaseLen: len(m[1])}, nil
}

func parseIdentifiers(version, part string) ([]Identifier, error) {
	segments := strings.Split(part, ".")
	out := make([]Identifier, len(segments))
	for i, seg := range segments {
		if seg == "" {
			return nil, &ParseError{Version: version, Message: "identifier is empty"}
		}
		if !isDigits(seg) {
			out[i] = Identifier{text: seg}
			continue
		}
		n, err := strconv.ParseUint(seg, 10, 64)
		if err != nil {
			return nil, &ParseError{Version: version, Message: "numeric version segment is too large: " + seg}
		}
		out[i] = Identifier{numeric: true, number: n, text: seg}
	}
	return out, nil
}

func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Release returns the identifiers of the release part.
func (v Version) Release() []Identifier { return v.releaseIDs() }

// Prerelease returns the identifiers of the prerelease part; none for a
// release.
func (v Version) Prerelease() []Identifier { return v.prereleaseIDs() }

// String returns the normalized version: the release and prerelease, without
// build metadata.
func (v Version) String() string { return v.normalized }

// IsEmpty reports whether v is the empty version.
func (v Version) IsEmpty() bool { return v.normalized == "" }

// IsPrerelease reports whether v has a prerelease part, which sorts it below
// the same release without one.
func (v Version) IsPrerelease() bool { return v.releaseLen < len(v.normalized) }

// releaseIDs and prereleaseIDs re-read the identifiers of an already validated
// normalized string, so they cannot fail.
func (v Version) releaseIDs() []Identifier {
	if v.normalized == "" {
		return nil
	}
	ids, _ := parseIdentifiers(v.normalized, v.normalized[:v.releaseLen])
	return ids
}

func (v Version) prereleaseIDs() []Identifier {
	if !v.IsPrerelease() {
		return nil
	}
	ids, _ := parseIdentifiers(v.normalized, v.normalized[v.releaseLen+1:])
	return ids
}

// Compare returns -1, 0 or 1 as v is lower than, equal to or higher than o,
// following Version.COMPARATOR (Version.java@9.3.3:182-186): the empty version is
// highest, then releases, then no-prerelease above prerelease, then
// prereleases, each as lexicographical lists of identifiers (a prefix is
// lower). Two versions compare equal exactly when their normalized strings are
// equal, so build metadata is ignored.
func (v Version) Compare(o Version) int {
	if v.IsEmpty() != o.IsEmpty() {
		if v.IsEmpty() {
			return 1
		}
		return -1
	}
	if c := compareIdentifierLists(v.normalized[:v.releaseLen], o.normalized[:o.releaseLen]); c != 0 {
		return c
	}
	if v.IsPrerelease() != o.IsPrerelease() {
		if v.IsPrerelease() {
			return -1
		}
		return 1
	}
	if !v.IsPrerelease() {
		return 0
	}
	return compareIdentifierLists(v.normalized[v.releaseLen+1:], o.normalized[o.releaseLen+1:])
}

// compareIdentifierLists compares two dot-separated lists of identifiers, as
// lexicographical(Identifier.COMPARATOR) does, reading the validated strings in
// place so a comparison allocates nothing: the first differing identifier
// decides, and a list that is a prefix of the other is lower.
func compareIdentifierLists(a, b string) int {
	for a != "" && b != "" {
		var x, y string
		x, a, _ = strings.Cut(a, ".")
		y, b, _ = strings.Cut(b, ".")
		if c := compareIdentifierText(x, y); c != 0 {
			return c
		}
	}
	switch {
	case a == "" && b != "":
		return -1
	case a != "" && b == "":
		return 1
	}
	return 0
}

// compareIdentifierText is Version.Identifier.COMPARATOR
// (Version.java@9.3.3:111-114) on two validated identifiers: digits-only
// identifiers sort before others and compare as unsigned numbers, then as text.
func compareIdentifierText(x, y string) int {
	xn, yn := isDigits(x), isDigits(y)
	if xn != yn {
		if xn {
			return -1
		}
		return 1
	}
	if xn {
		// Both fit in 64 bits (checked by Parse), so a shorter digit string
		// without leading zeros is the smaller number; compare numerically.
		nx, _ := strconv.ParseUint(x, 10, 64)
		ny, _ := strconv.ParseUint(y, 10, 64)
		if nx != ny {
			if nx < ny {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(x, y)
}

// Compare compares two parsed versions; see [Version.Compare].
func Compare(a, b Version) int { return a.Compare(b) }

// CompareStrings compares two version strings, falling back to plain string
// comparison when either does not parse. With a mix of valid and invalid
// strings that is not a consistent order (1.9 < 1.10 < 1.5_ < 1.9), so do not
// sort or take a maximum with it over input that may be invalid: Parse first
// and handle the error.
func CompareStrings(a, b string) int {
	va, errA := Parse(a)
	vb, errB := Parse(b)
	if errA != nil || errB != nil {
		return strings.Compare(a, b)
	}
	return va.Compare(vb)
}
