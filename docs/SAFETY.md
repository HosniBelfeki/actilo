# Safety model

Actilo sends real input to a real desktop. Its checks run in code, in this order, for every command, including commands from instant shortcuts and routines.

## 1. Mode

| Mode | Mutating commands (click, type, press, drag, scroll, open, url) |
| --- | --- |
| Drive | Allowed, subject to the gate |
| Background | Allowed, subject to the gate; the pointer is restored afterwards |
| Guide | Refused |
| Dry run | Never executed; shown as a `preview`, with "would ask first" when the gate would ask |

## 2. Safety gate (`internal/safety`)

| Rule | Result |
| --- | --- |
| `url` with a scheme other than http, https or mailto | Blocked |
| Model marked the step `sensitive`, or wrote `confirm` | Approval |
| Opening an installer or script (`.exe`, `.msi`, `.ps1`, `.sh`, `.dmg`, ...) | Approval |
| Dangerous chords (Shift+Delete, Alt+F4, Ctrl+Alt+Del, Cmd+Q) | Approval |
| Typed text with a destructive shell command (`rm -rf`, `curl \| sh`, encoded PowerShell, ...) | Approval |
| Typed text that looks like a secret (API key, token, JWT, private key, card number) | Approval |
| Clicking a control labelled Send, Pay, Delete, Submit, Publish, Authorize, ... | Approval |
| `ACTILO_CONFIRM_ALL=true` | Approval for every mutating step |

## 3. Decision lane (`internal/decide`)

A second opinion on clicks on named controls (and on typed text when a model decider is configured). It can turn an allowed step into an approval, never the reverse.

- The default is an offline heuristic in English, French and Arabic. No network, no key.
- A model decider (`ACTILO_DECIDER_MODEL`, `ACTILO_DECIDER_BASE_URL`) times out after 2.5 s and then falls back to the heuristic. An unreadable reply counts as risky. The model can never lower the heuristic's score.

## 4. Approval

The run pauses, the HUD shows an approval card and an amber border, and the target is marked on screen. A timeout, Deny, Stop or a headless client (CLI, routine runner) means **denied**.

## Data and network

- **Egress allowlist** (`internal/egress`): model clients reach only the configured provider and decider hosts and loopback. Redirects are checked. `ACTILO_EGRESS_ALLOW` adds hosts; `*` disables the check.
- **Key isolation**: each provider reads only `ACTILO_API_KEY` and its own variables.
- **Untrusted screen text**: window titles, selected text and element labels are wrapped as untrusted data in the prompt.
- **Password fields** are redacted before observations leave the machine.
- **Traces** pass through `internal/redact` before they reach disk, and are written with owner-only permissions.
- **No telemetry.** `actilo privacy` prints what is sent and where.

## Local API

- Browser requests from other websites are refused (origin check), which blocks cross-site request forgery and WebSocket hijacking against the local engine.
- `ACTILO_API_TOKEN` adds a bearer token on `/api/*` and `/ws`.
- `actilo doctor` warns when the HUD listens on all interfaces without a token. Docker Compose publishes it on loopback only.

## Human control

- Esc twice (global hotkey on Windows, or in the HUD), the Stop button, or moving the mouse more than `mouse_takeover_px` stops the run and releases held keys.
- Typing in the HUD or the pill while a run is active steers it; completed steps are not repeated.
