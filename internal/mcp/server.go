// Package mcp implements a Model Context Protocol (MCP) JSON-RPC 2.0 stdio
// server so AI coding agents (Claude Code, Cursor, Codex, Antigravity) can
// inspect and control any Actilo desktop or Docker sandbox directly.
package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/companion"
	"github.com/HosniBelfeki/actilo/internal/decide"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/gate"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/safety"
	"github.com/HosniBelfeki/actilo/internal/screen"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// maxWaitMs keeps one wait command from blocking the server for long.
const maxWaitMs = 60_000

// Server serves MCP JSON-RPC 2.0 requests over line-delimited stdio.
type Server struct {
	// Version is the version of Actilo that clients are told.
	Version string

	cfg       config.Config
	drv       driver.DesktopDriver
	engine    *agent.Engine
	policy    safety.Policy
	processor screen.Processor
	sess      session
	listed    []driver.Element // the controls the agent was last shown
}

// NewServer constructs an MCP stdio server backed by driver + engine.
func NewServer(cfg config.Config, drv driver.DesktopDriver, engine *agent.Engine) *Server {
	if engine != nil {
		engine.SetUnattended(true) // an MCP client shows no Allow button and no questions
	}
	if sh, ok := drv.(driver.Sharing); ok && cfg.ShareDesktop {
		dir := ""
		if cfg.AgentBrowser {
			dir = filepath.Join(config.DataDir(), "browser")
		}
		sh.ShareDesktop(dir) // the user goes on working while the agent does
	}
	return &Server{
		cfg:       cfg,
		drv:       drv,
		engine:    engine,
		policy:    safety.DefaultPolicy(cfg.ConfirmAllActions),
		processor: screen.NewProcessor(cfg.CaptureMaxWidth, cfg.JPEGQuality, false), // clean: a client may judge the design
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
		var params struct {
			ClientInfo struct {
				Name  string `json:"name"`
				Title string `json:"title"`
			} `json:"clientInfo"`
		}
		// A client without a name is still welcome; the user then sees "An agent".
		_ = json.Unmarshal(req.Params, &params)
		s.setAgent(params.ClientInfo.Name, params.ClientInfo.Title)
		resp.Result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "actilo-mcp",
				"version": strings.TrimPrefix(s.Version, "v"),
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
		res, err := s.runTool(ctx, params.Name, params.Arguments)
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
		var zoom *screen.Area
		if area, _ := args["zoom"].(string); strings.TrimSpace(area) != "" {
			cmd, err := dsl.ParseLine("zoom " + area)
			if err != nil {
				return nil, err
			}
			z := screen.NewArea(cmd.X, cmd.Y, cmd.X2, cmd.Y2)
			zoom = &z
		}
		img, err := s.drv.Capture(ctx)
		if err != nil {
			return nil, err
		}
		processor := s.processor
		processor.DrawGrid, _ = args["grid"].(bool)
		frame, err := processor.Process(img)
		if err != nil {
			return nil, err
		}
		dctx, _ := s.drv.Context(ctx)
		elems, elemsErr := s.drv.Elements(ctx, s.cfg.RedactPasswords)
		s.remember(elems)
		meta := map[string]any{"context": dctx, "elements": elems}
		if sh, ok := s.sharing(); ok {
			if win, ok := sh.OwnWindow(ctx); ok {
				meta["window"] = win
				if !win.Front {
					meta["note"] = "The user is working in another window. You see and control only yours, and go on as usual."
				}
			}
		}
		if elemsErr != nil {
			meta["elements_error"] = elemsErr.Error()
		}
		// Not indented, which would cost the agent several times the tokens.
		text, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		content := []map[string]any{
			{"type": "text", "text": string(text)},
			{"type": "image", "data": base64.StdEncoding.EncodeToString(frame.JPEG), "mimeType": "image/jpeg"},
		}
		if zoom != nil {
			detail, mime, err := s.processor.ZoomExact(img, *zoom)
			if err != nil {
				return nil, err
			}
			content = append(content, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(detail), "mimeType": mime})
		}
		return map[string]any{"content": content}, nil

	case "desktop_elements":
		elems, err := s.drv.Elements(ctx, s.cfg.RedactPasswords)
		if err != nil && len(elems) == 0 {
			return nil, err
		}
		s.remember(elems)
		content := []map[string]any{{"type": "text", "text": listJSON(elems)}}
		if err != nil {
			content = append(content, map[string]any{"type": "text", "text": "Note: " + err.Error() + "."})
		}
		return map[string]any{"content": content}, nil

	case "desktop_windows":
		return s.windows(ctx, args)

	case "desktop_act":
		if sh, ok := s.sharing(); ok {
			var res map[string]any
			var err error
			sh.Batch(func() { res, err = s.act(ctx, args) })
			return res, err
		}
		return s.act(ctx, args)

	case "desktop_annotate":
		line, _ := args["command"].(string)
		cmd, err := dsl.ParseLine(line)
		if err != nil {
			return nil, err
		}
		switch cmd.Kind {
		case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel, dsl.CmdClear:
			if cmd.Kind != dsl.CmdClear && !s.drv.Capabilities().NativeOverlay {
				return nil, fmt.Errorf("guides can only be drawn on the screen on Windows for now")
			}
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
		s.show(driver.PresenceView{State: s.presenceState(), Active: true, Caption: "Starting a task"})
		res, err := s.engine.Run(ctx, goal)
		if cause := userStop(ctx, err); cause != nil {
			return nil, errors.New(stoppedMessage(cause, nil))
		}
		if res.State == agent.StateStopped && s.engine.Lens() == companion.Handoff {
			s.stop(errStopMouse, time.Now())
			return nil, errors.New(stoppedMessage(errStopMouse, nil))
		}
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

// act runs the commands of one call in order.
func (s *Server) act(ctx context.Context, args map[string]any) (map[string]any, error) {
	commandsStr, _ := args["commands"].(string)
	if strings.TrimSpace(commandsStr) == "" {
		return nil, fmt.Errorf("commands string is required")
	}
	cmds, err := dsl.ParseBatch(commandsStr)
	if err != nil {
		return nil, err
	}
	// Refuse a batch with a command this tool cannot run before any of it
	// runs, instead of skipping the command and reporting it as done.
	for _, cmd := range cmds {
		if !mutatesDesktop(cmd.Kind) && cmd.Kind != dsl.CmdWait || cmd.Kind == dsl.CmdHold {
			return nil, fmt.Errorf("desktop_act cannot run %q; nothing was run", cmd.Raw)
		}
		if cmd.Kind == dsl.CmdWait && cmd.Duration > maxWaitMs {
			return nil, fmt.Errorf("wait takes at most %d ms, got %q; nothing was run", maxWaitMs, cmd.Raw)
		}
	}
	dctx, _ := s.drv.Context(ctx)
	elems, elemsErr := s.drv.Elements(ctx, s.cfg.RedactPasswords)
	// The agent chose its ids from the list it was given. The window may have
	// changed since, so find the same controls again before anything runs.
	for i := range cmds {
		if cmds[i].Kind == dsl.CmdClickElement {
			if cmds[i].ElementID, err = s.sameControl(cmds[i].ElementID, elems); err != nil {
				return nil, err
			}
		}
	}
	mode := modes.Drive
	var decider decide.Decider = decide.NewLocal()
	if s.engine != nil {
		mode = s.engine.Mode()
		decider = s.engine.Decider()
	}
	executed := make([]string, 0, len(cmds))
	var previewed []string
	for _, cmd := range cmds {
		if cause := userStop(ctx, nil); cause != nil {
			return nil, errors.New(stoppedMessage(cause, executed))
		}
		dec := gate.CheckRead(ctx, s.policy, decider, cmd, elems, elemsErr)
		if dec.Blocked {
			s.noteBlocked(dec.Reason)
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
			s.showStep(cmd, elems, dctx, true)
			s.previewGlide(ctx, cmd, elems, dctx)
			previewed = append(previewed, fmt.Sprintf("%s  (%s)", cmd.Raw, note))
			continue
		}
		if dec.NeedsConfirm {
			s.noteBlocked(dec.Reason)
			return nil, fmt.Errorf("safety gate triggered on %q (%s): %s", cmd.Raw, dec.RuleID, dec.Reason)
		}
		s.showStep(cmd, elems, dctx, false)
		if err := s.runStep(ctx, cmd, elems, dctx); err != nil {
			if cause := userStop(ctx, err); cause != nil {
				s.stop(cause, time.Now())
				return nil, errors.New(stoppedMessage(cause, executed))
			}
			if len(executed) > 0 {
				return nil, fmt.Errorf("%q failed: %w\nThese ran before it, do not repeat them:\n%s", cmd.Raw, err, strings.Join(executed, "\n"))
			}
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
}

// sharing returns the driver when the desktop is shared with the user.
func (s *Server) sharing() (driver.Sharing, bool) {
	sh, ok := s.drv.(driver.Sharing)
	return sh, ok && s.cfg.ShareDesktop
}

// windows lists the open windows, or makes one the agent's.
func (s *Server) windows(ctx context.Context, args map[string]any) (map[string]any, error) {
	sh, ok := s.sharing()
	if !ok {
		return nil, errors.New("windows can only be listed on Windows, with a shared desktop. Use desktop_snapshot instead")
	}
	if id, ok := args["use"].(float64); ok {
		if err := sh.UseWindow(ctx, int64(id)); err != nil {
			return nil, err
		}
		s.remember(nil) // ids of controls belong to the window before
	}
	list, err := sh.Windows(ctx)
	if err != nil {
		return nil, err
	}
	text, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": string(text)}}}, nil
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
				return driver.ClickElement(ctx, s.drv, el, px, py)
			}
		}
		return fmt.Errorf("element %d not found", cmd.ElementID)
	case dsl.CmdMove:
		px, py := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		if cmd.Relative {
			cur, err := s.drv.CursorPosition(ctx)
			if err != nil {
				return err
			}
			px, py = cur.X+cmd.DeltaX, cur.Y+cmd.DeltaY
		}
		return s.drv.MoveMouse(ctx, px, py, cmd.Speed)
	case dsl.CmdDrag:
		x1, y1 := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		x2, y2 := screen.MapNormalized(cmd.X2, cmd.Y2, w, h)
		path := []driver.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}
		for _, p := range cmd.More {
			x, y := screen.MapNormalized(p[0], p[1], w, h)
			path = append(path, driver.Point{X: x, Y: y})
		}
		return driver.DragPath(ctx, s.drv, path, cmd.Button)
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
	case dsl.CmdWait:
		select {
		case <-time.After(time.Duration(cmd.Duration) * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	default:
		return fmt.Errorf("desktop_act cannot run %q", cmd.Raw)
	}
}
