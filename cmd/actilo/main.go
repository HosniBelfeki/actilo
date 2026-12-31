// Actilo CLI: one binary for real-time voice and screen desktop automation,
// the dashboard server, the MCP stdio bridge, routines and trace replay.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/catalog"
	"github.com/HosniBelfeki/actilo/internal/connect"
	"github.com/HosniBelfeki/actilo/internal/desktop"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/internal/hud"
	"github.com/HosniBelfeki/actilo/internal/live"
	"github.com/HosniBelfeki/actilo/internal/mcp"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/phonon"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/internal/readiness"
	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/internal/routine"
	"github.com/HosniBelfeki/actilo/internal/speech"
	"github.com/HosniBelfeki/actilo/internal/trace"
	"github.com/HosniBelfeki/actilo/internal/update"
	"github.com/HosniBelfeki/actilo/internal/voice"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.5.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hud.Version = version

	if len(os.Args) < 2 {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			if err := cmdPilot(ctx, nil); err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				os.Exit(1)
			}
			return
		}
		printUsage()
		os.Exit(2)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "pilot":
		err = cmdPilot(ctx, args)
	case "run":
		err = cmdRun(ctx, args)
	case "serve":
		err = cmdServe(ctx, args)
	case "mcp":
		err = cmdMCP(ctx, args)
	case "connect":
		err = cmdConnect(args)
	case "doctor":
		err = cmdDoctor(args)
	case "replay":
		err = cmdReplay(args)
	case "models":
		err = cmdModels(args)
	case "privacy":
		err = cmdPrivacy(args)
	case "routine", "routines":
		err = cmdRoutine(ctx, args)
	case "voice":
		err = cmdVoice(ctx, args)
	case "settings":
		err = cmdSettings()
	case "version", "--version", "-v":
		fmt.Printf("actilo v%s\n", version)
		return
	case "help", "--help", "-h":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", sub)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func loadWithFlags(args []string) (config.Config, *flag.FlagSet, []string, error) {
	fs := flag.NewFlagSet("actilo", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "path to config JSON")
	provFlag := fs.String("provider", "", "provider: mock|vercel|openai|gemini|gemini-live|anthropic|openrouter|ollama")
	modelFlag := fs.String("model", "", "model name override")
	drvFlag := fs.String("driver", "", "driver: auto|windows|macos|wayland|x11|mock")
	listenFlag := fs.String("listen", "", "HUD HTTP/WS listen address (default 127.0.0.1:8080)")
	traceFlag := fs.String("trace-dir", "", "directory to write JSONL session traces")
	modeFlag := fs.String("mode", "", "mode: drive|background|guide|dry-run")
	noInstant := fs.Bool("no-instant", false, "always ask the model, even for simple requests")
	if err := fs.Parse(args); err != nil {
		return config.Config{}, fs, nil, err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return cfg, fs, nil, err
	}
	if *provFlag != "" {
		cfg.Provider = config.ProviderKind(strings.ToLower(*provFlag))
	}
	if *modelFlag != "" {
		cfg.Model = *modelFlag
	}
	if *drvFlag != "" {
		cfg.Driver = config.DriverKind(strings.ToLower(*drvFlag))
	}
	if *listenFlag != "" {
		cfg.ListenAddr = *listenFlag
	}
	if *traceFlag != "" {
		cfg.TraceDir = *traceFlag
	}
	if *modeFlag != "" {
		m, ok := modes.Parse(*modeFlag)
		if !ok {
			return cfg, fs, nil, fmt.Errorf("unknown mode %q (drive, background, guide, dry-run)", *modeFlag)
		}
		cfg.Mode = string(m)
	}
	if *noInstant {
		cfg.InstantShortcuts = false
	}
	cfg.Finalize()
	return cfg, fs, fs.Args(), nil
}

