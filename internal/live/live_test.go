package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// gateway plays the voice service: script gets the connection after the
// session was set up, and every client message arrives on got.
type gateway struct {
	*httptest.Server
	got   chan map[string]any
	auth  chan string
	dials int
	mu    sync.Mutex
}

func newGateway(t *testing.T, script func(n int, c *websocket.Conn)) *gateway {
	t.Helper()
	g := &gateway{got: make(chan map[string]any, 500), auth: make(chan string, 10)}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ai-model-id") != "google/gemini-live-1" {
			t.Errorf("model = %q", r.URL.RawQuery)
		}
		g.auth <- r.Header.Get("Authorization")
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		g.mu.Lock()
		g.dials++
		n := g.dials
		g.mu.Unlock()
		var first map[string]any
		if c.ReadJSON(&first) != nil {
			return
		}
		g.got <- first
		_ = c.WriteJSON(map[string]any{"type": "session-created"})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				var m map[string]any
				if c.ReadJSON(&m) != nil {
					return
				}
				g.got <- m
			}
		}()
		script(n, c)
		if n == 1 && t.Name() == "TestReconnectKeepsTheThread" {
			return
		}
		<-done
	}))
	t.Cleanup(g.Close)
	return g
}

// next returns the next client message of a type.
func (g *gateway) next(t *testing.T, kind string) map[string]any {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case m := <-g.got:
			if m["type"] == kind {
				return m
			}
		case <-timeout:
			t.Fatalf("no %s message", kind)
		}
	}
}

type fakeHost struct {
	mu      sync.Mutex
	calls   []string
	running bool
}

func (h *fakeHost) add(s string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, s)
	return "ok " + s
}
func (h *fakeHost) RunTask(s string) string                { return h.add("run:" + s) }
func (h *fakeHost) ChangeTask(s string) string             { return h.add("change:" + s) }
func (h *fakeHost) StopTask() string                       { return h.add("stop") }
func (h *fakeHost) TaskStatus() string                     { return h.add("status") }
func (h *fakeHost) TaskRunning() bool                      { h.mu.Lock(); defer h.mu.Unlock(); return h.running }
func (h *fakeHost) Screen(context.Context) ([]byte, error) { return []byte("jpeg"), nil }

type fakeClient struct {
	events chan [2]string
	audio  chan []byte
}

