//go:build windows

package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProgramOf(t *testing.T) {
	for in, want := range map[string]string{
		`"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument %1`: `C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Browser\firefox.exe -osint -url "%1"`:                                      `C:\Browser\firefox.exe`,
		"": "", "rundll32 x": "",
	} {
		if got := programOf(in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestOwnProfile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "chrome")
	args, err := ownProfile("chrome", dir)
	if err != nil || !slices.Contains(args, "--user-data-dir="+dir) || !strings.Contains(strings.Join(args, " "), "CalculateNativeWinOcclusion") {
		t.Fatalf("%v %v", args, err)
	}
	dir = filepath.Join(t.TempDir(), "firefox")
	if _, err := ownProfile("firefox", dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "user.js")); !strings.Contains(string(b), "occlusion_tracking") {
		t.Fatal("Firefox would stop drawing behind another window")
	}
}

func TestExtendedKeys(t *testing.T) {
	for key, want := range map[string]bool{"home": true, "left": true, "delete": true, "pagedown": true, "tab": false, "a": false, "enter": false} {
		vk, _ := lookupVK(key)
		if extendedKey(vk) != want {
			t.Errorf("%s: %v", key, !want)
		}
	}
}
