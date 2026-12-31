// Package safety implements defense-in-depth runtime policy checks for
// computer-use actions before they touch the real desktop.
package safety

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/internal/workspace"
)

// Decision is the outcome of evaluating a command against the safety policy.
type Decision struct {
	Allowed      bool   `json:"allowed"`
	NeedsConfirm bool   `json:"needs_confirm"`
	Blocked      bool   `json:"blocked"`
	Reason       string `json:"reason,omitempty"`
	RuleID       string `json:"rule_id,omitempty"`
}

// ElementLookup resolves an accessibility element's human-readable label by ID.
type ElementLookup func(id int) (label string, role string, ok bool)

var (
	// destructiveShellRe is a tripwire for typed shell text, not the real guard:
	// opening a shell already needs approval (see shellApps), so this only has
	// to catch the common destructive forms typed into a shell that is open.
	destructiveShellRe = regexp.MustCompile(`(?i)\b(rm\s+-(rf|fr|r)\b|mkfs|dd\s+if=|format\s+[a-z]:|format-volume|clear-disk|diskpart|del\s+/[sqf]|rmdir\s+/s|rd\s+/s|remove-item\b[^\n]*-recurse|reg\s+delete|vssadmin|bcdedit|cipher\s+/w|shutdown|reboot|poweroff|stop-computer|restart-computer|chmod\s+(-r\s+)?777|curl\s+[^|]+\|\s*(ba)?sh|wget\s+[^|]+\|\s*(ba)?sh|irm\s+[^|]+\|\s*iex|iwr\s+[^|]+\|\s*iex|powershell(\.exe)?\s+[^\n]*-e(nc|ncodedcommand)?\s|invoke-expression|iex\s*\(|set-executionpolicy|diskutil\s+(erase\w*|zerodisk|secureerase|partitiondisk|apfs\s+delete\w*)|csrutil\s+disable|spctl\s+--master-disable|tmutil\s+delete|nvram\s|osascript\s+-e\s[^\n]*do\s+shell\s+script)`)
	// secretFileRe finds places in a command line where keys are kept.
	secretFileRe      = regexp.MustCompile(`(?i)(\.actilo|\.ssh|\.aws|\.gnupg|\.kube|\.netrc|\.npmrc|\.git-credentials|id_(rsa|ed25519)|\.env\b|\.(pem|pfx|p12|kdbx|ppk)\b|login data|cmdkey|find-(generic|internet)-password|secret-tool)`)
	dangerousComboMap = map[string]string{
		"shift+delete":    "Permanent file deletion shortcut",
		"alt+f4":          "Force-close active window",
		"ctrl+alt+delete": "System security interrupt",
		"cmd+q":           "Quit active macOS application",
		"super+q":         "Quit active application",
		// macOS: Empty Trash, with and without the warning, and Force Quit.
		"shift+cmd+delete":        "Empty the macOS Trash",
		"shift+cmd+backspace":     "Empty the macOS Trash",
		"alt+shift+cmd+delete":    "Empty the macOS Trash without asking",
		"alt+shift+cmd+backspace": "Empty the macOS Trash without asking",
		"alt+cmd+escape":          "Open macOS Force Quit",
	}
	riskyControlKeywords = []string{
		"send", "submit", "pay", "purchase", "buy", "checkout", "order",
		"delete", "remove", "erase", "destroy", "transfer", "wire", "confirm payment",
		"publish", "post", "deploy", "authorize", "grant",
	}
	// schemeRe matches a URI scheme of two or more characters ("ms-msdt:"),
	// not a drive letter ("C:").
	schemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.\-]+:`)

	executableSuffixes = []string{
		".exe", ".com", ".scr", ".msi", ".msix", ".appx", ".bat", ".cmd", ".ps1", ".psm1",
		".vbs", ".vbe", ".js", ".jse", ".wsf", ".wsh", ".hta", ".lnk", ".url", ".msc", ".cpl",
		".reg", ".jar", ".appref-ms", ".sh", ".command", ".appimage", ".dmg", ".pkg", ".deb", ".rpm",
		".scpt", ".scptd", ".applescript", ".workflow", ".mpkg", ".terminal", ".tool",
	}

	// typedShellRe finds a command line started by typing it, as in the Run box
	// ("powershell -c ..."), which never goes through the open command.
	typedShellRe = regexp.MustCompile(`(?i)^\s*((start|conhost|env|sudo|runas(\s+/\S+)*)\s+)*["']?([^\s"']*[\\/]|[a-z]:\\[^"']*\\)?(%comspec%|cmd|powershell|pwsh|wt|bash|sh|zsh|wsl|mshta|wscript|cscript|rundll32|regsvr32|msiexec|certutil|bitsadmin|schtasks|osascript)(\.exe)?["']?(\s|$)`)

	// shellApps are programs that can run arbitrary commands or change the
	// system. Opening one by name ("open powershell") needs approval, because
	// the driver resolves a bare name to its .exe and the suffix check above
	// would never see it.
	shellApps = map[string]bool{
		"cmd": true, "command prompt": true, "powershell": true, "windows powershell": true,
		"powershell ise": true, "pwsh": true, "wt": true, "terminal": true, "windows terminal": true,
		"bash": true, "sh": true, "zsh": true, "wsl": true, "xterm": true, "konsole": true,
		"gnome-terminal": true, "regedit": true, "registry editor": true, "mshta": true,
		"wscript": true, "cscript": true, "rundll32": true, "regsvr32": true, "msiexec": true,
		"certutil": true, "bitsadmin": true, "schtasks": true, "task scheduler": true,
		"shutdown": true, "reboot": true, "poweroff": true, "halt": true,
		"invite de commandes": true, "éditeur du registre": true, "planificateur de tâches": true,
		"gpedit": true, "group policy": true, "mmc": true, "diskpart": true,
		// macOS
		"iterm": true, "iterm2": true, "warp": true, "ghostty": true, "alacritty": true, "kitty": true,
		"script editor": true, "osascript": true, "automator": true, "disk utility": true,
		"keychain access": true, "directory utility": true,
	}
)

