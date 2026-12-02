package ast

import (
	"testing"

	"github.com/albertocavalcante/go-bzlmod-ast/label"
)

// The versions accepted and rejected here follow Bazel 9.3.3's Version.parse
// (src/main/java/com/google/devtools/build/lib/bazel/bzlmod/Version.java).
func TestVersionsAreValidatedWithBazelsGrammar(t *testing.T) {
	accepted := []struct {
		in         string
		labelValid bool // label.Version can represent it
	}{
		{"1.2.3", true},
		{"1.0-rc1+build", true},
		{"snapshot", false},
		{"A", false},
		{"1.0.patch.3", true},
		{"0.0.0-20241220-5e258e3", true},
		{"18446744073709551615", true},
	}
	for _, tt := range accepted {
		res, err := ParseContent("MODULE.bazel", []byte("module(name = \"m\", version = \""+tt.in+"\")\nbazel_dep(name = \"a\", version = \""+tt.in+"\")\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) != 0 {
			t.Errorf("%q: errors = %v", tt.in, res.Errors)
			continue
		}
		var mod *ModuleDecl
		var dep *BazelDep
		for _, s := range res.File.Statements {
			switch v := s.(type) {
			case *ModuleDecl:
				mod = v
			case *BazelDep:
				dep = v
			}
		}
		if mod == nil || dep == nil {
			t.Errorf("%q: module %v, bazel_dep %v", tt.in, mod, dep)
			continue
		}
		want := mustBazelVersion(t, tt.in)
		if mod.BazelVersion.String() != want || dep.BazelVersion.String() != want {
			t.Errorf("%q: BazelVersion = %q / %q, want %q", tt.in, mod.BazelVersion, dep.BazelVersion, want)
		}
		if tt.labelValid != (dep.Version.String() != "") || tt.labelValid != (mod.Version.String() != "") {
			t.Errorf("%q: label.Version = %q / %q, want representable = %v", tt.in, mod.Version, dep.Version, tt.labelValid)
		}
		if tt.labelValid {
			if lv, err := label.NewVersion(tt.in); err != nil || dep.Version != lv {
				t.Errorf("%q: Version = %v, want %v", tt.in, dep.Version, lv)
			}
		}
	}
}

func mustBazelVersion(t *testing.T, s string) string {
	t.Helper()
	res, err := ParseContent("MODULE.bazel", []byte("bazel_dep(name = \"x\", version = \""+s+"\")\n"))
	if err != nil || len(res.Errors) != 0 {
		t.Fatalf("%q does not parse: %v %v", s, err, res.Errors)
	}
	return res.File.Statements[0].(*BazelDep).BazelVersion.String()
}

func TestInvalidVersionsAreErrors(t *testing.T) {
	tests := []struct {
		in, depErr, modErr string
	}{
		{"1..0", "bazel_dep: invalid version for a: bad version 1..0: identifier is empty", "invalid module version: bad version 1..0: identifier is empty"},
		{"1_2", "bazel_dep: invalid version for a: bad version 1_2: does not match version pattern", "invalid module version: bad version 1_2: does not match version pattern"},
		{"1.0-a_b", "bazel_dep: invalid version for a: bad version 1.0-a_b: does not match version pattern", "invalid module version: bad version 1.0-a_b: does not match version pattern"},
		{"18446744073709551616", "bazel_dep: invalid version for a: bad version 18446744073709551616: numeric version segment is too large: 18446744073709551616", "invalid module version: bad version 18446744073709551616: numeric version segment is too large: 18446744073709551616"},
	}
	for _, tt := range tests {
		res, err := ParseContent("MODULE.bazel", []byte("bazel_dep(name = \"a\", version = \""+tt.in+"\")\nmodule(name = \"m\", version = \""+tt.in+"\")\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) != 2 || res.Errors[0].Message != tt.depErr || res.Errors[1].Message != tt.modErr {
			t.Errorf("%q: errors = %v, want %q and %q", tt.in, res.Errors, tt.depErr, tt.modErr)
		}
		for _, s := range res.File.Statements {
			if _, ok := s.(*BazelDep); ok {
				t.Errorf("%q: the bazel_dep with an invalid version was kept", tt.in)
			}
		}
	}
}

func TestMissingVersionIsEmpty(t *testing.T) {
	res, err := ParseContent("MODULE.bazel", []byte("bazel_dep(name = \"a\")\n"))
	if err != nil {
		t.Fatal(err)
	}
	dep := res.File.Statements[0].(*BazelDep)
	if !dep.BazelVersion.IsEmpty() || dep.Version.String() != "" {
		t.Errorf("version-less dep: BazelVersion %q, Version %q", dep.BazelVersion, dep.Version)
	}
}
