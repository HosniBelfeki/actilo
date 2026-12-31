//go:build windows

package driver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

// newWindowFlag opens an address in a window of its own, for the browsers that
// know one. A tab in the person's window would be hidden as soon as they
// change tabs.
var newWindowFlag = map[string]string{
	"chrome": "--new-window", "msedge": "--new-window", "brave": "--new-window", "vivaldi": "--new-window",
	"opera": "--new-window", "chromium": "--new-window", "firefox": "-new-window", "zen": "-new-window", "librewolf": "-new-window",
}

// openURLShared opens an address in the agent's own browser window: in the one
// it has, or in a new one.
func (w *WindowsDriver) openURLShared(ctx context.Context, address string) error {
	if own, _ := w.ownWindow(); own != 0 && newWindowFlag[windowApp(own)] != "" && lastPopup(own) == own {
		return w.withFocus(ctx, func() error {
			if err := w.pressHere(ctx, []uint16{0x11, 'L'}, 1); err != nil {
				return err
			}
			time.Sleep(80 * time.Millisecond)
			sendUnicodeKeys(utf16Of(address))
			time.Sleep(60 * time.Millisecond)
			// Delete drops the ending that the browser adds by itself.
			for _, vk := range []uint16{0x2E, 0x0D} {
				if err := w.pressHere(ctx, []uint16{vk}, 1); err != nil {
					return err
				}
			}
			return nil
		})
	}
	w.share.mu.Lock()
	dir := w.share.browserDir
	w.share.mu.Unlock()
	pid := uint32(0)
	err := w.adoptNewWindow(ctx, func() error {
		exe := defaultBrowser()
		if dir != "" {
			exe = agentBrowser(exe)
		}
		name := browserName(exe)
		args := []string{newWindowFlag[name], address}
		if args[0] == "" {
			return shellExecute("open", address)
		}
		if dir != "" {
			own, err := ownProfile(name, filepath.Join(dir, name))
			if err != nil {
				return err
			}
			args = append(own, args...)
		}
		cmd := exec.Command(exe, args...)
		if err := cmd.Start(); err != nil {
			return shellExecute("open", address)
		}
		if dir != "" {
			pid = uint32(cmd.Process.Pid)
		}
		go func() { _ = cmd.Wait() }()
		return nil
	})
	if own, _ := w.ownWindow(); pid != 0 && own != 0 {
		w.share.mu.Lock()
		w.share.browserPID = windowPID(own)
		w.share.mu.Unlock()
	}
	return err
}

func browserName(exe string) string {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
}

// agentBrowser picks the program for the agent's own browser. That is the
// person's usual one, but not Edge when Chrome is there: Edge signs a new
// profile in to the Windows account by itself.
func agentBrowser(usual string) string {
	if n := browserName(usual); newWindowFlag[n] != "" && n != "msedge" {
		return usual
	}
	for _, p := range []string{
		os.Getenv("ProgramFiles") + `\Google\Chrome\Application\chrome.exe`,
		os.Getenv("LocalAppData") + `\Google\Chrome\Application\chrome.exe`,
		usual,
		os.Getenv("ProgramFiles(x86)") + `\Microsoft\Edge\Application\msedge.exe`,
	} {
		if _, err := os.Stat(p); err == nil && newWindowFlag[browserName(p)] != "" {
			return p
		}
	}
	return usual
}

// ownProfile returns the options for a browser with a profile in dir. It keeps
// drawing while another window covers it, shows its controls from the start,
// and loads nothing in the background.
func ownProfile(name, dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("could not make the browser profile: %w", err)
	}
	if newWindowFlag[name] == "-new-window" { // Firefox and its relatives
		const prefs = `user_pref("widget.windows.window_occlusion_tracking.enabled", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("datareporting.policy.dataSubmissionEnabled", false);
`
		if err := os.WriteFile(filepath.Join(dir, "user.js"), []byte(prefs), 0o600); err != nil {
			return nil, fmt.Errorf("could not make the browser profile: %w", err)
		}
		return []string{"-profile", dir, "-no-remote"}, nil
	}
	args := []string{
		"--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-sync",
		"--disable-component-update", "--disable-background-networking", "--disable-default-apps",
		"--disable-features=CalculateNativeWinOcclusion",
		"--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding",
		"--force-renderer-accessibility",
	}
	if name == "msedge" {
		args = append(args, "--inprivate")
	}
	return args, nil
}

// defaultBrowser returns the program that opens web addresses, "" when unknown.
func defaultBrowser() string {
	read := func(root registry.Key, path, name string) string {
		k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
		if err != nil {
			return ""
		}
		defer k.Close()
		v, _, _ := k.GetStringValue(name)
		return v
	}
	id := read(registry.CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`, "ProgId")
	if id == "" {
		return ""
	}
	return programOf(read(registry.CLASSES_ROOT, id+`\shell\open\command`, ""))
}

// programOf takes the program out of a command such as "C:\a b\x.exe" -- "%1".
func programOf(command string) string {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		program, _, _ := strings.Cut(command[1:], `"`)
		return program
	}
	if i := strings.Index(strings.ToLower(command), ".exe"); i > 0 {
		return command[:i+4]
	}
	return ""
}