// Policy evaluates commands and enforces confirmation gates and hard blocks.
type Policy struct {
	ConfirmAllActions bool
	AllowedURLSchemes map[string]bool
	NoCommands        bool // refuse command lines and file access
}

// DefaultPolicy returns the standard Actilo security policy.
func DefaultPolicy(confirmAll bool) Policy {
	return Policy{
		ConfirmAllActions: confirmAll,
		AllowedURLSchemes: map[string]bool{
			"http":   true,
			"https":  true,
			"mailto": true,
		},
	}
}

// Evaluate checks a single Command (and optional accessibility lookup) and
// returns whether it can run immediately, requires user confirmation, or is blocked.
func (p Policy) Evaluate(cmd dsl.Command, lookup ElementLookup) Decision {
	// Read-only annotations & speech never mutate system state.
	switch cmd.Kind {
	case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel, dsl.CmdClear, dsl.CmdSay, dsl.CmdDone, dsl.CmdWait, dsl.CmdMove, dsl.CmdQuit:
		return Decision{Allowed: true}
	case dsl.CmdConfirm:
		return Decision{
			NeedsConfirm: true,
			RuleID:       "explicit_confirm",
			Reason:       defaultString(cmd.Text, "Model requested user confirmation"),
		}
	case dsl.CmdZoom, dsl.CmdAsk:
		return Decision{Allowed: true}
	case dsl.CmdRun, dsl.CmdRead, dsl.CmdWrite:
		return p.evaluateWorkspace(cmd)
	}

	if cmd.Sensitive {
		return Decision{
			NeedsConfirm: true,
			RuleID:       "model_sensitive_flag",
			Reason:       "Action flagged as sensitive",
		}
	}

	// Hard-block non-allowlisted URL schemes to prevent local protocol handler exploits.
	if cmd.Kind == dsl.CmdURL {
		u, err := url.Parse(strings.TrimSpace(cmd.Text))
		if err != nil || u.Scheme == "" {
			return Decision{
				Blocked: true,
				RuleID:  "invalid_url",
				Reason:  fmt.Sprintf("Invalid URL %q", cmd.Text),
			}
		}
		scheme := strings.ToLower(u.Scheme)
		if !p.AllowedURLSchemes[scheme] {
			return Decision{
				Blocked: true,
				RuleID:  "disallowed_url_scheme",
				Reason:  fmt.Sprintf("URL scheme %q is blocked by safety policy", scheme),
			}
		}
	}

	// "open" is for apps, files and folders. A link scheme there would skip
	// the url allowlist above (ms-msdt:, search-ms:, file: ...), so it is blocked.
	if cmd.Kind == dsl.CmdOpen && schemeRe.MatchString(strings.TrimSpace(cmd.Text)) {
		target := strings.ToLower(strings.TrimSpace(cmd.Text))
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			return Decision{
				Blocked: true,
				RuleID:  "open_link_scheme",
				Reason:  fmt.Sprintf("%q is a link, not an app; links must use the url command", cmd.Text),
			}
		}
	}

	// Check opening executables or scripts.
	if cmd.Kind == dsl.CmdOpen {
		lower := strings.ToLower(strings.TrimSpace(cmd.Text))
		if opensShell(lower) {
			return Decision{
				NeedsConfirm: true,
				RuleID:       "shell_open",
				Reason:       fmt.Sprintf("Opening %q gives Actilo a command line or system tool", cmd.Text),
			}
		}
		if opensExecutable(lower) {
			return Decision{
				NeedsConfirm: true,
				RuleID:       "executable_open",
				Reason:       fmt.Sprintf("Opening executable/installer %q requires confirmation", cmd.Text),
			}
		}
		for i, f := range strings.Fields(lower) {
			if i > 0 && len(f) > 1 && f[0] == '-' {
				return Decision{
					NeedsConfirm: true,
					RuleID:       "open_with_options",
					Reason:       fmt.Sprintf("%q passes options to a program", cmd.Text),
				}
			}
		}
	}

	// Check dangerous keyboard chords.
	if cmd.Kind == dsl.CmdPress || cmd.Kind == dsl.CmdHold {
		norm := normalizeChord(cmd.Keys)
		if desc, ok := dangerousComboMap[norm]; ok {
			return Decision{
				NeedsConfirm: true,
				RuleID:       "dangerous_shortcut",
				Reason:       fmt.Sprintf("%s (%s)", desc, cmd.Keys),
			}
		}
	}

	// Typing a secret (API key, token, card number) is how screen-borne
	// prompt injection would exfiltrate it: always ask first.
	if cmd.Kind == dsl.CmdType && redact.Contains(cmd.Text) {
		return Decision{
			NeedsConfirm: true,
			RuleID:       "secret_in_typed_text",
			Reason:       "The text to type looks like a password, key, token or card number",
		}
	}

	// Check shell commands in typed text.
	if cmd.Kind == dsl.CmdType {
		if typesShell(cmd.Text) {
			return Decision{
				NeedsConfirm: true,
				RuleID:       "shell_typed",
				Reason:       "The text to type starts a command line or system tool",
			}
		}
		if match := destructiveShellRe.FindString(cmd.Text); match != "" {
			return Decision{
				NeedsConfirm: true,
				RuleID:       "destructive_shell_text",
				Reason:       fmt.Sprintf("Typed text contains potentially destructive command %q", match),
			}
		}
	}

	// Check accessibility control labels (Send, Delete, Pay, Submit...).
	if cmd.Kind == dsl.CmdClickElement && lookup != nil {
		if label, role, ok := lookup(cmd.ElementID); ok {
			lower := strings.ToLower(label)
			for _, kw := range riskyControlKeywords {
				if containsWord(lower, kw) {
					return Decision{
						NeedsConfirm: true,
						RuleID:       "risky_ui_control",
						Reason:       fmt.Sprintf("Clicking %s %q requires your approval", defaultString(role, "control"), label),
					}
				}
			}
		}
	}

	if p.ConfirmAllActions {
		return Decision{
			NeedsConfirm: true,
			RuleID:       "confirm_all_actions",
			Reason:       fmt.Sprintf("Confirm-all mode enabled for %s", cmd.Raw),
		}
	}

	return Decision{Allowed: true}
}

