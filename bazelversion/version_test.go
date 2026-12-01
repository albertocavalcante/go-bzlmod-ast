package bazelversion

import (
	"encoding/json"
	"errors"
	"os"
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
