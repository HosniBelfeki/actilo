// Package phonon installs and runs Actilo's optional local voice: Phonon 31M,
// a small English text-to-speech model by Gradium that runs on the CPU. It
// needs no Docker, Python or account.
//
// Nothing is downloaded until the user asks for it. The program and the model
// come from their official releases at fixed versions, and every file must
// match a SHA-256 written in this package before it is used.
package phonon

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	version = "0.10.0"
	// VoiceName is the voice that is installed.
	VoiceName = "Easton"

	runtimeURL = "https://github.com/gradium-ai/xn-ptts/releases/download/v" + version + "/"
	modelURL   = "https://huggingface.co/gradium/phonon-31m-en/resolve/92741c5b07d085ff840e26fea8ce43110b87852f/"
	voiceURL   = "https://huggingface.co/gradium/phonon-voices/resolve/48cc4f312168a83651a71485b58640f09ad4bc36/voices/"

	// stallTimeout ends a download that stopped sending data.
	stallTimeout = 30 * time.Second
	// maxProgramSize caps the unpacked program (it is about 22 MB).
	maxProgramSize = 200 << 20
)

var (
	// ErrNotInstalled is returned by Speak before Install has finished.
	ErrNotInstalled = errors.New("the local voice is not installed")
	// ErrUnsupported means there is no Phonon program for this computer.
	ErrUnsupported = errors.New("the local voice is not available for this system")
	// ErrBusy means an install is already running.
	ErrBusy = errors.New("the local voice is already being installed")
)

// asset is one download. Archives are unpacked, other files are kept as name.
type asset struct {
	name    string
	url     string
	size    int64
	sha256  string
	archive bool
}

// programs maps GOOS/GOARCH to the official Phonon command line program.
var programs = map[string]asset{
	"windows/amd64": {name: "ptts-" + version + "-x86_64-pc-windows-msvc.zip", size: 8030849, sha256: "24010c60337fd327c9447389fdfc13c90904a81aee2e304a086758f86cef6d2d"},
	"darwin/arm64":  {name: "ptts-" + version + "-aarch64-apple-darwin.tar.gz", size: 8737987, sha256: "1148fc9e5d3f914b84d3e54fe4dc434c02a4810b1a165a4769d4e8a5fcb23e2c"},
	"darwin/amd64":  {name: "ptts-" + version + "-x86_64-apple-darwin.tar.gz", size: 8975904, sha256: "e21ff875b7590e017e1e26757c6d162884f065f17e025ce2874563190815340f"},
	"linux/amd64":   {name: "ptts-" + version + "-x86_64-unknown-linux-gnu.tar.gz", size: 9608123, sha256: "71bde07804987b3a2fb55eac0228c5c16658e275e43b8d7d258a139d8c8078b1"},
	"linux/arm64":   {name: "ptts-" + version + "-aarch64-unknown-linux-gnu.tar.gz", size: 9288383, sha256: "77fc12f1fcd45afd4ebc73bc2b7e314d66b1df961bd09313c24681bfd9861081"},
}

// modelFiles are the Apache 2.0 model and voice.
var modelFiles = []asset{
	{name: "config.json", url: modelURL + "config.json", size: 4634, sha256: "b5d0f88353638370d94035b7d73d7d6577c0554d78f8d7ecfd40490aae39ae85"},
	{name: "tokenizer.json", url: modelURL + "tokenizer.json", size: 277967, sha256: "691a00068fa7b989f2f3e5ae5daa2d1a5bb319f2d5360deafcfb19a8bb6e7936"},
	{name: "default-voice.safetensors", url: modelURL + "default-voice.safetensors", size: 256136, sha256: "dc537478eaadc1a5257fcda2e3501ab81e14c111a5d95a5838f350db2afd0f1a"},
	{name: VoiceName + ".safetensors", url: voiceURL + "LMDIYE0Oa377Qh6Z.safetensors", size: 256136, sha256: "45c582673cb20edb04ddcca2b5a8865ddfb0a82599efadb269021e87d20fbdd4"},
	{name: "model.q8.gguf", url: modelURL + "model.q8.gguf", size: 64512352, sha256: "a7d9aad2cd6dc66473f24a08bc6d2939030ef4d751ef82349361fbef3272dbae"},
}

func assetsFor(platform string) []asset {
	p, ok := programs[platform]
	if !ok {
		return nil
	}
	p.url, p.archive = runtimeURL+p.name, true
	return append([]asset{p}, modelFiles...)
}