func newClient() *fakeClient {
	return &fakeClient{events: make(chan [2]string, 50), audio: make(chan []byte, 50)}
}
func (c *fakeClient) Audio(p []byte)         { c.audio <- p }
func (c *fakeClient) Event(kind, txt string) { c.events <- [2]string{kind, txt} }
func (c *fakeClient) want(t *testing.T, kind, text string) {
	t.Helper()
	select {
	case e := <-c.events:
		if e[0] != kind || (text != "" && e[1] != text) {
			t.Fatalf("event %v, want %s %q", e, kind, text)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("no %s event", kind)
	}
}

func tone(ms int, level float64) []byte {
	pcm := make([]byte, InputRate*ms/1000*2)
	for i := 0; i < len(pcm)/2; i++ {
		v := int16(level * 32767 * math.Sin(float64(i)/5))
		pcm[2*i], pcm[2*i+1] = byte(v), byte(uint16(v)>>8)
	}
	return pcm
}

func start(t *testing.T, g *gateway, host Host, client Client, edit func(*Settings)) (*Session, chan error) {
	t.Helper()
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Minute}
	if edit != nil {
		edit(&set)
	}
	s := New(set, host, client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errs := make(chan error, 1)
	go func() { errs <- s.Run(ctx) }()
	return s, errs
}

func TestConversationRunsTasks(t *testing.T) {
	g := newGateway(t, func(_ int, c *websocket.Conn) {
		_ = c.WriteJSON(map[string]any{"type": "input-transcription-completed", "transcript": " sort my files "})
		_ = c.WriteJSON(map[string]any{"type": "function-call-arguments-done", "callId": "c1", "name": "run_task", "arguments": `{"task":"Sort the files"}`})
		_ = c.WriteJSON(map[string]any{"type": "function-call-arguments-done", "callId": "c2", "name": "approve", "arguments": `{}`})
		_ = c.WriteJSON(map[string]any{"type": "audio-transcript-delta", "delta": "On it."})
		_ = c.WriteJSON(map[string]any{"type": "audio-delta", "delta": base64.StdEncoding.EncodeToString([]byte{1, 2})})
		_ = c.WriteJSON(map[string]any{"type": "response-done"})
		_ = c.WriteJSON(map[string]any{"type": "speech-started"})
	})
	host, client := &fakeHost{}, newClient()
	start(t, g, host, client, nil)

	if got := <-g.auth; got != "Bearer k" {
		t.Fatalf("auth = %q", got)
	}
	setup, _ := json.Marshal(g.next(t, "session-update"))
	for _, want := range []string{"run_task", "stop_task", `"rate":16000`, "Tunisian Derja"} {
		if !strings.Contains(string(setup), want) {
			t.Errorf("setup has no %s", want)
		}
	}
	if strings.Contains(string(setup), `"name":"approve`) {
		t.Error("the voice was given a way to approve")
	}
	client.want(t, EventReady, "google/gemini-live-1")
	client.want(t, EventYou, "sort my files")
	client.want(t, EventActilo, "On it.")
	client.want(t, EventTurnEnd, "On it.")
	client.want(t, EventInterrupted, "")
	if p := <-client.audio; len(p) != 2 {
		t.Fatalf("audio = %v", p)
	}
	item := g.next(t, "conversation-item-create")["item"].(map[string]any)
	if item["callId"] != "c1" || !strings.Contains(item["output"].(string), "ok run:Sort the files") {
		t.Fatalf("result = %v", item)
	}
	item = g.next(t, "conversation-item-create")["item"].(map[string]any)
	if !strings.Contains(item["output"].(string), "Nothing was done") {
		t.Fatalf("an unknown tool was accepted: %v", item)
	}
	if len(host.calls) != 1 {
		t.Fatalf("calls = %v", host.calls)
	}
}

func TestScreenIsSentOnlyWhileSpeaking(t *testing.T) {
	g := newGateway(t, func(int, *websocket.Conn) {})
	s, _ := start(t, g, &fakeHost{}, newClient(), nil)
	for i := 0; i < 5; i++ {
		s.Hear(tone(100, 0.001)) // a quiet room
	}
	for i := 0; i < 5; i++ {
		if m := g.next(t, "input-audio-append"); m["audio"] == "" {
			t.Fatal("empty audio")
		}
	}
	// A busy computer may connect again meanwhile. Only a picture is wrong here.
	for silence := time.After(300 * time.Millisecond); silence != nil; {
		select {
		case m := <-g.got:
			if m["type"] == "input-video-append" {
				t.Fatal("a picture was sent in silence")
			}
		case <-silence:
			silence = nil
		}
	}
	for i := 0; i < 5; i++ {
		s.Hear(tone(100, 0.3))
	}
	if f := g.next(t, "input-video-append"); f["frame"] != base64.StdEncoding.EncodeToString([]byte("jpeg")) {
		t.Fatalf("frame = %v", f)
	}
	time.Sleep(200 * time.Millisecond)
	for len(g.got) > 0 {
		if m := <-g.got; m["type"] == "input-video-append" {
			t.Fatal("a second picture was sent at once")
		}
	}
}

func TestNewsWaitsForAPause(t *testing.T) {
	g := newGateway(t, func(int, *websocket.Conn) {})
	s, _ := start(t, g, &fakeHost{}, newClient(), nil)
	s.Hear(tone(100, 0.3))
	g.next(t, "input-audio-append")
	said := time.Now()
	s.Tell("The task ended.")
	item := g.next(t, "conversation-item-create")["item"].(map[string]any)
	if since := time.Since(said); since < quietBefore-50*time.Millisecond {
		t.Fatalf("spoke over the person after %v", since)
	}
	if item["text"] != "ACTILO_EVENT: The task ended." {
		t.Fatalf("news = %v", item)
	}
	g.next(t, "response-create")
}

func TestNewsIsToldAgainWhenTheServiceHangs(t *testing.T) {
	g := newGateway(t, func(n int, c *websocket.Conn) {
		if n == 2 {
			time.Sleep(250 * time.Millisecond) // 2 s on the fast clock
			_ = c.WriteJSON(map[string]any{"type": "audio-transcript-delta", "delta": "It is done."})
			_ = c.WriteJSON(map[string]any{"type": "response-done"})
		}
	})
	client := newClient()
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Hour}
	s := New(set, &fakeHost{}, client)
	began := time.Now()
	s.now = func() time.Time { return began.Add(8 * time.Since(began)) } // eight times faster
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	s.Tell("The task ended.")
	for i := 0; i < 2; i++ { // the first is never answered
		if item := g.next(t, "conversation-item-create")["item"].(map[string]any); item["text"] != "ACTILO_EVENT: The task ended." {
			t.Fatalf("news %d = %v", i, item)
		}
	}
	client.want(t, EventReady, "")
	client.want(t, EventReady, "")
	client.want(t, EventActilo, "It is done.")
	client.want(t, EventTurnEnd, "It is done.")
	time.Sleep(1200 * time.Millisecond)
	for len(g.got) > 0 {
		if m := <-g.got; m["type"] == "conversation-item-create" {
			t.Fatal("the news was told a third time")
		}
	}
}

