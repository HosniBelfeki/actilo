package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func pick(windows, unix string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

func TestRunShowsOutputAndFailure(t *testing.T) {
	t.Parallel()
	out, err := Run(context.Background(), pick(`Write-Output "é one"; Write-Error "two"; exit 3`, `echo "é one"; echo two >&2; exit 3`))
	if err != nil || !strings.Contains(out, "é one") || !strings.Contains(out, "two") || !strings.Contains(out, "(exit code 3)") {
		t.Fatalf("out %q, err %v", out, err)
	}
	if out, err := Run(context.Background(), pick(`$null`, `true`)); err != nil || out != "(finished, no output)" {
		t.Fatalf("out %q, err %v", out, err)
	}
}

func TestCommandsDoNotSeeKeys(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "key-for-the-test")
	t.Setenv("ACTILO_MODE", "drive")
	t.Setenv("PLAIN_SETTING", "visible")
	out, err := Run(context.Background(), pick(`Get-ChildItem env: | ForEach-Object { $_.Name + "=" + $_.Value }`, `env`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "key-for-the-test") || strings.Contains(out, "ACTILO_MODE") {
		t.Fatal("a command can read the keys")
	}
	if len(out) < maxOutput && !strings.Contains(out, "PLAIN_SETTING=visible") {
		t.Fatal("ordinary settings are gone too")
	}
}

func TestStoppingEndsTheCommand(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	start := time.Now()
	if _, err := Run(ctx, pick(`Start-Sleep 30`, `sleep 30 & wait`)); err == nil {
		t.Fatal("no error after a stop")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("stopping took %s", d)
	}
}

func TestCommandsNobodyCanReadAreRefused(t *testing.T) {
	for name, line := range map[string]string{
		"too long":       "echo " + strings.Repeat("x", MaxCommand),
		"line break":     "echo hi\nrm file",
		"escape code":    "echo \x1b[2K",
		"reversed text":  "echo \u202egnp.exe",
		"zero width":     "echo a\u200bb",
		"odd whitespace": "echo\u00a0hi",
	} {
		if CheckCommand(line) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := CheckCommand("echo 'مرحبا' | sort"); err != nil {
		t.Error(err)
	}
}

func TestReadAndWrite(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "note.txt")
	if _, err := Read(path); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("err = %v", err)
	}
	if note, err := Write(path, "one\ntwo"); err != nil || !strings.HasSuffix(note, " saved") {
		t.Fatalf("%q %v", note, err)
	}
	if text, err := Read(path); err != nil || text != "one\ntwo" {
		t.Fatalf("%q %v", text, err)
	}
	for i, before := range []string{"one\ntwo", "three 0"} {
		note, err := Write(path, fmt.Sprintf("three %d", i))
		if err != nil {
			t.Fatal(err)
		}
		_, kept, _ := strings.Cut(note, "The old one is ")
		if old, _ := os.ReadFile(kept); string(old) != before {
			t.Fatalf("the old text is gone: %q (%s)", old, note)
		}
	}
	if err := os.WriteFile(path, []byte{0x50, 0x4b, 0, 1}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil || !strings.Contains(err.Error(), "not a text file") {
		t.Fatalf("err = %v", err)
	}
	if err := os.WriteFile(path, []byte("start"+strings.Repeat("é", maxOutput)+"end"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := Read(path)
	if err != nil || len(text) > maxOutput+100 || !strings.HasPrefix(text, "start") || !strings.HasSuffix(text, "end") || !strings.Contains(text, "left out") {
		t.Fatalf("%d characters, %v", len(text), err)
	}
	if _, err := Write(filepath.Join(filepath.Dir(path), "no", "a.txt"), "x"); err == nil {
		t.Fatal("wrote into a folder that does not exist")
	}
}

func TestFilesWithKeysAreNeverTouched(t *testing.T) {
	data := filepath.Join(t.TempDir(), "mydata")
	t.Setenv("ACTILO_HOME", data)
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		"~/.ssh/config", "~/.ssh/id_rsa", ".aws/credentials", "project/.env", "project/.env.local", "server.PEM",
		filepath.Join(data, "logs", "pilot.log"), filepath.Join(home, ".actilo", ".env"), "x/../.ssh/known_hosts",
	} {
		full, err := Path(p)
		if err != nil {
			t.Fatal(err)
		}
		if !Private(full) {
			t.Errorf("%s is not protected", p)
		}
		if _, err := Read(p); err == nil || !strings.Contains(err.Error(), "passwords or keys") {
			t.Errorf("read %s: %v", p, err)
		}
		if _, err := Write(p, "x"); err == nil {
			t.Errorf("wrote %s", p)
		}
	}
	for _, p := range []string{"notes.txt", "keys/readme.md", "environment.md", "Documents/monkey.txt"} {
		if full, _ := Path(p); Private(full) {
			t.Errorf("%s is refused for no reason", p)
		}
	}
	// A link does not hide what it points at.
	dir := t.TempDir()
	secret := filepath.Join(dir, "a.pem")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "notes.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Skip("links need more rights here")
	}
	if !Private(link) {
		t.Error("a link opens a protected file")
	}
}
