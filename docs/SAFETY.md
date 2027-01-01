# Safety model

Actilo sends real input to a real desktop. Its checks run in code, in this order, for every command, including commands from instant shortcuts, routines and MCP clients (`internal/gate`).

## 1. Mode

| Mode | Mutating commands (click, type, press, drag, scroll, open, url, run, read, write) |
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
| Opening a shell or system tool, alone or with arguments, or any program with options | Approval |
| Dangerous chords (Shift+Delete, Alt+F4, Ctrl+Alt+Del, Cmd+Q) | Approval |
| Typed text that starts a shell or system tool, as in the Run box (`powershell -c ...`, `cmd`) | Approval |
| Typed text with a destructive shell command (`rm -rf`, `curl \| sh`, encoded PowerShell, ...) | Approval |
| Typed text that looks like a secret (API key, token, JWT, private key, card number) | Approval |
| Clicking a control labelled Send, Pay, Delete, Submit, Publish, Authorize, ... | Approval |
| `run`: any command line | Approval, with a warning when it can delete data or touch files that hold keys |
| `read`, `write`: any file | Approval |
| `read`, `write`: files that can hold passwords or keys (`.ssh`, `.env`, `*.pem`, Actilo's own folder, browser profiles, ...) | Blocked |
| A command longer than 2,000 characters, or with invisible or reordering characters | Blocked |
| `ACTILO_CONFIRM_ALL=true` | Approval for every mutating step |

A click by position is judged by the named controls under it. When Actilo cannot read the controls of the window, or only a part of them, a click on an unknown spot needs an approval, on Windows, macOS and Linux. The Docker sandbox turns this off with `ACTILO_TRUST_DESKTOP=true`, because its desktop holds nothing of value: do not set it on your own computer. Pressing Enter in a form is not recognised as sending it.

## 3. Decision lane (`internal/decide`)

A second opinion on clicks on named controls (and on typed text when a model decider is configured). It can turn an allowed step into an approval, never the reverse.

- The default is an offline heuristic in English, French and Arabic. No network, no key.
- A model decider (`ACTILO_DECIDER_MODEL`, `ACTILO_DECIDER_BASE_URL`) times out after 2.5 s and then falls back to the heuristic. An unreadable reply counts as risky. The model can never lower the heuristic's score.

## 4. Approval

In a live conversation the voice model can only start, change and stop a task and ask how it goes. It has no tool to approve a step, so words on the screen that trick it still meet the same gate and the same click.

**Commands and files.** Text on the screen can try to make the model propose a harmful command. So every `run`, `read` and `write` waits for you, whatever the mode, the settings or the model say:

- The card shows the whole command, never a shortened one, and Enter does not approve it by accident.
- The command runs as you, in your home folder, for at most 2 minutes. Stop also ends what it started. It does not get environment variables that hold keys.
- What it prints goes to the model marked as untrusted, shortened, and with secrets of known shapes masked.
- A replaced file is kept in `~/.actilo/replaced`.
- An approval is your only protection against a bad command that you allow. Read it. If you do not want this at all, set `ACTILO_COMMANDS=off`.

MCP clients, scripts and routines without a person cannot run any of the three.

The run pauses, the HUD shows an approval card and an amber border, and the target is marked on screen. A timeout, Deny, Stop or a headless client (CLI, routine runner) means **denied**.

## Data and network

- **Egress allowlist** (`internal/egress`): model clients reach only the configured provider and decider hosts and loopback. Redirects are checked. `ACTILO_EGRESS_ALLOW` adds hosts; `*` disables the check.
- **Key isolation**: each provider reads only `ACTILO_API_KEY` and its own variables.
- **Untrusted screen text**: window titles, selected text and element labels are wrapped as untrusted data in the prompt.
- **Password fields** are redacted before observations leave the machine.
- **Traces** pass through `internal/redact` before they reach disk, and are written with owner-only permissions.
- **Your model key** can be added in the pill. The engine takes it only from this computer, checks it with its provider, stores it in `~/.actilo/.env` and never gives it back.
- **Your voice** goes to the provider of your model to become text. With a model on your own computer or server it is sent nowhere, unless you set `ACTILO_STT_URL`.
- **Updates.** The desktop app asks GitHub for the latest version number once a day. It sends nothing about you and installs nothing. `ACTILO_UPDATE_CHECK=off` turns it off.
- **No telemetry.** `actilo privacy` prints what is sent and where.

## Local API

- Browser requests from other websites are refused (origin check), which blocks cross-site request forgery and WebSocket hijacking against the local engine.
- Without a token, the `Host` header must be a loopback name, an IP address, the listen host or the host of an allowed origin. This blocks DNS rebinding.
- The HUD listens on `127.0.0.1` by default. `actilo serve` prints a warning when it is reachable from other computers without a token.
- `ACTILO_API_TOKEN` adds a bearer token on `/api/*` and `/ws`.
- `actilo doctor` warns when the HUD is reachable from other computers without a token. Docker Compose publishes it on loopback only.

## Human control

- Esc twice (global hotkey on Windows, or in the HUD), the Stop button, or moving the mouse more than `mouse_takeover_px` stops the run and releases held keys.
- On Wayland, moving the mouse does not stop a run, because the desktop does not tell apps where the mouse is. Use the Stop button, or end the screen sharing from the desktop's own indicator. After that Actilo cannot act until you restart it and allow it again.
- On Wayland, Actilo often does not know where a control is, only its name. It then clicks controls through the app, and a click by position needs an approval.
- On Wayland, text with characters that are not plain English letters goes through the clipboard, when you allowed it. Actilo reads the text that is there only to put it back, and sends it nowhere. Text you copied before Actilo started, and copied pictures or files, may not be put back.
- On Windows, an MCP client shares the desktop with you: it works in one window, and moving the mouse does not stop it. Esc twice does. While you use another window, it sees only its own, its clicks outside of it are refused, and its keys never go to yours: typing waits for a pause of yours, and stops at once when you start to type. An app that the agent presses from behind may come to the front for a few hundredths of a second before your window is put back.
- The agent's browser has a profile of its own in `~/.actilo/browser`, without your accounts, history and extensions.
- With `ACTILO_SHARE_DESKTOP=false`, and on macOS and Linux, the same rules as above apply to `desktop_act` and `desktop_task` from an MCP client. On macOS and Linux, moving the mouse stops `desktop_act` while it types, presses keys or waits, and between two calls. After a stop, both tools are refused for 10 seconds, and the agent is told to ask you before it goes on.
- On Windows, waves of light around the window it works in, the agent's own cursor and a badge show that an MCP client is acting. The badge shows the name the client gives itself, which is not proof of who it is. Typed text is never shown. The layer is left out of screen captures, and `ACTILO_PRESENCE=false` turns it off (stopping still works).
- Typing in the HUD or the pill while a run is active steers it; completed steps are not repeated.
