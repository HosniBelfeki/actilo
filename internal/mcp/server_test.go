package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestMCPInitializeListAndTools(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := agent.NewEngine(cfg, drv, brain)
	srv := NewServer(cfg, drv, eng)

	requests := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"desktop_act","arguments":{"commands":"click_element 1"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"desktop_act","arguments":{"commands":"url file:///etc/passwd"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(requests), &out); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d: %s", len(lines), out.String())
	}

	if drv.StateSnapshot()["chart_type"] != "bar" {
		t.Fatalf("expected desktop_act to switch chart_type=bar")
	}

	var blockedResp rpcResponse
	if err := json.Unmarshal([]byte(lines[3]), &blockedResp); err != nil {
		t.Fatalf("unmarshal resp 4: %v", err)
	}
	resMap := blockedResp.Result.(map[string]any)
	if resMap["isError"] != true {
		t.Fatalf("expected safety block isError=true for file:// URL, got %+v", resMap)
	}
}

type labelledDriver struct {
	*driver.MockDriver
	label string
}

func (d labelledDriver) Elements(context.Context, bool) ([]driver.Element, error) {
	return []driver.Element{{ID: 1, Role: "Button", Label: d.label, X: 500, Y: 500, Width: 100, Height: 40}}, nil
}

func TestDesktopActUsesTheFullGate(t *testing.T) {
	for _, tc := range []struct {
		label, command string
		refused        bool
	}{
		{"Envoyer", "click_element 1", true},
		{"Payment - Pay now", "click_element 1", true},
		{"Send", "click 500,500", true},
		{"Bar chart", "click 500,500", false},
	} {
		cfg := config.Default()
		drv := labelledDriver{driver.NewMockDriver(), tc.label}
		srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
		_, err := srv.callTool(context.Background(), "desktop_act", map[string]any{"commands": tc.command})
		if refused := err != nil && strings.Contains(err.Error(), "safety gate"); refused != tc.refused {
			t.Errorf("%s on %q: refused = %v (err %v), want %v", tc.command, tc.label, refused, err, tc.refused)
		}
	}
}
