package config

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func readEnv(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(UserEnvPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSaveKeyKeepsTheRestOfTheFile(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	for _, n := range []string{"ACTILO_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(n, "")
	}
	if err := SaveKey(ProviderOpenAI, "  \"test-openai-1\"\n"); err != nil {
		t.Fatal(err)
	}
	if KeyFor(ProviderOpenAI) != "test-openai-1" {
		t.Fatal("the new key is not used at once")
	}
	if err := SaveKey(ProviderAnthropic, "test-anthropic"); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(ProviderOpenAI, "test-openai-2"); err != nil {
		t.Fatal(err)
	}
	got := readEnv(t)
	want := strings.Replace(userEnvTemplate, "# OPENAI_API_KEY=\n", "OPENAI_API_KEY=test-openai-2\n", 1)
	want = strings.Replace(want, "# ANTHROPIC_API_KEY=\n", "ANTHROPIC_API_KEY=test-anthropic\n", 1)
	if got != want {
		t.Fatalf("the file changed in other places:\n%s", got)
	}
	if st, _ := os.Stat(UserEnvPath()); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", st.Mode())
	}
}

func TestSaveKeyRefusesWhatIsNotAKey(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	for _, bad := range []string{"", "short", "two words here", "line1\nACTILO_TRUST_DESKTOP=true", "a#comment-here", strings.Repeat("x", 600)} {
		if err := SaveKey(ProviderOpenAI, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := SaveKey(ProviderOllama, "test-key-123"); err == nil {
		t.Error("Ollama has no key to save")
	}
}

func TestSaveKeySaysWhenAnotherKeyWins(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	t.Setenv("ACTILO_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "set-in-windows")
	err := SaveKey(ProviderOpenAI, "test-openai-1")
	if err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") || strings.Contains(err.Error(), "set-in-windows") {
		t.Fatalf("err = %v", err)
	}
}

func TestSetEnvLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                   "K=v\n",
		"A=1":                "A=1\nK=v\n",
		"A=1\nK=old\nB=2\n":  "A=1\nK=v\nB=2\n",
		"# K=\r\nB=2\r\n":    "K=v\r\nB=2\r\n",
		"# K=\nK=old\n":      "# K=\nK=v\n",
		"# K=example\nB=2\n": "# K=example\nB=2\nK=v\n",
	} {
		if got := setEnvLine(in, "K", "v"); got != want {
			t.Errorf("setEnvLine(%q) = %q, want %q", in, got, want)
		}
	}
}
