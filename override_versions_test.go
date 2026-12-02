package ast

import "testing"

// Overrides take the same versions Bazel's Version.parse accepts as bazel_dep
// (Bazel 9.3.3).
func TestOverrideVersionsUseBazelsGrammar(t *testing.T) {
	const src = "single_version_override(module_name = \"a\", version = \"snapshot\")\n" +
		"multiple_version_override(module_name = \"b\", versions = [\"1.0\", \"snapshot\", \"2.0.0-rc1\"])\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors = %v", res.Errors)
	}
	svo := res.File.Statements[0].(*SingleVersionOverride)
	if svo.BazelVersion.String() != "snapshot" || svo.Version.String() != "" {
		t.Errorf("SVO: BazelVersion %q, Version %q; want snapshot and zero", svo.BazelVersion, svo.Version)
	}
	mvo := res.File.Statements[1].(*MultipleVersionOverride)
	var got []string
	for _, v := range mvo.BazelVersions {
		got = append(got, v.String())
	}
	if len(got) != 3 || got[0] != "1.0" || got[1] != "snapshot" || got[2] != "2.0.0-rc1" {
		t.Errorf("MVO BazelVersions = %v", got)
	}
	if len(mvo.Versions) != 2 {
		t.Errorf("MVO Versions = %d entries, want the 2 label.Version can hold", len(mvo.Versions))
	}
}

func TestOverrideVersionsRejectWhatBazelRejects(t *testing.T) {
	const src = "single_version_override(module_name = \"a\", version = \"1_2\")\n" +
		"multiple_version_override(module_name = \"b\", versions = [\"1.0\", \"1..0\"])\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"single_version_override: invalid version: bad version 1_2: does not match version pattern",
		"multiple_version_override: invalid version \"1..0\": bad version 1..0: identifier is empty",
	}
	if len(res.Errors) != len(want) {
		t.Fatalf("errors = %v, want %d", res.Errors, len(want))
	}
	for i, w := range want {
		if res.Errors[i].Message != w {
			t.Errorf("error %d = %q, want %q", i, res.Errors[i].Message, w)
		}
	}
}

func TestMultipleVersionOverrideKeepsTheValidVersionsAroundAnInvalidOne(t *testing.T) {
	const src = "multiple_version_override(module_name = \"b\", versions = [\"1.0\", \"1..0\", \"2.0\"])\n"
	res, err := ParseContent("MODULE.bazel", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 {
		t.Fatalf("errors = %v, want exactly one", res.Errors)
	}
	mvo := res.File.Statements[0].(*MultipleVersionOverride)
	var got []string
	for _, v := range mvo.BazelVersions {
		got = append(got, v.String())
	}
	if len(got) != 2 || got[0] != "1.0" || got[1] != "2.0" {
		t.Errorf("BazelVersions = %v, want [1.0 2.0]: the valid versions are kept and the error is reported", got)
	}
}
