package modes

import "testing"

func TestParseAliases(t *testing.T) {
	cases := map[string]Mode{
		"act": Drive, "Drive": Drive, " background ": Background, "bg": Background,
		"guide": Guide, "dry-run": DryRun, "dryrun": DryRun, "preview": DryRun,
	}
	for in, want := range cases {
		got, ok := Parse(in)
		if !ok || got != want {
			t.Fatalf("Parse(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
	if _, ok := Parse("rocket"); ok {
		t.Fatal("unknown mode must not parse")
	}
	if MustParse("nope") != Default {
		t.Fatal("MustParse should fall back to Default")
	}
}

func TestCapabilities(t *testing.T) {
	if !Drive.Acts() || !Background.Acts() || Guide.Acts() || DryRun.Acts() {
		t.Fatal("only drive and background act")
	}
	if !DryRun.Simulates() || Drive.Simulates() {
		t.Fatal("only dry-run simulates")
	}
	if !Background.RestoresPointer() || Drive.RestoresPointer() {
		t.Fatal("only background restores the pointer")
	}
	if Drive.PromptHint() != "" || Guide.PromptHint() == "" {
		t.Fatal("unexpected prompt hints")
	}
}
