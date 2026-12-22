package speech

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"phonon"}]}`))
		case "/v1/audio/speech":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["voice"] == "nobody" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"unknown voice nobody"}}`))
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3:" + req["input"].(string)))
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if _, _, err := r.FormFile("file"); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"text":"  open the calculator "}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestSpeakAndTranscribe(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()
	s := New(config.Config{TTSURL: srv.URL + "/v1", TTSModel: "tts-1", TTSVoice: "default", STTURL: srv.URL + "/v1", STTModel: "whisper-1"})

	if ok, reason := s.TTSStatus(context.Background()); !ok {
		t.Fatalf("status: %s", reason)
	}
	body, ct, err := s.Speak(context.Background(), "The result is **408**.", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(body)
	body.Close()
	if ct != "audio/mpeg" || string(raw) != "ID3:The result is 408." {
		t.Fatalf("got %q %q", ct, raw)
	}

	if _, _, err := s.Speak(context.Background(), "hi", "nobody"); err == nil || !strings.Contains(err.Error(), "unknown voice") {
		t.Fatalf("want server error message, got %v", err)
	}

	text, err := s.Transcribe(context.Background(), make([]byte, 64))
	if err != nil || text != "open the calculator" {
		t.Fatalf("transcribe: %q %v", text, err)
	}
}

type fakeLocal struct{ installed bool }

func (f *fakeLocal) Installed() bool { return f.installed }
func (f *fakeLocal) Speak(_ context.Context, text string) ([]byte, error) {
	return []byte("WAV:" + text), nil
}

func TestInstalledLocalVoiceReplacesTheServer(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()
	local := &fakeLocal{}
	s := New(config.Config{TTSURL: srv.URL + "/v1", TTSModel: "tts-1", TTSVoice: "default"})
	s.UseLocal(local)
	for _, step := range []struct {
		installed bool
		ct, body  string
	}{{false, "audio/mpeg", "ID3:Done."}, {true, "audio/wav", "WAV:Done."}, {false, "audio/mpeg", "ID3:Done."}} {
		local.installed = step.installed
		body, ct, err := s.Speak(context.Background(), "**Done.**", "")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(body)
		body.Close()
		if ct != step.ct || string(raw) != step.body {
			t.Errorf("installed = %v: got %q %q", step.installed, ct, raw)
		}
	}

	// No server at all: the local voice is enough.
	s = New(config.Config{})
	s.UseLocal(&fakeLocal{installed: true})
	if ok, reason := s.TTSStatus(context.Background()); !ok || !s.TTSConfigured() {
		t.Errorf("the local voice needs no ACTILO_TTS_URL: %s", reason)
	}
}

func TestDisabledWithoutURL(t *testing.T) {
	s := New(config.Config{})
	if _, _, err := s.Speak(context.Background(), "hi", ""); err != ErrDisabled {
		t.Fatalf("want ErrDisabled, got %v", err)
	}
	if _, err := s.Transcribe(context.Background(), []byte("x")); err != ErrDisabled {
		t.Fatalf("want ErrDisabled, got %v", err)
	}
}

func TestPrepareTextMasksSecretsAndCuts(t *testing.T) {
	got := PrepareText("Your key is sk-proj-abcdefghijklmnopqrstuvwxyz0123456789 ok")
	if strings.Contains(got, "abcdefghijklmnop") {
		t.Fatalf("secret was not masked: %q", got)
	}
	long := strings.Repeat("This is a sentence. ", 80)
	if cut := PrepareText(long); len(cut) > MaxSpeakChars || !strings.HasSuffix(cut, ".") {
		t.Fatalf("bad cut (%d chars): %q", len(cut), cut[len(cut)-20:])
	}
}
