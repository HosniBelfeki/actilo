package voice

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptPinsTheModel(t *testing.T) {
	s := string(Script())
	for _, want := range []string{
		"kokoro-v1.0.int8.onnx", "6e742170d309016e5891a994e1ce1559c702a2ccd0075e67ef7157974f6406cb",
		"voices-v1.0.bin", "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d",
		`default="127.0.0.1"`, "--allow-remote", "kokoro-onnx==0.6.1",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("embedded server is missing %q", want)
		}
	}
}

func TestWriteScript(t *testing.T) {
	dir := t.TempDir()
	path, err := WriteScript(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, Script()) || filepath.Base(path) != "actilo_voice.py" {
		t.Fatal("script not written as embedded")
	}
	if err := os.WriteFile(path, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteScript(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, Script()) {
		t.Error("a changed copy on disk was not replaced")
	}
}

// TestScriptCompiles checks the Python syntax when Python is installed.
func TestScriptCompiles(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		if py, err = exec.LookPath("python"); err != nil {
			t.Skip("python not installed")
		}
	}
	path, err := WriteScript(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(py, "-c", "import ast,sys; ast.parse(open(sys.argv[1],encoding='utf-8').read())", path).CombinedOutput(); err != nil {
		t.Fatalf("python syntax: %v\n%s", err, out)
	}
}