func cmdRun(ctx context.Context, args []string) error {
	cfg, _, rest, err := loadWithFlags(args)
	if err != nil {
		return err
	}
	goal := strings.TrimSpace(strings.Join(rest, " "))
	if goal == "" {
		return fmt.Errorf("usage: actilo run [flags] \"<goal>\"")
	}

	drv, err := driver.NewDriver(cfg)
	if err != nil {
		return err
	}
	brain, err := provider.NewBrain(cfg)
	if err != nil {
		return err
	}
	engine := agent.NewEngine(cfg, drv, brain)
	if ov, ok := drv.(interface{ StartOverlay(context.Context) }); ok {
		ov.StartOverlay(ctx)
	}

	evCh, unsub := engine.Subscribe()
	defer unsub()
	go func() {
		for ev := range evCh {
			switch ev.Type {
			case "caption":
				fmt.Printf("[say] %s\n", ev.Message)
			case "action":
				fmt.Printf("[act] %s (%dms)\n", ev.Command, ev.LatencyMs)
			case "confirm_request":
				fmt.Printf("[confirm] %s (%s): denied. Approve risky steps in the HUD or the pill (actilo serve, actilo pilot)\n", ev.Command, ev.Message)
				engine.ResolveConfirm(ev.ConfirmID, false)
			case "question":
				engine.Steer(readAnswer(os.Stdin, ev))
			case "safety_blocked":
				fmt.Printf("[blocked] %s: %s\n", ev.Command, ev.Message)
			case "preview":
				fmt.Printf("[dry-run] %s (%s)\n", ev.Command, ev.Message)
			case "instant":
				fmt.Printf("[instant] %s, no model call\n", ev.Message)
			}
		}
	}()

	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
		engine.SetUnattended(true) // a script: nobody reads a question
	}
	res, err := engine.Run(ctx, goal)
	if err != nil {
		return err
	}
	fmt.Printf("Done [%s]: %s  (%d turns, %d actions, %s)\n",
		res.State, res.Summary, res.Turns, res.ActionsRun, res.Duration.Round(1e6))
	return nil
}

