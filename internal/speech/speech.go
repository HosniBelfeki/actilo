// Package speech talks to text-to-speech and speech-to-text servers that use
// OpenAI's audio API: POST /audio/speech and POST /audio/transcriptions.
//
// The reference server is Phonon's ptts-openai-server, which runs on the CPU
// next to Actilo (see docker-compose.yml, profile "voice"). OpenAI itself and
// any other compatible server work the same way.
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// MaxSpeakChars caps one request. Phonon accepts 4096; Actilo only speaks
// short replies, so a longer text is cut at a sentence end.
const MaxSpeakChars = 600

// ErrDisabled is returned when the matching URL is not configured.
var ErrDisabled = errors.New("speech: not configured")

// LocalVoice is a voice installed on this computer (see internal/phonon).
type LocalVoice interface {
	Installed() bool
	// Speak returns the spoken text as WAV.
	Speak(ctx context.Context, text string) ([]byte, error)
}

// Service holds the speech endpoints from the config.
type Service struct {
	cfg    config.Config
	client *http.Client
	local  LocalVoice

	mu        sync.Mutex
	ttsOK     bool
	ttsReason string
	checkedAt time.Time
}

// New builds a Service. Only the configured speech hosts (and loopback) may
// be contacted.
func New(cfg config.Config) *Service {
	pol := egress.FromEnv(cfg.TTSURL, cfg.STTURL)
	return &Service{
		cfg:    cfg,
		client: pol.Client(&http.Client{Timeout: 60 * time.Second}),
	}
}

// UseLocal adds a local voice. Once the user installs it, it is used instead
// of the speech server. Call it before the service is in use.
func (s *Service) UseLocal(v LocalVoice) { s.local = v }

func (s *Service) localReady() bool { return s.local != nil && s.local.Installed() }

// TTSConfigured reports whether Actilo has a voice: an installed local voice
// or a text-to-speech URL.
func (s *Service) TTSConfigured() bool {
	return s != nil && (s.localReady() || s.cfg.TTSURL != "")
}

// STTConfigured reports whether a speech-to-text URL is set.
func (s *Service) STTConfigured() bool { return s != nil && s.cfg.STTURL != "" }

// Voice is the configured default voice.
func (s *Service) Voice() string { return s.cfg.TTSVoice }

// TTSStatus reports whether the speech server answers, checking at most
// every 20 seconds so the UI can ask on every load.
func (s *Service) TTSStatus(ctx context.Context) (ok bool, reason string) {
	if !s.TTSConfigured() {
		return false, "ACTILO_TTS_URL is not set"
	}
	if s.localReady() {
		return true, ""
	}
	s.mu.Lock()
	if time.Since(s.checkedAt) < 20*time.Second {
		ok, reason = s.ttsOK, s.ttsReason
		s.mu.Unlock()
		return ok, reason
	}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ok, reason = true, ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.TTSURL+"/models", nil)
	if err == nil {
		s.auth(req, s.cfg.TTSAPIKey)
		var res *http.Response
		res, err = s.client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			if res.StatusCode >= 400 {
				err = fmt.Errorf("HTTP %d", res.StatusCode)
			}
		}
	}
	if err != nil {
		ok, reason = false, "speech server at "+s.cfg.TTSURL+" did not answer ("+shortErr(err)+")"
	}
	s.mu.Lock()
	s.ttsOK, s.ttsReason, s.checkedAt = ok, reason, time.Now()
	s.mu.Unlock()
	return ok, reason
}

// Speak asks the server to read text aloud and returns the audio stream and
// its content type. The caller closes the stream. Secrets are masked first,
// so a key or card number on screen is never read out loud.
func (s *Service) Speak(ctx context.Context, text, voice string) (io.ReadCloser, string, error) {
	if !s.TTSConfigured() {
		return nil, "", ErrDisabled
	}
	text = PrepareText(text)
	if text == "" {
		return nil, "", errors.New("speech: nothing to say")
	}
	if s.localReady() {
		wav, err := s.local.Speak(ctx, text)
		if err != nil {
			return nil, "", fmt.Errorf("speech: %w", err)
		}
		return io.NopCloser(bytes.NewReader(wav)), "audio/wav", nil
	}
	if voice == "" {
		voice = s.cfg.TTSVoice
	}
	body, _ := json.Marshal(map[string]any{
		"model":           s.cfg.TTSModel,
		"input":           text,
		"voice":           voice,
		"response_format": "mp3",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.TTSURL+"/audio/speech", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	s.auth(req, s.cfg.TTSAPIKey)
	res, err := s.client.Do(req)
	if err != nil {
		s.markDown(err)
		return nil, "", fmt.Errorf("speech: %w", err)
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		return nil, "", fmt.Errorf("speech: %s", apiError(res))
	}
	ct := res.Header.Get("Content-Type")
	if ct == "" || strings.HasPrefix(ct, "application/octet-stream") {
		ct = "audio/mpeg"
	}
	return res.Body, ct, nil
}

// Transcribe sends one recorded sentence (WAV) and returns its text.
func (s *Service) Transcribe(ctx context.Context, wav []byte) (string, error) {
	if !s.STTConfigured() {
		return "", ErrDisabled
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", s.cfg.STTModel)
	_ = mw.WriteField("response_format", "json")
	if s.cfg.STTLang != "" {
		_ = mw.WriteField("language", s.cfg.STTLang)
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.STTURL+"/audio/transcriptions", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	s.auth(req, s.cfg.STTAPIKey)
	res, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("transcription: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "", fmt.Errorf("transcription: %s", apiError(res))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("transcription: unreadable answer: %w", err)
	}
	return strings.TrimSpace(out.Text), nil
}

// PrepareText turns a Actilo message into something worth hearing: secrets
// masked, markup and long ids removed, cut to MaxSpeakChars at a sentence end.
func PrepareText(text string) string {
	text = redact.String(text)
	repl := strings.NewReplacer("`", "", "**", "", "__", "", "#", "", "\r", " ", "\n", " ", "\t", " ")
	text = strings.Join(strings.Fields(repl.Replace(text)), " ")
	if len(text) <= MaxSpeakChars {
		return text
	}
	cut := text[:MaxSpeakChars]
	if i := strings.LastIndexAny(cut, ".!?"); i > MaxSpeakChars/3 {
		return cut[:i+1]
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + "…"
}

func (s *Service) auth(req *http.Request, key string) {
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

func (s *Service) markDown(err error) {
	s.mu.Lock()
	s.ttsOK, s.ttsReason, s.checkedAt = false, "speech server did not answer ("+shortErr(err)+")", time.Now()
	s.mu.Unlock()
}

// apiError reads an OpenAI-shaped error ({"error":{"message"}}) or the status.
func apiError(res *http.Response) string {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return fmt.Sprintf("HTTP %d: %s", res.StatusCode, e.Error.Message)
	}
	return fmt.Sprintf("HTTP %d", res.StatusCode)
}

func shortErr(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		msg = msg[i+2:]
	}
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return msg
}
