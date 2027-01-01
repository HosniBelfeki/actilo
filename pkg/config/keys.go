package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// keyVar is the variable a provider's key is saved under.
func keyVar(p ProviderKind) string {
	switch p {
	case ProviderVercel:
		return "AI_GATEWAY_API_KEY"
	case ProviderOpenAI:
		return "OPENAI_API_KEY"
	case ProviderGemini, ProviderGeminiLive:
		return "GEMINI_API_KEY"
	case ProviderAnthropic:
		return "ANTHROPIC_API_KEY"
	case ProviderOpenRouter:
		return "OPENROUTER_API_KEY"
	}
	return ""
}

// CleanKey takes the spaces and quotes off a pasted key and refuses anything
// that cannot be one.
func CleanKey(key string) (string, error) {
	key = strings.Trim(strings.TrimSpace(key), `"'`)
	if len(key) < 8 || len(key) > 512 {
		return "", errors.New("that does not look like an API key")
	}
	for _, r := range key {
		if r <= ' ' || r > '~' || r == '"' || r == '\'' || r == '#' {
			return "", errors.New("that does not look like an API key")
		}
	}
	return key, nil
}

// SaveKey keeps a provider's key in ~/.actilo/.env, readable only by the user,
// and uses it from now on. Every other line of the file stays as it is.
func SaveKey(p ProviderKind, key string) error {
	name := keyVar(p)
	if name == "" {
		return fmt.Errorf("%s does not use a key", p)
	}
	key, err := CleanKey(key)
	if err != nil {
		return err
	}
	path, err := EnsureUserEnv()
	if err != nil {
		return fmt.Errorf("could not create the settings file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("could not read the settings file: %w", err)
	}
	// A key set outside this file is read first at the next start, so a new one
	// saved here would seem to disappear.
	for _, n := range []string{"ACTILO_API_KEY", name} {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" && v != key && v != envValue(string(data), n) {
			return fmt.Errorf("%s is already set outside Actilo, and that one is used first. Change it there", n)
		}
	}
	if v := envValue(string(data), "ACTILO_API_KEY"); v != "" && v != key {
		return fmt.Errorf("ACTILO_API_KEY in %s is used first. Remove that line", path)
	}
	if err := writePrivate(path, setEnvLine(string(data), name, key)); err != nil {
		return fmt.Errorf("could not save the key: %w", err)
	}
	return os.Setenv(name, key)
}

// envValue returns the value of name in the text of a .env file.
func envValue(text, name string) string {
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && strings.TrimSpace(k) == name {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// setEnvLine puts name=value in the text: in place of the line that sets it,
// else of the empty "# NAME=" line of the template, else at the end.
func setEnvLine(text, name, value string) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	at := -1
	for i, line := range lines {
		k, _, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == name {
			at = i
			break
		}
		if at < 0 && strings.TrimSpace(line) == "# "+name+"=" {
			at = i
		}
	}
	if at < 0 {
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = lines[:n-1]
		}
		lines = append(lines, "", "")
		at = len(lines) - 2
	}
	lines[at] = name + "=" + value
	return strings.Join(lines, nl)
}

// writePrivate replaces the file in one step, so a crash cannot leave half a
// file and lose the user's other settings.
func writePrivate(path, text string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".env-*") // created with 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
