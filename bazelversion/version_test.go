package bazelversion

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
)

type corpus struct {
	Valid []struct {
		In         string `json:"in"`
		Normalized string `json:"normalized"`
		Empty      bool   `json:"empty"`
		Prerelease bool   `json:"prerelease"`
	} `json:"valid"`
	Invalid []struct {
		In      string `json:"in"`
		Message string `json:"message"`
	} `json:"invalid"`
	Ascending []struct {
		Versions []string `json:"versions"`
	} `json:"ascending"`
	Equivalent []struct {
		Versions []string `json:"versions"`
	} `json:"equivalent"`
}

func loadCorpus(t *testing.T) corpus {
	t.Helper()
	data, err := os.ReadFile("../testdata/bazelversion/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func mustParse(t *testing.T, s string) Version {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q) = %v", s, err)
	}
	return v
}

func TestParseValid(t *testing.T) {
	for _, tc := range loadCorpus(t).Valid {
		v := mustParse(t, tc.In)
		if v.String() != tc.Normalized || v.IsEmpty() != tc.Empty || v.IsPrerelease() != tc.Prerelease {
			t.Errorf("Parse(%q) = (%q, empty %v, prerelease %v), want (%q, %v, %v)",
				tc.In, v.String(), v.IsEmpty(), v.IsPrerelease(), tc.Normalized, tc.Empty, tc.Prerelease)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	for _, tc := range loadCorpus(t).Invalid {
		_, err := Parse(tc.In)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("Parse(%q) error = %v, want *ParseError", tc.In, err)
			continue
		}
		if pe.Version != tc.In || pe.Message != tc.Message {
			t.Errorf("Parse(%q) = {%q, %q}, want {%q, %q}", tc.In, pe.Version, pe.Message, tc.In, tc.Message)
		}
	}
}

func TestParseErrorText(t *testing.T) {
	_, err := Parse("1..0")
	if got, want := err.Error(), "bad version 1..0: identifier is empty"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

func TestAscendingChainsAreStrictlyOrdered(t *testing.T) {
	for _, chain := range loadCorpus(t).Ascending {
		for i := range chain.Versions {
			for j := i + 1; j < len(chain.Versions); j++ {
				a, b := mustParse(t, chain.Versions[i]), mustParse(t, chain.Versions[j])
				if a.Compare(b) != -1 || b.Compare(a) != 1 {
					t.Errorf("%q vs %q: Compare = %d/%d, want -1/1", chain.Versions[i], chain.Versions[j], a.Compare(b), b.Compare(a))
				}
			}
		}
	}
}

func TestEquivalentVersionsCompareEqual(t *testing.T) {
	for _, group := range loadCorpus(t).Equivalent {
		for _, a := range group.Versions {
			for _, b := range group.Versions {
				if got := mustParse(t, a).Compare(mustParse(t, b)); got != 0 {
					t.Errorf("Compare(%q, %q) = %d, want 0", a, b, got)
				}
			}
		}
	}
}

func TestCompareEqualityMatchesNormalizedString(t *testing.T) {
	c := loadCorpus(t)
	var all []string
	for _, v := range c.Valid {
		all = append(all, v.In)
	}
	for _, chain := range c.Ascending {
		all = append(all, chain.Versions...)
	}
	for _, a := range all {
		for _, b := range all {
			va, vb := mustParse(t, a), mustParse(t, b)
			if (va.Compare(vb) == 0) != (va.String() == vb.String()) {
				t.Errorf("Compare(%q, %q) == 0 is %v but normalized equality is %v", a, b, va.Compare(vb) == 0, va.String() == vb.String())
			}
			if va.Compare(vb) != -vb.Compare(va) {
				t.Errorf("Compare(%q, %q) is not antisymmetric", a, b)
			}
		}
	}
}

func TestZeroValueIsTheEmptyVersion(t *testing.T) {
	var z Version
	if !z.IsEmpty() || z.String() != "" || z.Compare(mustParse(t, "")) != 0 || z.Compare(mustParse(t, "1.0")) != 1 {
		t.Errorf("zero Version is not the empty version: %q", z.String())
	}
}

func TestCompareStringsFallsBackToTextForInvalidInput(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", -1}, // both valid: Bazel order
		{"1.10", "1.9", 1},   // both valid: numeric, not text
		{"1..0", "1.0", -1},  // invalid: text order, "1..0" < "1.0"
		{"abc", "1_2", 1},    // invalid: text order
		{"", "1.0", 1},       // valid: empty is highest
		{"1.0", "1.0", 0},    // equal
		{"1_2", "1_2", 0},    // equal invalid strings
	}
	for _, tt := range tests {
		if got := CompareStrings(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareStrings(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestIdentifierAccessors(t *testing.T) {
	v := mustParse(t, "1.0.patch.007-rc.2+build")
	release, pre := v.Release(), v.Prerelease()
	if len(release) != 4 || len(pre) != 2 {
		t.Fatalf("release %d identifiers, prerelease %d; want 4 and 2", len(release), len(pre))
	}
	want := []struct {
		numeric bool
		number  uint64
		text    string
	}{{true, 1, "1"}, {true, 0, "0"}, {false, 0, "patch"}, {true, 7, "007"}}
	for i, w := range want {
		if release[i].IsNumeric() != w.numeric || release[i].Number() != w.number || release[i].String() != w.text {
			t.Errorf("release[%d] = (%v, %d, %q), want (%v, %d, %q)", i, release[i].IsNumeric(), release[i].Number(), release[i].String(), w.numeric, w.number, w.text)
		}
	}
	if pre[0].String() != "rc" || pre[0].IsNumeric() || pre[1].Number() != 2 {
		t.Errorf("prerelease = %v", pre)
	}
	release[0] = Identifier{}
	if v.Release()[0].String() != "1" {
		t.Error("Release returned the internal slice")
	}
	pre[0] = Identifier{}
	if v.Prerelease()[0].String() != "rc" {
		t.Error("Prerelease returned the internal slice")
	}
	if len(mustParse(t, "1.0").Prerelease()) != 0 || len(mustParse(t, "").Release()) != 0 {
		t.Error("a release has no prerelease and the empty version has no release")
	}
}

func TestParseErrorYieldsTheEmptyVersion(t *testing.T) {
	v, err := Parse("1..0")
	if err == nil || !v.IsEmpty() {
		t.Errorf("Parse(1..0) = (%q, %v), want the zero Version and an error", v.String(), err)
	}
}

// FuzzParse checks properties that must hold for any input: no panic, a
// parsed version round-trips through its normalized form, and comparison is
// antisymmetric and equal exactly when the normalized strings are.
func FuzzParse(f *testing.F) {
	data, err := os.ReadFile("../testdata/bazelversion/corpus.json")
	if err != nil {
		f.Fatal(err)
	}
	var c corpus
	if err := json.Unmarshal(data, &c); err != nil {
		f.Fatal(err)
	}
	var seeds []string
	for _, v := range c.Valid {
		seeds = append(seeds, v.In)
	}
	for _, v := range c.Invalid {
		seeds = append(seeds, v.In)
	}
	for _, chain := range c.Ascending {
		seeds = append(seeds, chain.Versions...)
	}
	for i, a := range seeds {
		f.Add(a, seeds[(i+1)%len(seeds)])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		va, errA := Parse(a)
		vb, errB := Parse(b)
		if errA == nil {
			again, err := Parse(va.String())
			if err != nil || again.String() != va.String() || again.Compare(va) != 0 {
				t.Fatalf("Parse(%q).String() = %q does not round-trip: %v", a, va.String(), err)
			}
		}
		if errA != nil || errB != nil {
			return
		}
		if va.Compare(vb) != -vb.Compare(va) {
			t.Fatalf("Compare(%q, %q) is not antisymmetric", a, b)
		}
		if (va.Compare(vb) == 0) != (va.String() == vb.String()) {
			t.Fatalf("Compare(%q, %q) == 0 is %v but normalized strings %q and %q", a, b, va.Compare(vb) == 0, va.String(), vb.String())
		}
	})
}

func TestVersionIsComparableAndEqualityMatchesCompare(t *testing.T) {
	a, b, c := mustParse(t, "1.0+build1"), mustParse(t, "1.0+build2"), mustParse(t, "1.0.0")
	if a != b {
		t.Error("versions that differ only in build metadata should be ==")
	}
	if a == c {
		t.Error("1.0 and 1.0.0 are different versions")
	}
	seen := map[Version]string{a: "a"}
	seen[b] = "b"
	if len(seen) != 1 || seen[a] != "b" {
		t.Errorf("a Version should work as a map key, got %v", seen)
	}
	var zero Version
	if zero != mustParse(t, "") {
		t.Error("the zero Version is the empty version")
	}
}

// benchmarkVersions returns a few thousand versions shaped like the Bazel
// Central Registry's: dotted releases, patch suffixes, prereleases and dates.
func benchmarkVersions(b *testing.B) []Version {
	b.Helper()
	var out []Version
	add := func(s string) {
		v, err := Parse(s)
		if err != nil {
			b.Fatal(err)
		}
		out = append(out, v)
	}
	for major := range 12 {
		for minor := range 14 {
			for patch := range 4 {
				s := fmt.Sprintf("%d.%d.%d", major, minor, patch)
				add(s)
				add(s + ".bcr.1")
				add(s + "-rc.2")
			}
		}
	}
	for d := range 600 {
		add(fmt.Sprintf("0.0.0-2024%04d-5e258e3", d))
	}
	return out
}

func BenchmarkSortVersions(b *testing.B) {
	versions := benchmarkVersions(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := slices.Clone(versions)
		slices.SortFunc(s, Compare)
	}
}

func BenchmarkCompareStrings(b *testing.B) {
	a, c := "1.2.3.bcr.4-rc.5", "1.2.3.bcr.4-rc.10"
	b.ReportAllocs()
	for range b.N {
		CompareStrings(a, c)
	}
}
