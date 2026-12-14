//go:build windows

package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

var startAppsCache struct {
	sync.Mutex
	apps    []startApp
	fetched time.Time
}

// listStartApps returns the Start menu apps (name and AppUserModelID),
// cached for ten minutes. No user or model text is passed to PowerShell.
func listStartApps(ctx context.Context) ([]startApp, error) {
	startAppsCache.Lock()
	defer startAppsCache.Unlock()
	if startAppsCache.apps != nil && time.Since(startAppsCache.fetched) < 10*time.Minute {
		return startAppsCache.apps, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"[Console]::OutputEncoding=[Text.Encoding]::UTF8; Get-StartApps | Select-Object Name,AppID | ConvertTo-Json -Compress")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list Start menu apps: %w", err)
	}
	var apps []startApp
	if err := json.Unmarshal(out, &apps); err != nil {
		var one startApp // a single app is returned as an object
		if json.Unmarshal(out, &one) != nil {
			return nil, fmt.Errorf("read Start menu apps: %w", err)
		}
		apps = []startApp{one}
	}
	startAppsCache.apps, startAppsCache.fetched = apps, time.Now()
	return apps, nil
}

// openWindowsApp opens an app by the name a person would say: built-in apps
// through their protocol, programs on PATH or in App Paths, then any app in
// the Start menu. Link schemes in the name are refused; links go through the
// url command and its scheme allowlist.
func openWindowsApp(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("no app name")
	}
	if t, ok := aliasFor(name); ok {
		return shellExecute("open", t)
	}
	if looksLikeURIScheme(name) {
		return fmt.Errorf("blocked: %q is a link, not an app name", name)
	}
	lower := strings.ToLower(name)
	// An explicit path or program file: let Windows open it.
	if strings.ContainsAny(name, `\/`) || strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".lnk") {
		return shellExecute("open", name)
	}
	// Any app in the Start menu (Store and desktop apps).
	if apps, err := listStartApps(ctx); err == nil {
		if app, ok := matchStartApp(apps, name); ok {
			return launchAppID(app)
		}
	}
	// Programs on PATH or registered under App Paths (chrome, excel, winword...).
	exe := name
	if !strings.HasSuffix(lower, ".exe") {
		exe += ".exe"
	}
	if path, err := exec.LookPath(exe); err == nil {
		return shellExecute("open", path)
	}
	if appPathRegistered(exe) {
		return shellExecute("open", exe)
	}
	return fmt.Errorf("couldn't find an app named %q", name)
}

func launchAppID(app startApp) error {
	cmd := exec.Command("explorer.exe", `shell:AppsFolder\`+app.AppID)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", app.Name, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// appPathRegistered reports whether Windows knows exe under App Paths.
func appPathRegistered(exe string) bool {
	const base = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if k, err := registry.OpenKey(root, base+exe, registry.QUERY_VALUE); err == nil {
			k.Close()
			return true
		}
	}
	return false
}
