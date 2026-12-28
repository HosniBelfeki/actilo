package hud

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/live"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func liveTestServer(t *testing.T, turns [][]string) (*Server, *httptest.Server) {
	t.Helper()
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	cfg.ConfirmTimeout = 400 * time.Millisecond
	drv := driver.NewMockDriver()
	brain := provider.NewScriptedMockBrain(turns)
	srv := NewServer(cfg, drv, brain, agent.NewEngine(cfg, drv, brain))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func TestLiveRefusesOtherSitesAndASecondConversation(t *testing.T) {
	srv, ts := liveTestServer(t, nil)
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/live"
	if _, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {"https://evil.example"}}); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a website could listen to the microphone: %v", err)
	}
	srv.live = true
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var ev map[string]string
	if err := c.ReadJSON(&ev); err != nil || ev["type"] != live.EventEnded || !strings.Contains(ev["text"], "already open") {
		t.Fatalf("event = %v %v", ev, err)
	}
	if !srv.live {
		t.Fatal("the refused conversation closed the open one")
	}
}

func TestLiveStatusHasNoKey(t *testing.T) {
	srv, ts := liveTestServer(t, nil)
	srv.liveSet.Key = "vck_secret"
	resp, err := http.Get(ts.URL + "/api/speech")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Live map[string]any }
	raw := new(strings.Builder)
	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(&body); err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(raw).Encode(body)
	if body.Live["available"] != true || strings.Contains(raw.String(), "secret") {
		t.Fatalf("status = %s", raw)
	}
}

func TestLiveHostReportsWhatReallyHappened(t *testing.T) {
	srv, _ := liveTestServer(t, [][]string{{"click_element 6", "done Sent"}, {"done The message was not sent"}})
	news := make(chan string, 8)
	h := &liveHost{s: srv, tell: func(s string) { news <- s }}
	events, unsub := srv.engine.Subscribe()
	defer unsub()
	go h.follow(t.Context(), events)

	if got := h.ChangeTask("faster"); !strings.Contains(got, "No task") {
		t.Fatalf("change without a task: %q", got)
	}
	if got := h.RunTask("send the message"); !strings.Contains(got, "not done yet") {
		t.Fatalf("start: %q", got)
	}
	want := []string{"needs approval", "was not sent"}
	for _, w := range want {
		select {
		case n := <-news:
			if !strings.Contains(n, w) {
				t.Fatalf("news %q, want %q", n, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no news about %q", w)
		}
	}
	if h.TaskRunning() {
		t.Fatal("the task is still marked as running")
	}
	if srv.drv.(*driver.MockDriver).StateSnapshot()["mail_sent"] == true {
		t.Fatal("a voice task was approved without a click")
	}
}