// readAnswer asks a question of the agent in the terminal. A number picks one
// of the answers offered.
func readAnswer(in io.Reader, ev agent.Event) string {
	fmt.Printf("[question] %s\n", ev.Message)
	options, _ := ev.Meta["options"].([]string)
	for i, o := range options {
		fmt.Printf("  %d. %s\n", i+1, o)
	}
	fmt.Print("> ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	line = strings.TrimSpace(line)
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(options) {
		return options[n-1]
	}
	if line == "" {
		return "No answer. Decide yourself if it can be undone."
	}
	return line
}

func cmdServe(ctx context.Context, args []string) error {
	cfg, fs, _, err := loadWithFlags(args)
	if err != nil {
		return err
	}
	cfg = applySavedModel(cfg, fs)
	drv, err := driver.NewDriver(cfg)
	if err != nil {
		return err
	}
	brain, err := provider.NewBrain(cfg)
	if err != nil {
		return err
	}
	engine := agent.NewEngine(cfg, drv, brain)
	if ov, ok := drv.(interface{ StartOverlay(context.Context) }); ok {
		ov.StartOverlay(ctx)
	}
	srv := hud.NewServer(cfg, drv, brain, engine)
	srv.SetLocalVoice(phonon.New(filepath.Join(config.DataDir(), "phonon")))

	warnIfExposed(cfg)
	dashboard := cfg.ListenAddr
	if strings.HasPrefix(dashboard, ":") {
		dashboard = "localhost" + dashboard
	}
	fmt.Printf("Actilo dashboard listening on http://%s (provider=%s driver=%s)\n",
		dashboard, brain.Name(), drv.Capabilities().Name)
	return srv.Run(ctx)
}

// cmdPilot starts the desktop experience: the floating Actilo pill, the
// click-through overlay, global hotkeys and the local HUD API.
func cmdPilot(ctx context.Context, args []string) error {
	envPath, envErr := config.EnsureUserEnv()
	cfg, fs, _, err := loadWithFlags(args)
	if err != nil {
		return err
	}
	if envErr == nil && cfg.Provider == config.ProviderMock {
		fmt.Printf("No model key found: Actilo runs the offline demo model.\nPaste a key in the pill, or add it to %s and restart Actilo.\n", envPath)
	}
	cfg = applySavedModel(cfg, fs)
	if !flagSet(fs, "listen") && usesDefaultPort(cfg.ListenAddr) {
		cfg.ListenAddr = pickFreeLocalAddr("127.0.0.1:18765")
	}
	warnIfExposed(cfg)

	drv, err := driver.NewDriver(cfg)
	if err != nil {
		return err
	}
	brain, err := provider.NewBrain(cfg)
	if err != nil {
		return err
	}
	engine := agent.NewEngine(cfg, drv, brain)
	if ov, ok := drv.(interface{ StartOverlay(context.Context) }); ok {
		ov.StartOverlay(ctx)
	}
	if esc, ok := drv.(interface{ WatchDoubleEsc(context.Context, func()) }); ok {
		go esc.WatchDoubleEsc(ctx, func() {
			engine.Stop("Stopped via global Esc Esc")
		})
	}

	srv := hud.NewServer(cfg, drv, brain, engine)
	srv.SetLocalVoice(phonon.New(filepath.Join(config.DataDir(), "phonon")))
	srv.SetUpdates(update.New(version, config.DataDir()))
	if hk, ok := drv.(interface{ WatchHotkey(context.Context, func()) }); ok {
		go hk.WatchHotkey(ctx, func() {
			srv.TriggerUIEvent("toggle_listen")
		})
	}
	baseURL := fmt.Sprintf("http://%s", cfg.ListenAddr)
	if strings.HasPrefix(cfg.ListenAddr, ":") {
		baseURL = fmt.Sprintf("http://127.0.0.1%s", cfg.ListenAddr)
	}
	pillURL := baseURL + "/pill.html"

	// Everything Pilot does is also written to ~/.actilo/logs/pilot.log, so a
	// problem on the desktop can be read after the fact.
	logf := openPilotLog()
	defer logf.Close()
	if logf.f != nil {
		// Libraries (WebView2) report fatal errors through the log package,
		// and runtime crashes go to stderr; keep both in the pilot log too.
		log.SetOutput(io.MultiWriter(os.Stderr, logf.f))
		_ = debug.SetCrashOutput(logf.f, debug.CrashOptions{})
	}
	logf.Printf("pilot start: provider=%s model=%s mode=%s listen=%s", brain.Name(), cfg.Model, cfg.Mode, cfg.ListenAddr)

	runCtx, quit := context.WithCancel(ctx)
	defer quit()
	srv.SetQuit(func() {
		logf.Printf("quit requested from the pill")
		quit()
	})

	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Run(runCtx) }()
	if err := waitHealthy(baseURL, 5*time.Second); err != nil {
		logf.Printf("engine did not start: %v", err)
		return err
	}

	keysHint := "Press Ctrl+Shift+Space to talk. Press Esc twice anywhere to stop."
	if runtime.GOOS != "windows" {
		keysHint = "Use the mic button in the pill to talk, and its stop button to stop."
	}
	fmt.Printf("Actilo Pilot is on (%s / %s, mode %s)\n%s\n",
		brain.Name(), cfg.Model, cfg.Mode, keysHint)

	ui, uiErr := desktop.Start(runCtx, desktop.Options{
		PillURL: pillURL,
		LensURL: baseURL + "/lens.html",
		DataDir: filepath.Join(config.DataDir(), "webview2"),
		OnQuit: func(reason string) {
			logf.Printf("quit: %s", reason)
			srv.Quit()
		},
		Debug: os.Getenv("ACTILO_UI_DEBUG") == "1",
	})
	if uiErr == nil {
		defer ui.Close()
		// The web Lens and pill replace the native overlay's own lens and banner.
		if d, ok := drv.(interface{ UseWebUI(bool) }); ok {
			d.UseWebUI(true)
		}
		logf.Printf("desktop UI started")
	} else {
		logf.Printf("desktop UI unavailable, using a browser window: %v", uiErr)
		fmt.Printf("Desktop UI unavailable (%v). Opening the pill in a browser window: %s\n", uiErr, pillURL)
		launchFloatingPill(pillURL)
	}

	err = <-srvErr
	switch {
	case err != nil:
		logf.Printf("engine stopped with an error: %v", err)
	case ctx.Err() != nil:
		logf.Printf("pilot stopped: Ctrl+C, console closed or Windows shutting down")
	default:
		logf.Printf("pilot stopped: quit from the pill")
	}
	return err
}

