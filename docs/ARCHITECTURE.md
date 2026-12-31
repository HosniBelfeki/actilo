# Actilo architecture

Actilo is one Go binary (`actilo`) that contains the agent engine, the desktop drivers, the dashboard and its API, an MCP server, and the CLI. Clients (the HUD, the floating pill, the SDKs) talk to it over the [Actilo protocol](PROTOCOL.md).

## Data flow

```mermaid
flowchart LR
    User["You: voice, text, steering"] --> HUD["dashboard, pill, CLI, MCP, SDKs"]
    HUD --> Engine["Agent engine (internal/agent)"]
    Engine --> Instant["Instant shortcuts (internal/instant)"]
    Engine -->|capture, grid, dHash| Screen["Screen processor (internal/screen)"]
    Engine -->|streaming request| Brain["Planner model (internal/provider)"]
    Brain -->|one DSL line at a time| Parser["DSL parser (internal/dsl)"]
    Instant --> Gate
    Parser --> Gate["Mode check (internal/modes) + safety gate (internal/safety)"]
    Decide["Decision lane (internal/decide)"] --> Gate
    Gate -->|allowed| Driver["Driver (internal/driver)"]
    Gate -->|needs approval| Confirm["Approval card"]
    Driver -->|settle check| Screen
    Engine --> Trace["Traces, redacted (internal/trace + internal/redact)"]
    Brain -. egress allowlist .- Egress["internal/egress"]
```

## Packages

| Package | Role |
| --- | --- |
| `internal/agent` | The run loop: observe, stream, parse, check, act, settle. Steering, takeover, confirmations, routine replay. |
| `internal/modes` | The four modes and what each may do. |
| `internal/instant` | Local plans for simple requests. Strict whole-request matching; anything multi-part goes to the model. |
| `internal/decide` | The decision lane: `AddressedToAgent` and `Risk`. Offline heuristic by default; a model decider falls back to it and fails closed on unreadable replies. |
| `internal/safety` | Rule-based gate: URL schemes, dangerous chords, destructive shell text, installers, risky control labels, secrets in typed text. |
| `internal/egress` | An `http.RoundTripper` that only reaches allowlisted hosts and checks redirects. |
| `internal/redact` | Secret detection and redaction (API keys, tokens, JWTs, private keys, URL credentials, card numbers with a Luhn check). |
| `internal/routine` | Routines: validation, storage in `~/.actilo/routines`, capture from traces. |
| `internal/readiness` | Checks behind `actilo doctor` and `/api/readiness`. Reports never contain key values. |
| `internal/catalog` | Supported providers, key variables, default endpoints and models. |
| `internal/provider` | Streaming model clients: OpenAI-compatible (OpenAI, OpenRouter, Vercel AI Gateway, Ollama), Anthropic, Gemini, Gemini Live, offline mock. |
| `internal/driver` | Windows (Win32 input, UI Automation, native overlay and pill), macOS (screencapture, Quartz events through JavaScript for Automation, the accessibility tree through System Events; no cgo), Wayland (the RemoteDesktop and ScreenCast portals over D-Bus, pictures through GStreamer or the Screenshot portal) and X11 (xdotool), both with the accessibility tree through AT-SPI2, and the stateful mock desktop. |
| `internal/hud` | Embedded dashboard, REST, SSE and WebSocket API, origin and token guard. |
| `internal/live` | Live conversation: a voice model that listens and talks, and hands work to the engine with four tools (run, change, stop, status). |
| `internal/mcp` | MCP server on stdio, with the stop and the on-screen presence of the connected agent. |
| `pkg/protocol` | Public protocol constants and request types. |
| `pkg/config` | Configuration from defaults, `~/.actilo/config.json` and environment. Keys are never written to disk. |

## Run loop

1. **Instant check.** If the whole request matches a local shortcut, its commands run through the gate and the run ends. No model is called.
2. **Observe.** Capture, scale and JPEG-encode the screen, compute a 64-bit dHash, read the window title and accessibility tree (passwords redacted).
3. **Stream.** The provider streams the reply. Each complete line is parsed and executed while the next line is still being generated.
4. **Check.** For each command: mode check, safety gate, then the decision lane for clicks on named controls (and typed text when a model decider is configured). The lane can only add an approval.
5. **Act or preview.** Drive and Background act. Background restores the pointer. Dry run records a `preview` event and draws a marker instead. Guide refuses every mutating command.
6. **Settle.** After a mutating turn, poll the screen until the dHash changes and then stays quiet, or until the timeout.
7. **Confirm.** When the model says `done` after acting, take a new screenshot and ask it to compare the screen with the goal. It either confirms, or goes on with the missing steps. After three checks, or if the check itself fails, the run ends and the summary says it was not confirmed. Turn it off with `ACTILO_VERIFY_DONE=false`.
8. **Repeat** until a confirmed `done`, Stop, takeover or `max_steps`.

## Concurrency and interruption

- **Steering** cancels only the current turn's context. Completed steps stay done; the next turn starts with the note. Pure filler ("uh, okay") is ignored.
- **Takeover**: while the agent is idle between moves, a goroutine polls the cursor every 120 ms. A move beyond `mouse_takeover_px` stops the run and releases held keys.
- **Approvals** block the step until Allow, Deny, timeout (denied) or Stop.

## Command language

Coordinates are on a 0 to 1000 grid. One command per line.

| Command | Meaning |
| --- | --- |
| `click X,Y [left\|right\|middle] [N] [sensitive]` | Click |
| `doubleclick X,Y`, `rightclick X,Y` | Double or right click |
| `click_element ID` | Click an accessibility element (preferred) |
| `move X,Y [fast\|balanced\|deliberate]` | Move the pointer |
| `drag X1,Y1 X2,Y2 [X3,Y3 ...]` | Drag, or draw one stroke through up to 200 points |
| `scroll [X,Y] up\|down\|left\|right [N]` | Scroll |
| `type TEXT` | Type text |
| `press KEY_OR_CHORD [N]`, `hold KEY`, `release [KEY]` | Keys |
| `open APP`, `url HTTPS_URL` | Open an app or a web address |
| `wait MS` | Wait |
| `point X,Y [COLOR] : LABEL`, `rect`, `circle X,Y,R`, `arrow`, `label`, `clear [ID]` | Guide drawings |
| `confirm MS X,Y REASON` | Ask for approval before the next step |
| `say TEXT`, `done SUMMARY` | Caption, finish |
| `zoom X1,Y1 X2,Y2` | Show that part of the screen in full detail with the next screenshot |
| `ask QUESTION \| ANSWER \| ANSWER` | Ask the user and wait up to 5 minutes, with up to 4 answers to pick from |
| `run COMMAND` | One command line, in PowerShell on Windows and `sh` elsewhere. Always asks first |
| `read PATH`, `write PATH \| TEXT` | A text file, up to 2 MB. `\n` in TEXT is a new line. Always asks first |

A turn ends after `zoom`, `ask`, `run` and `read`, because what comes next depends on the result.