// evaluateWorkspace decides about command lines and files. They always need
// the user's approval: no setting, mode or model can skip it.
func (p Policy) evaluateWorkspace(cmd dsl.Command) Decision {
	blocked := func(rule, reason string) Decision { return Decision{Blocked: true, RuleID: rule, Reason: reason} }
	if p.NoCommands {
		return blocked("commands_off", "Commands and files are turned off (ACTILO_COMMANDS=off)")
	}
	if cmd.Kind == dsl.CmdRun {
		if err := workspace.CheckCommand(cmd.Text); err != nil {
			return blocked("unreadable_command", "This command cannot be shown to you as it is: "+err.Error())
		}
		reason := "Run this command on your computer"
		if match := destructiveShellRe.FindString(cmd.Text); match != "" {
			reason = fmt.Sprintf("Careful: %q can delete data or change the system", match)
		} else if match := secretFileRe.FindString(cmd.Text); match != "" {
			reason = fmt.Sprintf("Careful: files such as %q can hold passwords or keys", match)
		}
		return Decision{NeedsConfirm: true, RuleID: "run_command", Reason: reason}
	}
	path, err := workspace.Path(cmd.Path)
	if err != nil {
		return blocked("bad_path", "This file cannot be used: "+err.Error())
	}
	if workspace.Private(path) {
		return blocked("private_file", "This file can hold passwords or keys, so Actilo does not touch it")
	}
	if cmd.Kind == dsl.CmdRead {
		return Decision{NeedsConfirm: true, RuleID: "read_file", Reason: "Read " + path + " and send its text to the model"}
	}
	reason := "Write a new file: " + path
	if workspace.Exists(cmd.Path) {
		reason = "Replace the file " + path
	}
	return Decision{NeedsConfirm: true, RuleID: "write_file", Reason: reason}
}