// applySavedModel uses the model last picked in the pill, unless --provider
// or --model was given on the command line.
func applySavedModel(cfg config.Config, fs *flag.FlagSet) config.Config {
	hud.ChoicePath = filepath.Join(config.DataDir(), "model.json")
	if fs.Lookup("provider").Value.String() != "" || fs.Lookup("model").Value.String() != "" {
		return cfg
	}
	c, ok := hud.LoadModelChoice(hud.ChoicePath)
	if !ok {
		return cfg
	}
	if _, known := catalog.Find(c.Provider); !known {
		return cfg
	}
	if config.ProviderKind(c.Provider) != cfg.Provider {
		cfg.BaseURL, _ = config.ProviderDefaults(config.ProviderKind(c.Provider))
		cfg.Provider = config.ProviderKind(c.Provider)
		cfg.APIKey = config.KeyFor(cfg.Provider)
	}
	if c.Model != "" {
		cfg.Model = c.Model
	}
	return cfg
}

// waitHealthy polls /healthz until the engine answers.
func waitHealthy(baseURL string, timeout time.Duration) error {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	return fmt.Errorf("no answer from %s within %s", baseURL, timeout)
}

type pilotLog struct {
	f *os.File
}

func openPilotLog() *pilotLog {
	dir := filepath.Join(config.DataDir(), "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &pilotLog{}
	}
	f, err := os.OpenFile(filepath.Join(dir, "pilot.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return &pilotLog{}
	}
	return &pilotLog{f: f}
}

func (l *pilotLog) Printf(format string, a ...any) {
	if l == nil || l.f == nil {
		return
	}
	fmt.Fprintf(l.f, "%s %s\n", time.Now().Format(time.RFC3339), redact.String(fmt.Sprintf(format, a...)))
}

func (l *pilotLog) Close() {
	if l != nil && l.f != nil {
		_ = l.f.Close()
	}
}

// flagSet reports whether the user passed the flag on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

// usesDefaultPort reports whether addr is a stock "serve" address, from the
// defaults or .env.example. The pill then picks its own free port instead.
func usesDefaultPort(addr string) bool {
	return addr == config.DefaultListenAddr || addr == ":8080"
}

// warnIfExposed tells the user when other computers can reach the API without
// a token.
func warnIfExposed(cfg config.Config) {
	if cfg.APIToken == "" && config.ListensBeyondLoopback(cfg.ListenAddr) {
		fmt.Fprintf(os.Stderr, "Warning: %s is reachable from other computers and no API token is set. Anyone who can reach it can drive this desktop. Set ACTILO_API_TOKEN or use --listen %s.\n",
			cfg.ListenAddr, config.DefaultListenAddr)
	}
}

func pickFreeLocalAddr(preferred string) string {
	ln, err := net.Listen("tcp", preferred)
	if err == nil {
		_ = ln.Close()
		return preferred
	}
	ln2, err2 := net.Listen("tcp", "127.0.0.1:0")
	if err2 != nil {
		return preferred
	}
	addr := ln2.Addr().String()
	_ = ln2.Close()
	return addr
}

func launchFloatingPill(pillURL string) {
	if runtime.GOOS == "windows" {
		edgePaths := []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		}
		for _, p := range edgePaths {
			if _, err := os.Stat(p); err == nil {
				_ = exec.Command(p,
					"--app="+pillURL,
					"--window-size=780,128",
					"--window-position=570,14",
				).Start()
				return
			}
		}
		_ = exec.Command("cmd", "/c", "start", "", pillURL).Start()
		return
	}
	if runtime.GOOS == "darwin" {
		// A Chromium browser in app mode gives the pill its own small window.
		for _, p := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		} {
			if _, err := os.Stat(p); err == nil {
				if exec.Command(p, "--app="+pillURL, "--window-size=780,128", "--window-position=330,40").Start() == nil {
					return
				}
			}
		}
		_ = exec.Command("open", pillURL).Start()
		return
	}
	if _, err := exec.LookPath("xdg-open"); err == nil {
		_ = exec.Command("xdg-open", pillURL).Start()
	}
}

