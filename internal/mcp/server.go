// Package mcp implements a Model Context Protocol (MCP) JSON-RPC 2.0 stdio
// server so AI coding agents (Claude Code, Cursor, Codex, Antigravity) can
// inspect and control any Actilo desktop or Docker sandbox directly.
package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/decide"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/gate"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/safety"
	"github.com/HosniBelfeki/actilo/internal/screen"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// Server serves MCP JSON-RPC 2.0 requests over line-delimited stdio.
type Server struct {
	cfg       config.Config
	drv       driver.DesktopDriver
	engine    *agent.Engine
	policy    safety.Policy
	processor screen.Processor
}

// NewServer constructs an MCP stdio server backed by driver + engine.
func NewServer(cfg config.Config, drv driver.DesktopDriver, engine *agent.Engine) *Server {
	return &Server{
		cfg:       cfg,
		drv:       drv,
		engine:    engine,
		policy:    safety.DefaultPolicy(cfg.ConfirmAllActions),
		processor: screen.NewProcessor(cfg.CaptureMaxWidth, cfg.JPEGQuality, cfg.GridOverlay),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads JSON-RPC requests from in and writes responses to out until EOF or ctx cancel.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		// Notifications have no ID and expect no response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := s.handle(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handle(ctx context.Context, req rpcRequest) rpcResponse {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}

	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "actilo-mcp",
				"version": "1.0.0",
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolSchemas()}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			return resp
		}
		res, err := s.callTool(ctx, params.Name, params.Arguments)
		if err != nil {
			resp.Result = map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			}
			return resp
		}
		resp.Result = res
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

func (s *Server) callTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	switch name {
	case "desktop_snapshot":
		img, err := s.drv.Capture(ctx)
		if err != nil {
			return nil, err
		}
		frame, err := s.processor.Process(img)
		if err != nil {
			return nil, err
		}
		dctx, _ := s.drv.Context(ctx)
		elems, _ := s.drv.Elements(ctx, s.cfg.RedactPasswords)
		metaJSON, _ := json.MarshalIndent(map[string]any{
			"context":  dctx,
			"elements": elems,
		}, "", "  ")
		return map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(metaJSON)},
				{"type": "image", "data": base64.StdEncoding.EncodeToString(frame.JPEG), "mimeType": "image/jpeg"},
			},
		}, nil

	case "desktop_elements":
		elems, err := s.drv.Elements(ctx, s.cfg.RedactPasswords)
		if err != nil {
			return nil, err
		}
		b, _ := json.MarshalIndent(elems, "", "  ")
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(b)}},
		}, nil

	case "desktop_act":
		commandsStr, _ := args["commands"].(string)
		if strings.TrimSpace(commandsStr) == "" {
			return nil, fmt.Errorf("commands string is required")
		}
		cmds, err := dsl.ParseBatch(commandsStr)
		if err != nil {
			return nil, err
		}
		dctx, _ := s.drv.Context(ctx)
		elems, _ := s.drv.Elements(ctx, s.cfg.RedactPasswords)
		mode := modes.Drive
		var decider decide.Decider = decide.NewLocal()
		if s.engine != nil {
			mode = s.engine.Mode()
			decider = s.engine.Decider()
		}
		executed := make([]string, 0, len(cmds))
		var previewed []string
		for _, cmd := range cmds {
			dec := gate.Check(ctx, s.policy, decider, cmd, elems)
			if dec.Blocked {
				return nil, fmt.Errorf("safety gate blocked %q (%s): %s", cmd.Raw, dec.RuleID, dec.Reason)
			}
			if mutatesDesktop(cmd.Kind) && !mode.Acts() {
				if mode == modes.Guide {
					return nil, fmt.Errorf("guide mode never acts; %q was refused", cmd.Raw)
				}
				note := "would run"
				if dec.NeedsConfirm {
					note = "would ask first: " + dec.Reason
				}
				previewed = append(previewed, fmt.Sprintf("%s  (%s)", cmd.Raw, note))
				continue
			}
			if dec.NeedsConfirm {
				return nil, fmt.Errorf("safety gate triggered on %q (%s): %s", cmd.Raw, dec.RuleID, dec.Reason)
			}
			if err := s.execDirect(ctx, cmd, elems, dctx); err != nil {
				return nil, err
			}
			executed = append(executed, cmd.Raw)
		}
		text := "Executed:\n" + strings.Join(executed, "\n")
		if len(previewed) > 0 {
			text += "\nDry run, not executed:\n" + strings.Join(previewed, "\n")
		}
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}, nil

	case "desktop_annotate":
		line, _ := args["command"].(string)
		cmd, err := dsl.ParseLine(line)
		if err != nil {
			return nil, err
		}
		switch cmd.Kind {
		case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel, dsl.CmdClear:
			if cmd.Kind == dsl.CmdClear {
				err = s.drv.ClearOverlays(ctx, cmd.OverlayID)
			} else {
				err = s.drv.AddOverlay(ctx, driver.OverlayShape{
					ID:     cmd.OverlayID,
					Kind:   string(cmd.Kind),
					X:      cmd.X,
					Y:      cmd.Y,
					X2:     cmd.X2,
					Y2:     cmd.Y2,
					Radius: cmd.Radius,
					Color:  cmd.Color,
					Text:   cmd.Text,
				})
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"content": []map[string]any{{"type": "text", "text": "Overlay updated: " + cmd.Raw}},
			}, nil
		default:
			return nil, fmt.Errorf("desktop_annotate only accepts point/rect/circle/arrow/label/clear, got %s", cmd.Kind)
		}

	case "desktop_task":
		goal, _ := args["goal"].(string)
		if strings.TrimSpace(goal) == "" {
			return nil, fmt.Errorf("goal is required")
		}
		if s.engine == nil {
			return nil, fmt.Errorf("agent engine not initialized")
		}
		res, err := s.engine.Run(ctx, goal)
		if err != nil {
			return nil, err
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(b)}},
		}, nil

	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

