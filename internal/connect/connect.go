// Package connect adds Actilo to the coding agents on this computer as an MCP
// server, so nobody has to find and edit their settings files.
package connect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// serverName is the name of the entry in every agent.
const serverName = "actilo"

// Agent is one program that can use Actilo.
type Agent struct {
	ID   string
	Name string
	Next string // what to do after connecting

	program string // command line tool that edits its own settings
	add     func(command string, args []string) []string
	remove  []string
	file    func(home string) string // or the settings file with "mcpServers"
}

// Agents returns every supported agent.
func Agents() []Agent {
	return []Agent{
		{ID: "claude-code", Name: "Claude Code", Next: "Start a new session and ask for something on your screen.", program: "claude",
			add: func(c string, a []string) []string {
				return append([]string{"mcp", "add", "--scope", "user", serverName, "--", c}, a...)
			},
			remove: []string{"mcp", "remove", "--scope", "user", serverName}},
		{ID: "codex", Name: "Codex", Next: "Start a new session.", program: "codex",
			add: func(c string, a []string) []string {
				return append([]string{"mcp", "add", serverName, "--", c}, a...)
			},
			remove: []string{"mcp", "remove", serverName}},
		{ID: "claude-desktop", Name: "Claude Desktop", Next: "Quit Claude Desktop and open it again.", file: claudeDesktopFile},
		{ID: "cursor", Name: "Cursor", Next: "Open Cursor's MCP settings and check that actilo is on.",
			file: func(home string) string { return filepath.Join(home, ".cursor", "mcp.json") }},
		{ID: "windsurf", Name: "Windsurf", Next: "Refresh the MCP servers in Windsurf.",
			file: func(home string) string { return filepath.Join(home, ".codeium", "windsurf", "mcp_config.json") }},
		{ID: "antigravity", Name: "Google Antigravity", Next: "Refresh the MCP servers in Antigravity.",
			file: func(home string) string { return filepath.Join(home, ".gemini", "config", "mcp_config.json") }},
	}
}

func claudeDesktopFile(home string) string {
	const name = "claude_desktop_config.json"
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), "Claude", name)
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", name)
	}
	return filepath.Join(home, ".config", "Claude", name)
}

// Find returns the agent with this id. "claude" means Claude Code.
func Find(id string) (Agent, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "claude" {
		id = "claude-code"
	}
	for _, a := range Agents() {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

// Installed reports whether the agent seems to be on this computer.
func (a Agent) Installed() bool {
	if a.program != "" {
		_, err := exec.LookPath(a.program)
		return err == nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Dir(a.file(home)))
	return err == nil && st.IsDir()
}

// Add connects Actilo, started as command with args, and returns the settings
// file it changed ("" when the agent's own tool did it). An earlier entry of
// Actilo is replaced.
func (a Agent) Add(command string, args []string) (string, error) {
	if a.program != "" {
		_ = a.run(a.remove) // an entry with an old path would make "add" fail
		return "", a.run(a.add(command, args))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := a.file(home)
	return path, editFile(path, func(servers *object) {
		entry, _ := json.Marshal(map[string]any{"command": command, "args": args})
		servers.set(serverName, entry)
	})
}

// Remove takes Actilo out again.
func (a Agent) Remove() (string, error) {
	if a.program != "" {
		return "", a.run(a.remove)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := a.file(home)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	return path, editFile(path, func(servers *object) { servers.del(serverName) })
}

func (a Agent) run(args []string) error {
	program, err := exec.LookPath(a.program)
	if err != nil {
		return fmt.Errorf("%s is not installed (the %q command was not found)", a.Name, a.program)
	}
	out, err := exec.Command(program, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", a.Name, strings.TrimSpace(string(out)+" ("+err.Error()+")"))
	}
	return nil
}

// Snippet is the entry for an agent that Actilo does not know.
func Snippet(command string, args []string) string {
	b, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{serverName: map[string]any{"command": command, "args": args}}}, "", "  ")
	return string(b)
}

// editFile changes "mcpServers" in a settings file and keeps everything else
// as it is, in the same order. The first change leaves a copy next to it.
func editFile(path string, change func(*object)) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old := data
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	root, err := parseObject(data)
	if err != nil {
		return fmt.Errorf("%s is not plain JSON, so it was not changed: %w", path, err)
	}
	servers := &object{}
	if raw, ok := root.get("mcpServers"); ok {
		if servers, err = parseObject(raw); err != nil {
			return fmt.Errorf("mcpServers in %s: %w", path, err)
		}
	}
	change(servers)
	root.set("mcpServers", servers.raw())
	var out bytes.Buffer
	if err := json.Indent(&out, root.raw(), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600) // other entries can hold keys
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		backup := path + ".before-actilo"
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(backup, old, mode); err != nil {
				return fmt.Errorf("could not keep a copy of the settings, so nothing was changed: %w", err)
			}
		}
	}
	tmp := path + ".actilo-new"
	if err := os.WriteFile(tmp, out.Bytes(), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// object is a JSON object that keeps the order of its keys.
type object struct {
	keys   []string
	values []json.RawMessage
}

func parseObject(data []byte) (*object, error) {
	if !json.Valid(data) {
		var v any
		return nil, json.Unmarshal(data, &v)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("expected an object")
	}
	o := &object{}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		o.set(k.(string), v)
	}
	return o, nil
}

func (o *object) get(key string) (json.RawMessage, bool) {
	for i, k := range o.keys {
		if k == key {
			return o.values[i], true
		}
	}
	return nil, false
}

func (o *object) set(key string, value json.RawMessage) {
	for i, k := range o.keys {
		if k == key {
			o.values[i] = value
			return
		}
	}
	o.keys, o.values = append(o.keys, key), append(o.values, value)
}

func (o *object) del(key string) {
	for i, k := range o.keys {
		if k == key {
			o.keys, o.values = append(o.keys[:i], o.keys[i+1:]...), append(o.values[:i], o.values[i+1:]...)
			return
		}
	}
}

func (o *object) raw() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(k)
		b.Write(key)
		b.WriteByte(':')
		b.Write(o.values[i])
	}
	b.WriteByte('}')
	return b.Bytes()
}