func cmdMCP(ctx context.Context, args []string) error {
	cfg, _, _, err := loadWithFlags(args)
	if err != nil {
		return err
	}
	drv, err := driver.NewDriver(cfg)
	if err != nil {
		return err
	}
	brain, err := provider.NewBrain(cfg)
	if err != nil {
		return err
	}
	engine := agent.NewEngine(cfg, drv, brain)
	if ov, ok := drv.(interface{ StartOverlay(context.Context) }); ok {
		ov.StartOverlay(ctx)
	}
	if p, ok := drv.(driver.Presenter); ok && cfg.Presence {
		p.StartPresence(ctx, cfg.MouseTakeoverPx)
	}
	srv := mcp.NewServer(cfg, drv, engine)
	srv.Version = version
	if esc, ok := drv.(interface {
		WatchDoubleEsc(context.Context, func())
	}); ok {
		go esc.WatchDoubleEsc(ctx, srv.StopByUser)
	}
	return srv.Serve(ctx, os.Stdin, os.Stdout)
}

// cmdConnect adds Actilo to coding agents as an MCP server, or takes it out.
func cmdConnect(args []string) error {
	remove, mode := false, ""
	var ids []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--remove":
			remove = true
		case a == "--mode" && i+1 < len(args):
			i++
			mode = args[i]
		case strings.HasPrefix(a, "--mode="):
			mode = strings.TrimPrefix(a, "--mode=")
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown flag %q (use --mode and --remove)", a)
		default:
			ids = append(ids, a)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	serve := []string{"mcp"}
	if mode != "" {
		m, ok := modes.Parse(mode)
		if !ok {
			return fmt.Errorf("unknown mode %q (drive, background, guide, dry-run)", mode)
		}
		serve = append(serve, "--mode", string(m))
	}
	if len(ids) == 0 {
		fmt.Println("Connect Actilo to a coding agent: actilo connect <agent> [--mode dry-run] [--remove]")
		fmt.Println()
		for _, a := range connect.Agents() {
			state := ""
			if a.Installed() {
				state = "found on this computer"
			}
			fmt.Printf("  %-16s %-20s %s\n", a.ID, a.Name, state)
		}
		fmt.Printf("\nAny other MCP client: add this to its settings.\n%s\n", connect.Snippet(exe, serve))
		return nil
	}
	for _, id := range ids {
		a, ok := connect.Find(id)
		if !ok {
			return fmt.Errorf("unknown agent %q. Run \"actilo connect\" for the list", id)
		}
		var path string
		if remove {
			path, err = a.Remove()
		} else {
			path, err = a.Add(exe, serve)
		}
		if err != nil {
			return err
		}
		if remove {
			fmt.Printf("Actilo was removed from %s.\n", a.Name)
			continue
		}
		fmt.Printf("%s can use Actilo now. %s\n", a.Name, a.Next)
		if path != "" {
			fmt.Printf("  Changed: %s\n", path)
		}
		fmt.Println("  Steps that need your approval, such as Send or Delete, are refused.")
		fmt.Printf("  Undo: actilo connect %s --remove\n", a.ID)
	}
	return nil
}

func cmdDoctor(args []string) error {
	asJSON := false
	probe := true
	rest := make([]string, 0, len(args))
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		case "--offline":
			probe = false
		default:
			rest = append(rest, a)
		}
	}
	cfg, _, _, err := loadWithFlags(rest)
	if err != nil {
		return err
	}
	rep := readiness.Run(context.Background(), cfg, readiness.Options{Version: version, Probe: probe})
	if path, wErr := readiness.Write(config.DataDir(), rep); wErr == nil && !asJSON {
		defer fmt.Printf("(saved to %s)\n", path)
	}
	if asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Print(readiness.Text(rep))
	}
	if !rep.Ready() {
		return fmt.Errorf("%d readiness problem(s)", rep.Problems)
	}
	return nil
}