func TestStartedTaskIsNotForgottenWhenTheServiceHangs(t *testing.T) {
	g := newGateway(t, func(n int, c *websocket.Conn) {
		if n == 1 {
			_ = c.WriteJSON(map[string]any{"type": "function-call-arguments-done", "callId": "c1", "name": "run_task", "arguments": `{"task":"Sort"}`})
		}
	})
	host := &fakeHost{}
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Hour}
	s := New(set, host, newClient())
	began := time.Now()
	s.now = func() time.Time { return began.Add(8 * time.Since(began)) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	g.next(t, "conversation-item-create") // the tool result, never answered
	text, _ := g.next(t, "conversation-item-create")["item"].(map[string]any)["text"].(string)
	if !strings.Contains(text, "run_task") || !strings.Contains(text, "Do not call it again") {
		t.Fatalf("the new connection was told %q", text)
	}
	if len(host.calls) != 1 {
		t.Fatalf("the task ran %d times", len(host.calls))
	}
}

func TestNewsHeardOnceWhenTheEndIsNotAnnounced(t *testing.T) {
	g := newGateway(t, func(_ int, c *websocket.Conn) {
		time.Sleep(250 * time.Millisecond)
		_ = c.WriteJSON(map[string]any{"type": "audio-transcript-delta", "delta": "Your files are sorted."})
	})
	client := newClient()
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Hour}
	s := New(set, &fakeHost{}, client)
	began := time.Now()
	s.now = func() time.Time { return began.Add(8 * time.Since(began)) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	s.Tell("The task ended.")
	client.want(t, EventReady, "")
	client.want(t, EventActilo, "Your files are sorted.")
	client.want(t, EventTurnEnd, "Your files are sorted.")
	select {
	case e := <-client.events:
		t.Fatalf("the conversation did not stay quiet: %v", e)
	case <-time.After(1500 * time.Millisecond):
	}
}

