// Package voice starts Actilo's local text-to-speech server: Kokoro-82M
// (int8, 88 MiB) on the CPU, behind the OpenAI speech API, on Windows, macOS
// and Linux. The Python server is embedded in the binary and run with uv,
// which installs its dependencies in an isolated environment on first use.
package voice

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed actilo_voice.py
var script []byte

// Script returns the embedded server source.
func Script() []byte { return script }

// ErrNoUV means uv is not installed.
var ErrNoUV = errors.New("uv is not installed")

// InstallHint says how to install uv on this OS.
func InstallHint() string {
	switch runtime.GOOS {
	case "windows":
		return "winget install --id=astral-sh.uv -e"
	case "darwin":
		return "brew install uv"
	default:
		return "curl -LsSf https://astral.sh/uv/install.sh | sh   (or: pipx install uv)"
	}
}

// WriteScript puts the server in dir and returns its path. It rewrites the
// file only when the embedded copy changed.
func WriteScript(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "actilo_voice.py")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, script) {
		return path, nil
	}
	if err := os.WriteFile(path, script, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// Command builds the uv command that runs the server with args. The caller
// sets its standard streams and starts it.
func Command(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		return nil, fmt.Errorf("%w: install it with `%s`, then run `actilo voice` again", ErrNoUV, InstallHint())
	}
	path, err := WriteScript(dir)
	if err != nil {
		return nil, fmt.Errorf("could not write the voice server: %w", err)
	}
	full := append([]string{"run", "--quiet", "--script", path}, args...)
	return exec.CommandContext(ctx, uv, full...), nil
}
