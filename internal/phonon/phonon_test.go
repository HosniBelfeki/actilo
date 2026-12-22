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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assetOf(name, url string, body []byte, archive bool) asset {
	sum := sha256.Sum256(body)
	return asset{name: name, url: url, size: int64(len(body)), sha256: hex.EncodeToString(sum[:]), archive: archive}
}

func leftovers(t *testing.T, root string) []string {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(root, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestInstallAndRemove(t *testing.T) {
	program := zipOf(t, map[string]string{"ptts-x/" + programName(): "program", "ptts-x/LICENSE-MIT": "MIT", "ptts-x/README.md": "no"})
	model := []byte("weights")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/p.zip" {
			_, _ = w.Write(program)
			return
		}
		_, _ = w.Write(model)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "phonon")
	m := newManager(root, []asset{assetOf("p.zip", srv.URL+"/p.zip", program, true), assetOf("model.q8.gguf", srv.URL+"/m", model, false)}, srv.Client())
	if st := m.Status(); !st.Supported || st.Installed || st.TotalBytes != int64(len(program)+len(model)) {
		t.Fatalf("before: %+v", st)
	}
	if err := m.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(); !st.Installed || st.Installing || st.DoneBytes != st.TotalBytes || st.Error != "" {
		t.Fatalf("after: %+v", st)
	}
	for name, want := range map[string]bool{programName(): true, "LICENSE-MIT": true, "model.q8.gguf": true, "README.md": false, "p.zip": false} {
		if _, err := os.Stat(filepath.Join(m.dir(), name)); (err == nil) != want {
			t.Errorf("%s present = %v, want %v", name, err == nil, want)
		}
	}
	if got := leftovers(t, root); len(got) != 1 {
		t.Errorf("leftover files: %v", got)
	}
	if err := m.Remove(); err != nil || m.Installed() {
		t.Fatalf("remove: %v, installed = %v", err, m.Installed())
	}
}

func TestInstallRefusesAChangedFile(t *testing.T) {
	good := zipOf(t, map[string]string{programName(): "program"})
	bad := bytes.Clone(good)
	bad[len(bad)/2] ^= 1
	for name, body := range map[string][]byte{"changed": bad, "longer": append(bytes.Clone(good), 'x'), "shorter": good[:len(good)-1]} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
		root := t.TempDir()
		m := newManager(root, []asset{assetOf("p.zip", srv.URL, good, true)}, srv.Client())
		err := m.Install(context.Background())
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "checksum") || m.Installed() || m.Status().Error == "" {
			t.Errorf("%s: err = %v, installed = %v", name, err, m.Installed())
		}
		if got := leftovers(t, root); len(got) != 0 {
			t.Errorf("%s: leftover files: %v", name, got)
		}
	}
}

func TestRemoveCancelsARunningInstall(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("a"))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	m := newManager(t.TempDir(), []asset{{name: "p.zip", url: srv.URL, size: 10, archive: true}}, srv.Client())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := m.Start(); !errors.Is(err, ErrBusy) {
		t.Errorf("second install: %v, want ErrBusy", err)
	}
	if err := m.Remove(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); m.Status().Installing; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the install did not stop")
		}
	}
	if st := m.Status(); st.Installed || st.Error != "" {
		t.Errorf("a cancelled install is not an error: %+v", st)
	}
}

func TestUnpackStaysInsideTheFolder(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"../../" + programName(), "../evil.txt"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: 1, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte("x"))
	}
	_ = tw.Close()
	_ = gz.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "p.tar.gz")
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unpackProgram(archive, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, programName())); err != nil {
		t.Error("the program was not unpacked into the folder")
	}
	if got := leftovers(t, root); len(got) != 1 {
		t.Errorf("files outside the folder: %v", got)
	}
}

func TestDownloadsArePinnedAndTrusted(t *testing.T) {
	for platform := range programs {
		for _, a := range assetsFor(platform) {
			u, err := url.Parse(a.url)
			if err != nil || !trustedURL(u) || len(a.sha256) != 64 || a.size <= 0 {
				t.Errorf("%s: bad download %+v", platform, a)
			}
		}
	}
	for raw, want := range map[string]bool{
		"https://release-assets.githubusercontent.com/x": true, "https://cdn.hf.co/x": true,
		"http://github.com/x": false, "https://github.com.evil.example/x": false, "https://evilhf.co/x": false,
	} {
		u, _ := url.Parse(raw)
		if trustedURL(u) != want {
			t.Errorf("trustedURL(%s) = %v", raw, !want)
		}
	}
}

func TestSpeakArgsKeepTextOutOfTheOptions(t *testing.T) {
	args := speakArgs("d", "o.wav", "--output evil.wav")
	if n := len(args); args[n-2] != "--" || args[n-1] != "--output evil.wav" {
		t.Errorf("text must follow --: %q", args)
	}
	if _, err := newManager(t.TempDir(), nil, nil).Speak(context.Background(), "hi"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("err = %v, want ErrNotInstalled", err)
	}
}
