package connect

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fileAgent(path string) Agent {
	return Agent{ID: "x", Name: "X", file: func(string) string { return path }}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddAndRemoveKeepOtherSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	const before = `{
  "zoom": 1.50,
  "mcpServers": {
    "zulu": {
      "command": "z",
      "env": {
        "TOKEN": "a<b"
      }
    },
    "alpha": {
      "url": "https://example.com"
    }
  },
  "big": 12345678901234567890
}
`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	a := fileAgent(path)
	for range 2 { // connecting twice gives one entry
		if _, err := a.Add(`C:\Program Files\Actilo\actilo.exe`, []string{"mcp"}); err != nil {
			t.Fatal(err)
		}
	}
	got := read(t, path)
	if strings.Count(got, `"actilo"`) != 1 || strings.Index(got, "zoom") > strings.Index(got, "mcpServers") || strings.Index(got, "zulu") > strings.Index(got, "alpha") {
		t.Fatalf("got %s", got)
	}
	var parsed struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatal(err)
	}
	if e := parsed.MCPServers["actilo"]; e.Command != `C:\Program Files\Actilo\actilo.exe` || len(e.Args) != 1 {
		t.Fatalf("entry = %+v", e)
	}
	if read(t, path+".before-actilo") != before {
		t.Fatal("the copy is not the user's own file")
	}
	if _, err := a.Remove(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != before {
		t.Fatalf("after remove:\n%s", got)
	}
}

func TestFileWithCommentsIsNotTouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	const text = "{\n  // my servers\n  \"mcpServers\": {}\n}"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fileAgent(path).Add("actilo", nil); err == nil {
		t.Fatal("expected an error")
	}
	if read(t, path) != text {
		t.Fatal("the file changed")
	}
}

func TestNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "mcp.json")
	if _, err := fileAgent(path).Add("actilo", []string{"mcp", "--mode", "dry-run"}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); !strings.Contains(got, `"--mode"`) {
		t.Fatal(got)
	}
	if _, err := os.Stat(path + ".before-actilo"); err == nil {
		t.Fatal("a copy of nothing")
	}
}

func TestCommandsOfTheTools(t *testing.T) {
	for id, want := range map[string]string{
		"claude": "mcp add --scope user actilo -- /bin/actilo mcp",
		"Codex":  "mcp add actilo -- /bin/actilo mcp",
	} {
		a, ok := Find(id)
		if !ok {
			t.Fatalf("%s not found", id)
		}
		if got := strings.Join(a.add("/bin/actilo", []string{"mcp"}), " "); got != want {
			t.Errorf("%s: %s", id, got)
		}
	}
}