// mutatesDesktop reports whether a command sends input to the desktop.
func mutatesDesktop(k dsl.Kind) bool {
	switch k {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick, dsl.CmdClickElement, dsl.CmdMove,
		dsl.CmdDrag, dsl.CmdScroll, dsl.CmdType, dsl.CmdPress, dsl.CmdHold, dsl.CmdOpen, dsl.CmdURL:
		return true
	}
	return false
}

func (s *Server) execDirect(ctx context.Context, cmd dsl.Command, elems []driver.Element, dctx driver.DesktopContext) error {
	w, h := dctx.ScreenWidth, dctx.ScreenHeight
	if w <= 0 {
		w, h = 1280, 720
	}
	switch cmd.Kind {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick:
		px, py := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		return s.drv.Click(ctx, px, py, cmd.Button, cmd.Count)
	case dsl.CmdClickElement:
		for _, el := range elems {
			if el.ID == cmd.ElementID {
				px, py := screen.MapNormalized(el.X, el.Y, w, h)
				return s.drv.Click(ctx, px, py, "left", 1)
			}
		}
		return fmt.Errorf("element %d not found", cmd.ElementID)
	case dsl.CmdMove:
		px, py := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		return s.drv.MoveMouse(ctx, px, py, cmd.Speed)
	case dsl.CmdDrag:
		x1, y1 := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		x2, y2 := screen.MapNormalized(cmd.X2, cmd.Y2, w, h)
		return s.drv.Drag(ctx, x1, y1, x2, y2, cmd.Button)
	case dsl.CmdScroll:
		px, py := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		return s.drv.Scroll(ctx, px, py, cmd.Direction, cmd.Count)
	case dsl.CmdType:
		return s.drv.TypeText(ctx, cmd.Text)
	case dsl.CmdPress:
		return s.drv.PressKey(ctx, cmd.Keys, cmd.Count)
	case dsl.CmdOpen:
		return s.drv.OpenApp(ctx, cmd.Text)
	case dsl.CmdURL:
		return s.drv.OpenURL(ctx, cmd.Text)
	default:
		return nil
	}
}

func toolSchemas() []map[string]any {
	return []map[string]any{
		{
			"name":        "desktop_snapshot",
			"description": "Capture the current desktop screenshot (with 0..1000 grid), active window context, and accessibility elements.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "desktop_elements",
			"description": "List interactive UI controls (buttons, inputs, links) on the foreground window with password fields redacted.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "desktop_act",
			"description": "Execute one or more Actilo DSL commands (click, click_element, type, press, scroll, drag, open, url) gated by Actilo's safety policy.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"commands": map[string]any{"type": "string", "description": "Newline-separated Actilo DSL commands"},
				},
				"required": []string{"commands"},
			},
		},
		{
			"name":        "desktop_annotate",
			"description": "Draw non-destructive visual guides (point, rect, circle, arrow, label, clear) on the live HUD overlay.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string", "description": "Single overlay DSL line, e.g. 'point 250,400 #38bdf8 : Click here'"},
				},
				"required": []string{"command"},
			},
		},
		{
			"name":        "desktop_task",
			"description": "Run a full autonomous multimodal computer-use goal on the desktop.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal": map[string]any{"type": "string", "description": "Natural language task description"},
				},
				"required": []string{"goal"},
			},
		},
	}
}
