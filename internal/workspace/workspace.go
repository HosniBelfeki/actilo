// Package workspace runs command lines and reads and writes text files for the
// agent. Every call comes after the user approved that exact command or file:
// the safety policy never lets one through without asking. This package adds
// the limits that hold even then: no API keys in the environment of a command,
// no reading of files that hold passwords or keys, and an end for everything.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

const (
	// Timeout ends a command that does not finish.
	Timeout = 2 * time.Minute
	// maxOutput is how much text of a command or file goes to the model.
	maxOutput = 8000
	// maxFile is the largest file that can be read or replaced.
	maxFile = 2 << 20
	// MaxCommand is the longest command line. Nobody reviews a longer one.
	MaxCommand = 2000
)

// Shell names what runs the commands, for the model.
func Shell() string {
	if runtime.GOOS == "windows" {
		return "Windows PowerShell 5.1"
	}
	return "sh"
}

// CheckCommand refuses a command line that the user could not judge by reading
// it: too long, or with characters that do not show or change the order of the
// others on the screen.
func CheckCommand(line string) error {
	if len(line) > MaxCommand {
		return fmt.Errorf("the command is longer than %d characters", MaxCommand)
	}
	return checkVisible(line)
}

func checkVisible(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("the text is not valid UTF-8")
	}
	for _, r := range s {
		if r == ' ' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || (unicode.IsSpace(r) && r != ' ') {
			return fmt.Errorf("the text holds an invisible character (U+%04X)", r)
		}
	}
	return nil
}

// Run runs one command line in the user's home folder and returns what it
// printed. The error is only for a command that could not start or was ended:
// a failed command is a result that the model has to see.
func Run(ctx context.Context, line string) (string, error) {
	if err := CheckCommand(line); err != nil {
		return "", err
	}
	runCtx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
			"[Console]::OutputEncoding=[Text.Encoding]::UTF8; "+line)
	} else {
		cmd = exec.CommandContext(runCtx, "/bin/sh", "-c", line)
	}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.Env = cleanEnv(os.Environ())
	out := &capped{}
	cmd.Stdout, cmd.Stderr = out, out
	ownGroup(cmd) // ending the command also ends what it started
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	text := redact.String(strings.TrimSpace(strings.ToValidUTF8(strings.TrimPrefix(out.String(), "\ufeff"), "?")))
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case runCtx.Err() != nil:
		return text, fmt.Errorf("the command was ended after %s", Timeout)
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		text = strings.TrimSpace(text + fmt.Sprintf("\n(exit code %d)", exit.ExitCode()))
	case errors.Is(err, exec.ErrWaitDelay): // it left something running, such as an app
	case err != nil:
		return "", fmt.Errorf("the command could not start: %w", err)
	}
	if text == "" {
		text = "(finished, no output)"
	}
	return text, nil
}

// cleanEnv leaves out variables that hold keys, so that a command cannot show
// them to the model.
func cleanEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		secret := strings.HasPrefix(upper, "ACTILO_")
		for _, w := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL"} {
			secret = secret || strings.Contains(upper, w)
		}
		if !secret {
			out = append(out, kv)
		}
	}
	return out
}

// capped keeps the start and the end of a long output, where the news is.
type capped struct {
	mu      sync.Mutex
	head    []byte
	tail    []byte
	dropped int
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	if room := maxOutput/2 - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head = append(c.head, p[:k]...)
		p = p[k:]
	}
	c.tail = append(c.tail, p...)
	if over := len(c.tail) - maxOutput/2; over > 0 {
		c.dropped += over
		c.tail = append(c.tail[:0], c.tail[over:]...)
	}
	return n, nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped == 0 {
		return string(c.head) + string(c.tail)
	}
	return fmt.Sprintf("%s\n[... %d characters left out ...]\n%s", c.head, c.dropped, c.tail)
}

// Path turns what the model wrote into a full path. A relative path starts in
// the user's home folder.
func Path(p string) (string, error) {
	if err := checkVisible(p); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(home, p)
	}
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" && (strings.HasPrefix(p, `\\`) || strings.Contains(p[min(2, len(p)):], ":")) {
		return "", errors.New("network paths and file streams are not supported")
	}
	return p, nil
}