func cmdModels(args []string) error {
	asJSON := len(args) > 0 && args[0] == "--json"
	list := catalog.Providers()
	if asJSON {
		b, _ := json.MarshalIndent(list, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("%-12s %-20s %-46s %s\n", "PROVIDER", "NAME", "DEFAULT MODEL", "KEY")
	for _, p := range list {
		key := "none"
		if p.NeedsKey {
			key = strings.Join(p.KeyEnv[1:], " | ")
		}
		fmt.Printf("%-12s %-20s %-46s %s\n", p.ID, p.Name, defaultModel(p), key)
	}
	fmt.Println("\nDefaults are starting points. Use a vision-capable model; check it with `actilo doctor`.")
	return nil
}

func defaultModel(p catalog.Provider) string {
	if p.DefaultModel == "" {
		return "-"
	}
	return p.DefaultModel
}

// cmdPrivacy explains, in plain words, what leaves this computer.
func cmdPrivacy(args []string) error {
	cfg, _, _, err := loadWithFlags(args)
	if err != nil {
		return err
	}
	pol := egress.FromEnv(readiness.PlannerURL(cfg), readiness.DeciderURL(cfg))
	fmt.Println("What leaves this computer when Actilo runs")
	fmt.Println()
	if cfg.Commands && cfg.Provider != config.ProviderMock {
		defer fmt.Println("  Commands and files: Actilo runs a command or reads a file only after you approve it. The result then goes to the model.\n    Turn both off with ACTILO_COMMANDS=off.")
	}
	if cfg.Provider == config.ProviderMock {
		fmt.Println("  Nothing. The offline demo model runs locally.")
	} else {
		fmt.Printf("  To %s (%s, model %s):\n", cfg.BaseURL, cfg.Provider, cfg.Model)
		fmt.Println("    - your request text and short steering notes")
		fmt.Println("    - a compressed screenshot for each step (JPEG, scaled down)")
		fmt.Println("    - the active window title and accessibility labels (marked as untrusted)")
		fmt.Println("    Password fields are redacted before anything is sent.")
	}
	if l, ok := speech.ListenerFor(cfg); ok {
		fmt.Printf("  To %s, only while the microphone is on: each sentence you say, to turn it into text.\n", l.Name)
	}
	if set := live.FromConfig(cfg); set.Key != "" && set.Model != "" {
		fmt.Printf("  To ai-gateway.vercel.sh (live conversation, model %s), only while you hold one:\n", set.Model)
		fmt.Println("    - everything your microphone hears")
		fmt.Println("    - a picture of the screen when you speak, at most every 3 seconds")
		fmt.Println("    Turn it off for good with ACTILO_LIVE_MODEL=off.")
	}
	if update.Enabled() {
		fmt.Println("  To api.github.com, once a day from the desktop app: \"which version is the latest?\". Nothing about you.")
		fmt.Println("    Turn it off with ACTILO_UPDATE_CHECK=off.")
	}
	if cfg.DeciderModel != "" && cfg.DeciderBaseURL != "" {
		fmt.Printf("  To %s (decision lane, model %s): short descriptions of risky steps.\n", cfg.DeciderBaseURL, cfg.DeciderModel)
	} else {
		fmt.Println("  Decision lane: offline heuristic, nothing is sent.")
	}
	fmt.Println()
	hosts := strings.Join(pol.Hosts(), ", ")
	if hosts == "" {
		hosts = "none"
	}
	fmt.Printf("  Allowed hosts: %s (plus loopback).\n", hosts)
	fmt.Println("  Any other host is refused. Add hosts with ACTILO_EGRESS_ALLOW.")
	fmt.Println("  Traces stay on disk and have secrets redacted. Actilo sends no telemetry.")
	return nil
}

func cmdRoutine(ctx context.Context, args []string) error {
	store := routine.NewStore(filepath.Join(config.DataDir(), "routines"))
	usage := fmt.Errorf("usage: actilo routine list | show <name> | save <name> <trace.jsonl> | run <name> [flags] | delete <name>")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "list", "ls":
		list, err := store.List()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("No routines yet. Save one from a trace: actilo routine save <name> <trace.jsonl>")
			return nil
		}
		for _, r := range list {
			fmt.Printf("%-24s %2d steps  %s\n", r.Name, len(r.Steps), r.Description)
		}
		return nil
	case "show":
		if len(args) < 2 {
			return usage
		}
		r, err := store.Get(args[1])
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Println(string(b))
		return nil
	case "save":
		if len(args) < 3 {
			return usage
		}
		r, err := routine.FromTrace(args[1], filepath.Clean(args[2]))
		if err != nil {
			return err
		}
		if err := store.Save(r); err != nil {
			return err
		}
		fmt.Printf("Saved routine %q with %d steps. Replay: actilo routine run %s\n", r.Name, len(r.Steps), r.Name)
		return nil
	case "delete", "rm":
		if len(args) < 2 {
			return usage
		}
		return store.Delete(args[1])
	case "run":
		if len(args) < 2 {
			return usage
		}
		r, err := store.Get(args[1])
		if err != nil {
			return err
		}
		cmds, err := r.Commands()
		if err != nil {
			return err
		}
		cfg, _, _, err := loadWithFlags(args[2:])
		if err != nil {
			return err
		}
		drv, err := driver.NewDriver(cfg)
		if err != nil {
			return err
		}
		engine := agent.NewEngine(cfg, drv, provider.NewMockBrain())
		evCh, unsub := engine.Subscribe()
		defer unsub()
		go func() {
			for ev := range evCh {
				switch ev.Type {
				case "action":
					fmt.Printf("[act] %s (%dms)\n", ev.Command, ev.LatencyMs)
				case "preview":
					fmt.Printf("[dry-run] %s (%s)\n", ev.Command, ev.Message)
				case "confirm_request":
					fmt.Printf("[confirm] %s (%s): denied, approve risky steps in the HUD or the pill\n", ev.Command, ev.Message)
					engine.ResolveConfirm(ev.ConfirmID, false)
				}
			}
		}()
		res, err := engine.RunScript(ctx, r.Name, cmds)
		if err != nil {
			return err
		}
		fmt.Printf("Done [%s]: %s\n", res.State, res.Summary)
		return nil
	default:
		return usage
	}
}

