package update

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func checker(t *testing.T, current string, h http.HandlerFunc) *Checker {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Checker{current: current, file: filepath.Join(t.TempDir(), "update.json"), url: srv.URL, client: &http.Client{Timeout: time.Second}}
}

func TestAsksOnceADay(t *testing.T) {
	asked := 0
	c := checker(t, "0.5.0", func(w http.ResponseWriter, _ *http.Request) {
		asked++
		_, _ = io.WriteString(w, `{"tag_name":"v0.10.0"}`)
	})
	for range 3 {
		if v := c.Newer(context.Background()); v != "0.10.0" {
			t.Fatalf("got %q", v)
		}
	}
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
}

func TestQuietWithoutAnAnswer(t *testing.T) {
	asked := 0
	c := checker(t, "0.5.0", func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(http.StatusForbidden)
	})
	if v := c.Newer(context.Background()) + c.Newer(context.Background()); v != "" || asked != 1 {
		t.Fatalf("got %q after %d requests", v, asked)
	}
	var off *Checker
	if off.Newer(context.Background()) != "" {
		t.Fatal("a checker that is off answered")
	}
}

func TestTurnedOff(t *testing.T) {
	t.Setenv("ACTILO_UPDATE_CHECK", "off")
	if New("0.5.0", t.TempDir()) != nil {
		t.Fatal("still on")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.9.9", true},
		{"0.5.0", "0.5.0", false}, {"0.4.0", "0.5.0", false}, {"0.6.0-rc1", "0.5.0", false},
		{"0.6.0", "0.0.0-dev", false}, {"<b>", "0.5.0", false}, {"", "0.5.0", false},
	} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%q, %q) = %v", c.a, c.b, !c.want)
		}
	}
}