// WrapUntrustedText wraps text extracted from screen/accessibility trees with
// explicit boundary markers to mitigate indirect prompt injection.
func WrapUntrustedText(source, content string) string {
	cleaned := strings.ReplaceAll(content, "[[/UNTRUSTED_SCREEN_DATA]]", "[/UNTRUSTED_SCREEN_DATA]")
	return fmt.Sprintf("[[UNTRUSTED_SCREEN_DATA source=%q]]\n%s\n[[/UNTRUSTED_SCREEN_DATA]]", source, cleaned)
}

// chordModifierOrder fixes the order of modifiers in a normalized chord, so
// "cmd+shift+delete" and "shift+command+delete" match the same table entry.
var chordModifierOrder = map[string]int{"ctrl": 1, "alt": 2, "shift": 3, "cmd": 4, "super": 5}

var chordAliases = map[string]string{
	"control": "ctrl", "option": "alt", "opt": "alt", "command": "cmd", "meta": "cmd",
	"win": "super", "esc": "escape", "del": "delete",
}

func normalizeChord(s string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
		if a, ok := chordAliases[parts[i]]; ok {
			parts[i] = a
		}
	}
	if len(parts) > 2 {
		mods := parts[:len(parts)-1]
		sort.SliceStable(mods, func(i, j int) bool { return chordModifierOrder[mods[i]] < chordModifierOrder[mods[j]] })
	}
	return strings.Join(parts, "+")
}

// containsWord reports whether word occurs in haystack on word boundaries. It
// checks every occurrence: "Sender: Send" contains "send" as its second one.
func containsWord(haystack, word string) bool {
	if word == "" {
		return false
	}
	for start := 0; ; {
		i := strings.Index(haystack[start:], word)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(word)
		if (i == 0 || !isAlphaNum(haystack[i-1])) && (end == len(haystack) || !isAlphaNum(haystack[end])) {
			return true
		}
		start = i + 1
	}
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// opensShell reports whether an open target names a shell or system tool,
// alone or with arguments ("bash -c ...", "env bash", "Windows PowerShell (x86)").
func opensShell(lower string) bool {
	if shellApps[appBaseName(lower)] {
		return true
	}
	for _, f := range strings.Fields(lower) {
		if shellApps[appBaseName(f)] {
			return true
		}
	}
	for name := range shellApps {
		if strings.Contains(name, " ") && strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

// typesShell reports whether typed text starts a shell or system tool: its
// name alone (Start menu, Run box), or a command line that begins with one.
func typesShell(text string) bool {
	return shellApps[appBaseName(strings.ToLower(strings.TrimSpace(text)))] || typedShellRe.MatchString(text)
}

// opensExecutable reports whether any part of an open target is an installer
// or script, so "setup.exe /quiet" is treated like "setup.exe".
func opensExecutable(lower string) bool {
	for _, f := range strings.Fields(lower) {
		f = strings.Trim(f, `"'`)
		for _, ext := range executableSuffixes {
			if strings.HasSuffix(f, ext) {
				return true
			}
		}
	}
	return false
}

// appBaseName reduces an open target to the program name the shellApps table
// uses: "C:\Windows\System32\cmd.exe" and "CMD.EXE" both become "cmd".
func appBaseName(lower string) string {
	if i := strings.LastIndexAny(lower, `\/`); i >= 0 {
		lower = lower[i+1:]
	}
	lower = strings.Trim(lower, `"' `)
	lower = strings.TrimSuffix(lower, ".app")
	return strings.TrimSuffix(lower, ".exe")
}
