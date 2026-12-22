package hud

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/phonon"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func newSpeechHUD(t *testing.T, cfg config.Config) *httptest.Server {
	t.Helper()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	srv := NewServer(cfg, drv, brain, agent.NewEngine(cfg, drv, brain))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestSpeakIsOffWithoutTTSURL(t *testing.T) {
	ts := newSpeechHUD(t, config.Default())
	res, err := http.Post(ts.URL+"/api/speak", "application/json", bytes.NewBufferString(`{"text":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", res.StatusCode)
	}

	res, err = http.Get(ts.URL + "/api/speech")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var st struct {
		TTS struct{ Configured bool } `json:"tts"`
	}
	_ = json.NewDecoder(res.Body).Decode(&st)
	if st.TTS.Configured {
		t.Fatal("tts should not be configured")
	}
}

func TestLocalVoiceActionIsChecked(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	srv := NewServer(cfg, drv, brain, agent.NewEngine(cfg, drv, brain))
	srv.SetLocalVoice(phonon.New(t.TempDir()))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for body, want := range map[string]int{
		`{"action":"remove"}`: http.StatusAccepted,
		`{"action":"format"}`: http.StatusBadRequest,
		`nope`:                http.StatusBadRequest,
	} {
		res, err := http.Post(ts.URL+"/api/speech/local", "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: status = %d, want %d", body, res.StatusCode, want)
		}
	}
	res, err := http.Get(ts.URL + "/api/speech/local")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET must not install anything: status = %d", res.StatusCode)
	}
}

func TestSpeakProxiesAudioAndVoiceUsesTranscription(t *testing.T) {
	speechSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("MP3DATA"))
		case "/v1/audio/transcriptions":
			_, _ = w.Write([]byte(`{"text":"scroll down"}`))
		}
	}))
	defer speechSrv.Close()

	cfg := config.Default()
	cfg.TTSURL = speechSrv.URL + "/v1"
	cfg.STTURL = speechSrv.URL + "/v1"
	ts := newSpeechHUD(t, cfg)

	res, err := http.Post(ts.URL+"/api/speak", "application/json", bytes.NewBufferString(`{"text":"Done. The result is 408."}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "audio/mpeg" || string(body) != "MP3DATA" {
		t.Fatalf("speak: %d %q %q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}

	wav := base64.StdEncoding.EncodeToString(make([]byte, 128))
	res, err = http.Post(ts.URL+"/api/voice", "application/json", bytes.NewBufferString(`{"wav_b64":"`+wav+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != http.StatusAccepted || out["text"] != "scroll down" {
		t.Fatalf("voice: %d %+v", res.StatusCode, out)
	}
}