func TestSentenceIsReplayedAfterAHang(t *testing.T) {
	g := newGateway(t, func(int, *websocket.Conn) {})
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Hour}
	client := newClient()
	s := New(set, &fakeHost{}, client)
	began := time.Now()
	s.now = func() time.Time { return began.Add(8 * time.Since(began)) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	g.next(t, "session-update")
	client.want(t, EventReady, "")
	s.Hear(tone(200, 0.3)) // a cough
	select {
	case <-client.events:
		t.Fatal("a short noise renewed the connection")
	case <-time.After(1200 * time.Millisecond):
	}
	words := tone(1100, 0.3)
	s.Hear(words)
	g.next(t, "input-audio-append")
	g.next(t, "input-audio-append")
	g.next(t, "session-update") // the service never reacted, so it is dialled again
	again := g.next(t, "input-audio-append")
	if len(again["audio"].(string)) < len(base64.StdEncoding.EncodeToString(words)) {
		again = g.next(t, "input-audio-append") // the piece before the sentence comes first
	}
	if again["audio"] != base64.StdEncoding.EncodeToString(words) {
		t.Fatal("what the person said was lost")
	}
	client.want(t, EventReady, "")
	select {
	case <-client.events:
		t.Fatal("the connection was renewed again for the same sentence")
	case <-time.After(1200 * time.Millisecond):
	}
}

func TestReconnectKeepsTheThread(t *testing.T) {
	g := newGateway(t, func(n int, c *websocket.Conn) {
		if n == 1 {
			_ = c.WriteJSON(map[string]any{"type": "input-transcription-completed", "transcript": "my name is on the invoice"})
			time.Sleep(50 * time.Millisecond)
		}
	})
	set := Settings{URL: "ws" + strings.TrimPrefix(g.URL, "http"), Key: "k", Model: "google/gemini-live-1", IdleTimeout: time.Hour}
	s := New(set, &fakeHost{}, newClient())
	// The first connection looks 30 seconds long.
	var mu sync.Mutex
	at := time.Now()
	s.now = func() time.Time { mu.Lock(); defer mu.Unlock(); at = at.Add(30 * time.Second); return at }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	g.next(t, "session-update")
	again, _ := json.Marshal(g.next(t, "session-update"))
	if !strings.Contains(string(again), "my name is on the invoice") {
		t.Fatal("the new connection does not know what was said")
	}
}

func TestQuietConversationEnds(t *testing.T) {
	g := newGateway(t, func(int, *websocket.Conn) {})
	_, errs := start(t, g, &fakeHost{}, newClient(), func(s *Settings) { s.IdleTimeout = 300 * time.Millisecond })
	select {
	case err := <-errs:
		if err == nil || !strings.Contains(err.Error(), "nobody spoke") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a quiet conversation stayed open")
	}
}

func TestErrorsNeverShowTheKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer srv.Close()
	set := Settings{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Key: "vck_secret", Model: "google/gemini-live-1"}
	err := New(set, &fakeHost{}, newClient()).Run(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "refused the key") {
		t.Fatalf("err = %v", err)
	}
	set.URL = "wss://evil.example/x"
	if err := New(set, &fakeHost{}, newClient()).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "egress blocked") {
		t.Fatalf("another host was dialled: %v", err)
	}
}

func TestKeyOfAnotherVendorIsNotUsed(t *testing.T) {
	for _, n := range []string{"AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY"} {
		t.Setenv(n, "")
	}
	t.Setenv("ACTILO_API_KEY", "openai-key")
	cfg := config.Default()
	cfg.Provider, cfg.APIKey = config.ProviderOpenAI, "openai-key"
	set := FromConfig(cfg)
	if ok, why := set.Available(); ok || set.Key != "" || why == "" {
		t.Fatalf("settings = %v %q", ok, why)
	}
	t.Setenv("AI_GATEWAY_API_KEY", "gw")
	if set = FromConfig(cfg); set.Key != "gw" {
		t.Fatal("the gateway key was not found")
	}
	cfg.LiveModel = ""
	if ok, _ := FromConfig(cfg).Available(); ok {
		t.Fatal("live voice is on without a model")
	}
}