func cmdReplay(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: actilo replay <trace.jsonl>")
	}
	path := filepath.Clean(args[0])
	_, sum, err := trace.LoadFile(path)
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	return nil
}

func printUsage() {
	fmt.Println(`Actilo: talk or type, and it works on your screen. Any model, any desktop.

Usage:
  actilo pilot   [flags]              Floating pill, overlay and hotkeys on your desktop
  actilo serve   [flags]              Dashboard and REST/WebSocket API (browser or Docker)
  actilo run     [flags] "<goal>"     Run one task from the terminal
  actilo connect <agent> [--remove]   Add Actilo to Claude Code, Codex, Cursor and others
  actilo mcp     [flags]              MCP server on stdio (Claude Code, Cursor, other agents)
  actilo routine list|show|save|run|delete   Saved, replayable step lists
  actilo doctor  [--json] [flags]     What is missing, and how to fix it
  actilo models  [--json]             Supported providers, keys and default models
  actilo privacy [flags]              What leaves this computer, and where it goes
  actilo replay  <trace.jsonl>        Summarize a recorded trace
  actilo settings                     Open your settings file (~/.actilo/.env) to add a model key
  actilo voice   [--voice af_heart]   Local voice on the CPU (Kokoro, 88 MiB), Windows, macOS and Linux
  actilo version                      Print the version

Flags:
  --provider   mock | vercel | openai | gemini | gemini-live | anthropic | openrouter | ollama
  --model      Model identifier override
  --mode       drive | background | guide | dry-run
  --driver     auto | windows | macos | x11 | mock
  --listen     HTTP/WS bind address (default 127.0.0.1:8080; set ACTILO_API_TOKEN before using :8080)
  --trace-dir  Directory for JSONL traces (secrets redacted)
  --no-instant Always ask the model, even for simple requests

Docs: https://github.com/HosniBelfeki/actilo`)
}

// cmdVoice runs the local text-to-speech server (Kokoro-82M int8 on the
// CPU) in the foreground. Its flags go to the server: --voice, --port,
// --download-only. Pilot and serve use it through ACTILO_TTS_URL.
func cmdVoice(ctx context.Context, args []string) error {
	cmd, err := voice.Command(ctx, filepath.Join(config.DataDir(), "voice"), args...)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	fmt.Println("Starting Actilo voice (Kokoro on the CPU). The first run downloads the model once (120 MB) and checks it.")
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("voice server stopped: %w", err)
	}
	return nil
}

// cmdSettings creates ~/.actilo/.env from a template if needed and opens it
// in the system's text editor. The Windows Start menu and the macOS app use it.
func cmdSettings() error {
	path, err := config.EnsureUserEnv()
	if err != nil {
		return fmt.Errorf("could not create %s: %w", path, err)
	}
	fmt.Println(path)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("notepad.exe", path)
	case "darwin":
		cmd = exec.Command("open", "-t", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s in a text editor: %w", path, err)
	}
	return nil
}