// Status describes the local voice for the UI.
type Status struct {
	Supported  bool   `json:"supported"`
	Installed  bool   `json:"installed"`
	Installing bool   `json:"installing"`
	Voice      string `json:"voice"`
	DoneBytes  int64  `json:"done_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Error      string `json:"error,omitempty"`
}

// Manager installs, removes and runs the local voice in one folder.
type Manager struct {
	root   string
	assets []asset
	client *http.Client
	// speaking holds one token: one sentence is generated at a time, and
	// Remove waits for it.
	speaking chan struct{}

	mu         sync.Mutex
	installing bool
	cancel     context.CancelFunc
	done       int64
	lastErr    string
}

// New returns a manager that keeps its files in root, for this computer.
func New(root string) *Manager {
	return newManager(root, assetsFor(runtime.GOOS+"/"+runtime.GOARCH), &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: stallTimeout},
		CheckRedirect: checkRedirect,
	})
}

func newManager(root string, assets []asset, client *http.Client) *Manager {
	return &Manager{root: root, assets: assets, client: client, speaking: make(chan struct{}, 1)}
}

// checkRedirect keeps downloads on GitHub's and Hugging Face's own hosts.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if !trustedURL(req.URL) {
		return fmt.Errorf("download redirected to an unexpected host: %s", req.URL.Hostname())
	}
	return nil
}

func trustedURL(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"github.com", "githubusercontent.com", "huggingface.co", "hf.co"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// dir is the installed copy. It only exists once every file was checked.
func (m *Manager) dir() string { return filepath.Join(m.root, version) }

func (m *Manager) program() string { return filepath.Join(m.dir(), programName()) }

func programName() string {
	if runtime.GOOS == "windows" {
		return "ptts.exe"
	}
	return "ptts"
}

// Installed reports whether the voice is ready to speak.
func (m *Manager) Installed() bool {
	if m == nil {
		return false
	}
	st, err := os.Stat(m.program())
	return err == nil && st.Mode().IsRegular()
}

// Status returns the current state.
func (m *Manager) Status() Status {
	if m == nil {
		return Status{}
	}
	s := Status{Supported: len(m.assets) > 0, Installed: m.Installed(), Voice: VoiceName}
	for _, a := range m.assets {
		s.TotalBytes += a.size
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s.Installing, s.DoneBytes, s.Error = m.installing, m.done, m.lastErr
	return s
}

// Start installs the voice in the background. Follow it with Status.
func (m *Manager) Start() error {
	ctx, err := m.begin(context.Background())
	if err != nil {
		return err
	}
	go func() { _ = m.finish(m.install(ctx)) }()
	return nil
}

// Install downloads and checks the voice, and returns when it is ready.
func (m *Manager) Install(ctx context.Context) error {
	ctx, err := m.begin(ctx)
	if err != nil {
		return err
	}
	return m.finish(m.install(ctx))
}

func (m *Manager) begin(parent context.Context) (context.Context, error) {
	if len(m.assets) == 0 {
		return nil, ErrUnsupported
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.installing {
		return nil, ErrBusy
	}
	ctx, cancel := context.WithCancel(parent)
	m.installing, m.cancel, m.done, m.lastErr = true, cancel, 0, ""
	return ctx, nil
}

func (m *Manager) finish(err error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancel()
	m.installing, m.cancel = false, nil
	if err != nil && !errors.Is(err, context.Canceled) {
		m.lastErr = err.Error()
	}
	return err
}

func (m *Manager) install(ctx context.Context) error {
	if m.Installed() {
		return nil
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return fmt.Errorf("could not create the voice folder: %w", err)
	}
	// Work in a separate folder, so a stopped install never looks complete.
	tmp, err := os.MkdirTemp(m.root, "installing-")
	if err != nil {
		return fmt.Errorf("could not create the voice folder: %w", err)
	}
	defer os.RemoveAll(tmp)

	for _, a := range m.assets {
		file := filepath.Join(tmp, a.name)
		if err := m.download(ctx, a, file); err != nil {
			return err
		}
		if a.archive {
			if err := unpackProgram(file, tmp); err != nil {
				return fmt.Errorf("could not unpack %s: %w", a.name, err)
			}
			if err := os.Remove(file); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A folder without the program is left from a broken copy.
	if err := os.RemoveAll(m.dir()); err != nil {
		return fmt.Errorf("could not replace the old voice: %w", err)
	}
	if err := os.Rename(tmp, m.dir()); err != nil {
		return fmt.Errorf("could not finish the install: %w", err)
	}
	return nil
}

func (m *Manager) download(ctx context.Context, a asset, file string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(stallTimeout, func() { cancel(errors.New("the connection stopped sending data")) })
	defer stall.Stop()

	fail := func(err error) error {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return fmt.Errorf("could not download %s: %w", a.name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return fail(err)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return fail(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("HTTP %d", res.StatusCode))
	}

	out, err := os.Create(file)
	if err != nil {
		return fail(err)
	}
	sum := sha256.New()
	progress := writerFunc(func(p []byte) (int, error) {
		stall.Reset(stallTimeout)
		m.mu.Lock()
		m.done += int64(len(p))
		m.mu.Unlock()
		return len(p), nil
	})
	// One byte more than expected is enough to know the file is wrong.
	n, err := io.Copy(io.MultiWriter(out, sum, progress), io.LimitReader(res.Body, a.size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail(err)
	}
	if n != a.size || hex.EncodeToString(sum.Sum(nil)) != a.sha256 {
		return fmt.Errorf("%s does not match its checksum, so it was not installed", a.name)
	}
	return nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// unpackProgram takes the program and its licenses out of an archive. Files
// are written under their base name only, so a path in the archive cannot
// leave dir.
func unpackProgram(archive, dir string) error {
	found := false
	take := func(name string, r io.Reader) error {
		base := path.Base(strings.ReplaceAll(name, `\`, "/"))
		mode := os.FileMode(0o644)
		switch base {
		case programName():
			found, mode = true, 0o755
		case "LICENSE-APACHE", "LICENSE-MIT":
		default:
			return nil
		}
		f, err := os.OpenFile(filepath.Join(dir, base), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, maxProgramSize+1))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && n > maxProgramSize {
			err = fmt.Errorf("%s is too large", base)
		}
		return err
	}

	var err error
	if strings.HasSuffix(archive, ".zip") {
		err = walkZip(archive, take)
	} else {
		err = walkTarGz(archive, take)
	}
	if err == nil && !found {
		err = fmt.Errorf("%s is missing", programName())
	}
	return err
}

func walkZip(file string, take func(string, io.Reader) error) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, e := range z.File {
		if !e.Mode().IsRegular() {
			continue
		}
		r, err := e.Open()
		if err != nil {
			return err
		}
		err = take(e.Name, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func walkTarGz(file string, take func(string, io.Reader) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	for t := tar.NewReader(gz); ; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := take(h.Name, t); err != nil {
				return err
			}
		}
	}
}

// Remove stops a running install, or deletes the installed voice.
func (m *Manager) Remove() error {
	m.mu.Lock()
	if m.installing {
		m.cancel()
		m.mu.Unlock()
		return nil
	}
	m.lastErr = ""
	m.mu.Unlock()

	m.speaking <- struct{}{}
	defer func() { <-m.speaking }()
	if err := os.RemoveAll(m.dir()); err != nil {
		return fmt.Errorf("could not remove the local voice: %w", err)
	}
	return nil
}

// Speak reads text aloud and returns the audio as WAV.
func (m *Manager) Speak(ctx context.Context, text string) ([]byte, error) {
	select {
	case m.speaking <- struct{}{}:
		defer func() { <-m.speaking }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if !m.Installed() {
		return nil, ErrNotInstalled
	}
	tmp, err := os.MkdirTemp("", "actilo-voice-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, "speech.wav")

	cmd := exec.CommandContext(ctx, m.program(), speakArgs(m.dir(), out, text)...)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "HF_HUB_OFFLINE=1") // speaking never uses the network
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("the local voice failed: %w: %s", err, lastLine(stderr.String()))
	}
	return os.ReadFile(out)
}

// speakArgs builds the command line. "--" ends the options, so text that
// starts with a dash is read aloud and never treated as an option.
func speakArgs(dir, out, text string) []string {
	return []string{
		"--model", dir,
		"--voice", filepath.Join(dir, VoiceName+".safetensors"),
		"--lang", "en",
		"--quant", "q8",
		"--device", "cpu",
		"--threads", strconv.Itoa(min(4, runtime.NumCPU())),
		"--output", out,
		"--", text,
	}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