// Private reports whether a file holds passwords or keys. Those are never read
// or written, whatever the user clicks: a page on the screen could have asked
// for them.
func Private(path string) bool {
	names := []string{path}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		names = append(names, real)
	} else if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		names = append(names, filepath.Join(dir, filepath.Base(path))) // a new file
	}
	for _, n := range names {
		if private(n) {
			return true
		}
	}
	return false
}

var privateDirs = map[string]bool{
	".ssh": true, ".gnupg": true, ".aws": true, ".azure": true, ".kube": true, ".docker": true, ".password-store": true,
	".actilo": true, "keychains": true, "gcloud": true, "keyrings": true, "credentials": true, "user data": true, ".mozilla": true,
}

func private(path string) bool {
	if rel, err := filepath.Rel(config.DataDir(), path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	parts := strings.Split(strings.ToLower(filepath.ToSlash(path)), "/")
	base := parts[len(parts)-1]
	for _, d := range parts[:len(parts)-1] {
		if privateDirs[strings.TrimRight(d, " .")] {
			return true
		}
	}
	base = strings.TrimRight(base, " .") // Windows ignores these at the end
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") || strings.HasPrefix(base, "id_ecdsa") {
		return true
	}
	switch base {
	case ".netrc", "_netrc", ".npmrc", ".pypirc", ".git-credentials", ".pgpass", "shadow", "login data", "cookies":
		return true
	}
	switch filepath.Ext(base) {
	case ".pem", ".key", ".pfx", ".p12", ".kdbx", ".ppk", ".jks", ".keystore":
		return true
	}
	return false
}

var errPrivate = errors.New("this file can hold passwords or keys, so Actilo does not touch it")

// Read returns the text of a file, shortened when it is long.
func Read(p string) (string, error) {
	path, err := Path(p)
	if err != nil {
		return "", err
	}
	if Private(path) {
		return "", errPrivate
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", plain(err)
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("this is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", plain(err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return "", plain(err)
	}
	if len(data) > maxFile {
		return "", fmt.Errorf("the file is larger than %d MB", maxFile>>20)
	}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("this is not a text file. Open it in its app instead")
	}
	if len(data) == 0 {
		return "(the file is empty)", nil
	}
	out := &capped{}
	_, _ = out.Write(data)
	return redact.String(strings.ToValidUTF8(out.String(), "")), nil
}

// Write saves text to a file and says what it did. A file that was there is
// kept in the "replaced" folder of ~/.actilo.
func Write(p, text string) (string, error) {
	path, err := Path(p)
	if err != nil {
		return "", err
	}
	if Private(path) {
		return "", errPrivate
	}
	mode := os.FileMode(0o644)
	note := "saved"
	if st, err := os.Stat(path); err == nil {
		if !st.Mode().IsRegular() {
			return "", errors.New("this is not a file")
		}
		if st.Size() > maxFile {
			return "", fmt.Errorf("the file there is larger than %d MB, so it was not replaced", maxFile>>20)
		}
		mode = st.Mode().Perm()
		old, err := os.ReadFile(path)
		if err != nil {
			return "", plain(err)
		}
		kept, err := keep(filepath.Base(path), old)
		if err != nil {
			return "", fmt.Errorf("could not keep a copy of the old file, so nothing was changed: %w", plain(err))
		}
		note = "replaced. The old one is " + kept
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", plain(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return "", errors.New("the folder does not exist")
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		return "", plain(err)
	}
	return path + " " + note, nil
}

// keep stores the old text of a file that is about to be replaced.
func keep(name string, text []byte) (string, error) {
	dir := filepath.Join(config.DataDir(), "replaced")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, time.Now().Format("20060102-150405")+"-*-"+name)
	if err != nil {
		return "", err
	}
	_, err = f.Write(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return f.Name(), err
}

// Exists reports whether writing to p would replace a file.
func Exists(p string) bool {
	path, err := Path(p)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// plain drops the repeated path from a file error.
func plain(err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return errors.New("the file does not exist")
	case errors.Is(err, os.ErrPermission):
		return errors.New("no permission for this file")
	}
	return err
}
