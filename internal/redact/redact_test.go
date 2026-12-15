package redact

import (
	"strings"
	"testing"
)

// Test values below are synthetic and are not real credentials.
func TestStringRedactsKnownSecretShapes(t *testing.T) {
	cases := []string{
		"key sk-proj-" + strings.Repeat("a", 32),
		"key sk-ant-api03-" + strings.Repeat("b", 24),
		"AIza" + strings.Repeat("C", 35),
		"AKIA" + strings.Repeat("D", 16),
		"ghp_" + strings.Repeat("e", 36),
		"xoxb-" + strings.Repeat("1", 20),
		"vck_" + strings.Repeat("f", 24),
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTYifQ.abcdefghijklmnop",
		"Authorization: Bearer " + strings.Repeat("g", 30),
		"https://user:hunter2@example.test/path",
		"card 4111 1111 1111 1111",
	}
	for _, in := range cases {
		out := String(in)
		if !strings.Contains(out, Placeholder) {
			t.Fatalf("expected redaction for %q, got %q", in, out)
		}
		if !Contains(in) {
			t.Fatalf("Contains(%q) = false", in)
		}
	}
}

func TestStringLeavesProseAlone(t *testing.T) {
	in := "Open the calculator and compute 42 * 19, then call 555 0100."
	if got := String(in); got != in {
		t.Fatalf("prose changed: %q", got)
	}
	if Contains(in) {
		t.Fatal("prose flagged as secret")
	}
	// 16 digits that fail the Luhn check stay untouched.
	if Contains("order 1234 5678 9012 3456") {
		t.Fatal("non-Luhn number flagged as card")
	}
}

func TestMapRedactsNested(t *testing.T) {
	m := Map(map[string]any{"a": "sk-" + strings.Repeat("z", 30), "n": 3, "inner": map[string]any{"b": "AKIA" + strings.Repeat("Q", 16)}})
	if m["a"] != Placeholder || m["n"] != 3 {
		t.Fatalf("unexpected map %v", m)
	}
	if m["inner"].(map[string]any)["b"] != Placeholder {
		t.Fatal("nested value not redacted")
	}
}

func TestFindReportsKinds(t *testing.T) {
	f := Find("token ghp_" + strings.Repeat("x", 36))
	if len(f) != 1 || f[0].Kind != "github_token" {
		t.Fatalf("unexpected findings %+v", f)
	}
}
