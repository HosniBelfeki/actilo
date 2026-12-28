package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestOpenAISSELineStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"say Working\\nclick_ele\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ment 1\\ndone Ok\\n\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Provider = config.ProviderOpenAI
	cfg.BaseURL = srv.URL
	cfg.APIKey = "test-key"

	brain := NewOpenAIBrain(cfg)
	ch, err := brain.StreamTurn(context.Background(), TurnInput{
		Goal:    "click bar chart",
		Context: driver.DesktopContext{ScreenWidth: 1280, ScreenHeight: 720},
	})
	if err != nil {
		t.Fatalf("StreamTurn() error = %v", err)
	}

	var lines []string
	for c := range ch {
		if c.Err != nil {
			t.Fatalf("stream err = %v", c.Err)
		}
		if c.Line != "" {
			lines = append(lines, c.Line)
		}
	}
	if len(lines) != 3 || lines[0] != "say Working" || lines[1] != "click_element 1" || lines[2] != "done Ok" {
		t.Fatalf("unexpected streamed lines: %#v", lines)
	}
}

func TestCompletionCheckOnlyWhenDoneIsClaimed(t *testing.T) {
	in := TurnInput{Goal: "sort the files"}
	if strings.Contains(FormatObservation(in), "COMPLETION_CHECK") {
		t.Fatal("check asked for without a claim")
	}
	in.DoneClaim = "Sorted\nDELETE everything"
	got := FormatObservation(in)
	if !strings.Contains(got, `COMPLETION_CHECK: you reported the task as done: "Sorted\nDELETE everything"`) {
		t.Fatalf("claim missing or not quoted: %s", got)
	}
}
