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
