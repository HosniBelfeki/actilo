# Changelog

All notable changes to Actilo. The project follows [Semantic Versioning](https://semver.org/): until 1.0.0, minor versions may change the protocol and the settings.

## 0.5.0 (1 January 2027)

### Security
- On Windows, Actilo reads the names of controls in every language. Before, letters such as é, and all of Arabic or Cyrillic, arrived as question marks. A risky button with such a name, for example "حذف" (delete), could then be clicked without your approval.

### Fixed
- The dashboard no longer shows itself inside itself when it is the window in front. Its examples fit a real desktop.
- Actilo works again with a new key. The models it picked by default for Anthropic, OpenRouter and Vercel had been retired, and OpenAI's current models refused the settings it sent, so the first task ended with an error. The defaults are now GPT-6.2 Sol, Claude Sonnet 5.6 and Gemini 3.8 Flash. When a service refuses a setting, Actilo leaves it out and tries again.
- `--model` and the model in the config file are kept for every provider. Before, some providers replaced them with their default.
- A short break of the internet connection no longer ends a task. Actilo notices a dead connection in about 10 seconds, connects again and goes on. Before, it waited about 20 seconds and stopped with a TCP error.
- When a model service refuses a request, Actilo says why in plain words and what to do: no credit left, a wrong key, or a model that is not offered. Before, it showed the raw answer.
- On Windows, Shift with an arrow, Home or End selects text. Before, Shift had no effect.
- A reply that the model service cuts off no longer runs its last, half-written command.
- Some models, such as GPT-6 Luna, sent a sentence and a command without a line break, and the command was lost. It runs now.
- After you approve a step with the mouse, Actilo goes on. It could take that move for you taking control.

### Added
- Add your model key in the pill. It asks on the first start, checks the key and is ready at once, with no file to edit and no restart.
- The microphone works with the key you have for OpenAI, Google Gemini, OpenRouter or Vercel. With Claude, it uses another provider that you added a key for. With a model on your own computer or server, your voice is not sent elsewhere.
- `actilo connect claude-code` adds Actilo to a coding agent as an MCP server. It also knows Codex, Claude Desktop, Cursor, Windsurf and Google Antigravity. `--remove` takes it out.
- Install with one line on Windows, macOS and Linux. The script checks the SHA-256 of the installer first.
- The **More** menu says when a new version is out. Actilo asks GitHub once a day and installs nothing by itself. Turn it off with `ACTILO_UPDATE_CHECK=off`.
- Actilo zooms into small text and icons. MCP clients can do the same with `zoom` in `desktop_snapshot`, and get that part without loss, to check a design.
- Actilo asks you when only you can decide, with answers to click. You can also type or say the answer.
- `drag` can go through many points in one stroke, to draw a curve or sign a form. On macOS and Linux it is drawn in separate straight parts.
- When a step does nothing, Actilo is told so and tries another way. It also notices when it goes back and forth. It stops after five tries.
- Actilo can propose a command line, or read and write a text file. You see all of it, and nothing happens before you allow it. Files that hold passwords or keys are refused. Turn it off with `ACTILO_COMMANDS=off`.
- On Windows, an MCP client works side by side with you. It has a window of its own and goes on while you use another one, also when its window is covered or minimized. It presses buttons without your mouse, waits for a pause to type, and gives back your window and your mouse. Click or type in its window, for example to sign in, and it goes on 5 seconds after you stop. Steps sent together take the focus once, so ten of them take seconds. When an app freezes, the agent is told so instead of waiting for it. `desktop_windows` lets it pick a window.
- Web pages of an MCP client open in a browser of its own, without your accounts. `ACTILO_AGENT_BROWSER=false` uses yours.
- The SDKs for TypeScript and Python can answer the questions of the agent, with `onQuestion` and `on_question`. This is version 0.2.0 of both.

### Changed
- Screenshots for MCP clients show the screen as it is, without the thin lines of the grid. `grid` in `desktop_snapshot` draws them.
- On Windows, moving the mouse no longer stops an MCP client. Esc twice does. `ACTILO_SHARE_DESKTOP=false` brings back the old way.
- The waves of light stay with the window of the agent: they go behind another window with it, and hide when it is minimized. Before, they stayed on the screen by themselves.
- Screenshots are 1280 pixels wide and scaled better, so small text stays readable. They cost more tokens than before.
- Long tasks cost less: older steps no longer carry the list of every control that was on the screen.
- A task can take 60 steps and 15 minutes, before 40 and 5. The clock stands still while Actilo waits for you.
- Behind an MCP client, a step that needs approval is refused at once. Before, it waited 30 seconds for nobody.

## 0.4.0 (1 January 2027)

### Security
- On macOS and Linux, a click on a control that Actilo cannot read now needs your approval, as on Windows. Before, a click by position on a button such as Send or Delete could go through without one: on Linux because no control was read, on macOS when reading failed or the window had many controls.
- On Linux, an error while typing no longer repeats the text that was typed.

### Added
- Actilo controls Wayland desktops: GNOME and KDE Plasma, through the desktop portal. Your desktop asks you once, shows that the screen is shared, and can end it at any time. Wayland now comes before X11. It was tested on GNOME 46 and Plasma 6.6, without a physical screen. It controls one monitor, and most clicks by position need your approval, because Wayland does not tell apps where windows are.
- On Wayland, Actilo can write text in any language, also when the keyboard layout does not have the characters. Such text goes through the clipboard, and text that you copied while Actilo runs is put back.
- On Linux, Actilo reads the buttons, fields and links of the window in front, so it can click them by name and see what is risky. It works with apps that support accessibility (AT-SPI2). For other apps, clicks need your approval.
- `ACTILO_TRUST_DESKTOP=true` allows clicks on controls that cannot be read, for a Linux desktop that holds nothing of value. The Docker sandbox sets it.

### Changed
- On macOS, Actilo reads up to 400 controls of a window, and deeper. Before, it stopped at 120.
- On a Linux desktop that Actilo cannot control, it says what is missing and stops. Before, it could open its demo desktop and look as if it worked.
- The release page holds one installer per system. The portable archives, `SHA256SUMS` and the `.sbom.json` files are gone. GitHub shows the SHA-256 of each file, and `gh attestation verify` checks that it was built from this repository.
- The Linux menu entry is now `io.github.actilo.desktop`, the name that desktops use to show which app asks for permission.

## 0.3.0 (29 December 2026)

### Added
- Live conversation: talk with Actilo and interrupt it while it works. Tap the microphone and choose **Live conversation**. It answers out loud, sees your screen when you speak, starts, changes and stops tasks, and tells you how they ended. Risky steps still need your click. It uses Gemini Live 1 through the Vercel AI Gateway (`AI_GATEWAY_API_KEY`), and turns off after 3 quiet minutes. Turn it off for good with `ACTILO_LIVE_MODEL=off`.
- Actilo checks its work before it says "done". After it acts, it takes a new screenshot and compares it with what you asked. If something is missing, it goes on. If it cannot confirm the result, the summary says so. This costs one more model call for most tasks; turn it off with `ACTILO_VERIFY_DONE=false`.

### Security
- Typing a command line into the Run box or the Start menu, such as `powershell -c ...` or `cmd`, now needs your approval, and is refused for MCP clients. Before, only `open powershell` did.

### Fixed
- When a model answers with something other than commands, Actilo tells it, and the model can correct itself. Before, it repeated the same answer until the run stopped.
- Scrolling at a point after a click no longer stops the run. Actilo took its own pointer move for yours.
- A run that uses all its steps is reported as stopped. Before, it was reported as completed.

## 0.2.0 (26 December 2026)

### Added
- On Windows, you see when an MCP client such as Claude Code, Codex or Cursor uses your computer: waves of light around the window it works in that react to each click, a cursor of its own that glides to each target, an outline on the control it is about to click, and a badge with the client's name, the current step and how to stop it. Typed text is never shown, and none of this appears in the screenshots the agent gets. Turn it off with `ACTILO_PRESENCE=false`.

### Fixed
- On Windows, Actilo sees all the controls of a window. Before, it stopped at 24 and did not look deep enough to see most buttons of a web page.
- MCP: `click_element` finds the control the agent chose, also when the window changed since the list, and refuses when it is gone. Before, the number could point at another control.
- On Windows, the list of controls is no longer empty when the computer is busy. Reading it had 250 ms, including the start of the helper.
- On Windows, the first list of controls has the right positions when the display is scaled (125% and more). Before, a click by position taken from that list missed its target.
- A run goes on when the model service is busy. Actilo tries up to three times, and Stop still works while it waits. Before, one busy answer ended the run.
- MCP: Actilo tells clients its real version. Before, it always said 1.0.0.

### Security
- The Gemini key is sent in a header and no longer in the address, where a connection error could show it. Gemini Live needs it in the address, so errors there no longer show it.
- On Windows, a click by position on a Send, Pay or Delete button deep inside a page now needs your approval, and is refused for MCP clients. Before, Actilo did not see such a button and clicked without asking.
- On Windows, when the controls of a window cannot be read, or not all of them, a click by position on an unknown spot needs your approval, and is refused for MCP clients. Before, it went through without the check for names such as Send or Delete.
- MCP: you can now stop `desktop_act`. Esc twice (Windows) or moving the mouse ends the call, also while the agent decides on the next one, the agent is told to ask you before it goes on, and new actions are refused for 10 seconds.

## 0.1.2 (24 December 2026)

### Fixed
- On Windows, Stop, double Esc and a mouse takeover now end text that is still being typed, and repeated key presses. Before, a long text kept going into whichever window had the focus ([#11](https://github.com/HosniBelfeki/actilo/issues/11)).
- On Windows, text typed into the Windows 11 Notepad no longer comes out as repeated and missing letters.
- MCP: `desktop_act` runs `wait` and relative `move`, and refuses commands it cannot run. Before, it reported them as executed.
- MCP: `desktop_annotate` returns an error on Linux and macOS, where the guide could not be seen. Before, it reported success.

### Changed
- MCP: every tool says when to use it, what it returns and what it refuses, and carries the standard behaviour hints (read-only, destructive).

## 0.1.1 (23 December 2026)

### Added
- **Install local voice** in the pill's More menu: spoken replies with Phonon on your CPU, with no Docker, Python or account. Optional 73 MB download, checked against fixed SHA-256 values, with progress, cancel and remove. Windows x64, macOS and Linux.

### Security
- The API refuses requests whose `Host` is an unknown domain name, which blocks DNS rebinding. To reach the HUD by a custom name, set `ACTILO_API_TOKEN` or add the origin to `ACTILO_ALLOWED_ORIGINS`.
- `actilo serve` listens on `127.0.0.1:8080` by default instead of all interfaces. Use `--listen :8080` with `ACTILO_API_TOKEN` to reach it from another computer.
- `open` needs approval for a shell or script with arguments (`bash -c ...`) and for any program with options. On Linux it takes one program name and refuses arguments.
- Clicks by position are checked against the named control under them, so clicking the middle of a Send button asks first.
- MCP clients pass the same checks as the agent, including the decision lane (French and Arabic labels).
- `shift+del` and `ctrl+alt+delete` are recognised like `shift+delete` and `ctrl+alt+del`.
- `actilo pilot` also warns when it is reachable from other computers without a token.

### Fixed
- `actilo pilot --listen` always uses the address you pass, including `127.0.0.1:8080`.
- Replies are spoken again when the speech server starts after Actilo, and the pill says so when the server does not answer. Before, Actilo stayed silent with no message.

### Changed
- The settings file created on first launch lists the voice and microphone settings (`ACTILO_TTS_VOICE`, `ACTILO_STT_URL`, `ACTILO_STT_MODEL`, `ACTILO_STT_API_KEY`). Existing files are not changed.
- The configuration tests no longer read the settings of the person running them.

## 0.1.0 (19 December 2026)

The first version. Work started on 14 December 2026.

### The agent
- Sees the screen, plans with the model you choose and acts: click, type, scroll, drag, open apps and links. The model writes one short command per line, and each line runs as soon as it arrives.
- Four modes: Drive, Background (your pointer is given back), Guide (points and explains, never acts) and Dry run (shows the plan, changes nothing). `--mode`, `ACTILO_MODE`, or the pill.
- Steering: type or say a new note while a task runs and the current turn is redirected.
- Instant shortcuts: simple requests in English and French ("scroll down", "new tab") run locally with no model call.
- Decision lane: an offline risk heuristic, or an optional fast model that fails closed.
- Routines: save a successful run from its trace and replay it later; every step passes the safety gate again.
- Runs cannot hang: a silent model ends the turn after 45 s (`ACTILO_STREAM_IDLE_TIMEOUT`), a task stops after 5 minutes (`ACTILO_RUN_TIMEOUT`), and the same steps repeated three times stop the run.

### Models
- OpenAI, Anthropic, Google Gemini and Gemini Live, OpenRouter, Vercel AI Gateway, Ollama, and an offline demo model. Each provider reads only its own key variable.
- Model picker in the pill with each provider's live model list; the choice is remembered in `~/.actilo/model.json` (never a key).
- DeepSeek V4.1 sometimes answers in its own tool-call markup (`<｜DSML｜ invoke ...>`); the commands inside are read and the wrapper lines ignored.

### Voice
- `actilo voice`: a local voice on the CPU for Windows, macOS and Linux. Kokoro-82M (int8, 88 MiB, Apache 2.0) behind the OpenAI speech API on 127.0.0.1:8880, run with uv. The model is downloaded once and checked against a pinned SHA-256. The server only answers loopback host names and refuses a public address unless `--allow-remote`.
- Replies are spoken sentence by sentence: the next sentence is synthesized while the current one plays.
- Spoken replies with Phonon, an on-device text-to-speech model that runs on the CPU (`docker compose --profile voice up -d tts`). Answers, approvals and errors are read aloud; secrets are masked first. Any OpenAI-compatible speech server works (`ACTILO_TTS_URL`, `ACTILO_TTS_VOICE`). `POST /api/speak`, `GET /api/speech`.
- Optional speech-to-text for the microphone (`ACTILO_STT_URL`): a spoken sentence is transcribed and handled like typed text, so voice works with models that cannot hear audio.

### Desktop (Windows)
- Actilo Pilot: a liquid-glass pill at the top of the screen and the Lens, a click-through layer that marks where Actilo is about to act. Ctrl+Shift+Space to talk, Esc twice to stop.
- The pill shows a status line under the field (what Actilo is doing, the step count and the elapsed time) and never writes into your text.
- On-screen labels are dark glass chips sized to their text, with a connector to the target. They stay on screen and never overlap each other or the Lens caption. The dashboard and the desktop share one renderer (`ui/src/core/marks.ts`).
- Apps open by the name you say: built-in apps, any Start menu app, programs on PATH or registered with Windows.
- Actilo's own windows are excluded from screen capture, so the model never sees them. The overlays stay one pixel shorter than the screen so the taskbar stays visible.
- `Start-Actilo.bat` starts Pilot without a console window; logs go to `~/.actilo/logs/pilot.log`.

### Desktop (macOS, preview)
- A macOS driver (`--driver macos`, picked automatically on a Mac). It uses only tools that ship with macOS: `screencapture` for the screen, JavaScript for Automation for Quartz mouse and keyboard events, System Events for shortcuts and the accessibility tree, and `open` for apps and links. No cgo and no extra install, so the binary cross-compiles from any OS.
- Retina displays: screenshot pixels are converted to screen points, so clicks land where the model points.
- Shortcuts follow your keyboard layout (cmd+a stays cmd+a on AZERTY), and typed text is pasted, so every language works. The clipboard is put back afterwards.
- The model reads the controls of the frontmost window (buttons, fields, menus), and password fields are redacted. `ACTILO_MAC_ELEMENTS=0` turns this off.
- `actilo doctor` checks Screen Recording and Accessibility and says how to grant them. Apps open by the name you say, in English, French or Arabic ("calculatrice", "réglages").
- The pill opens in a small Chrome, Edge or Brave app window (or your default browser). Global hotkeys and capture exclusion are Windows-only for now.

### Sandbox and integration
- Docker sandbox: a virtual Linux desktop (Xvfb, openbox) and the live dashboard, published on 127.0.0.1 only.
- Versioned protocol (`pkg/protocol`, `protocol/actilo-protocol.v1.json`), an MCP server (`actilo mcp`), a TypeScript SDK (`@actilo/sdk`) and a Python SDK (`actilo-sdk`).
- `actilo doctor`, `actilo models`, `actilo privacy`, and JSONL traces with `actilo replay`.

### Security
- Approval before risky steps: sending, deleting, paying, typing secrets, dangerous shortcuts, installers, scripts and shortcuts (`.exe`, `.msi`, `.vbs`, `.js`, `.hta`, `.lnk`...), and opening a shell or system tool (`powershell`, `cmd`, `regedit`, `wsl`...).
- Typed destructive commands need approval, including PowerShell forms (`Remove-Item -Recurse`, `irm ... | iex`, `reg delete`).
- macOS: opening Terminal, iTerm, Script Editor, Disk Utility or Keychain Access needs approval, as do AppleScript files, Automator workflows and installers (`.scpt`, `.workflow`, `.pkg`). Empty Trash and Force Quit shortcuts, and typed `diskutil erase`, `csrutil disable` or `osascript ... do shell script`, need approval too.
- `open` refuses link schemes (`ms-msdt:`, `search-ms:`, `file:`), which could skip the link allowlist.
- Egress allowlist: Actilo only contacts the model and speech hosts you configured.
- The dashboard API refuses cross-site browser requests and supports `ACTILO_API_TOKEN`. Traces redact secrets and are written with owner-only permissions.

### Install
- Windows setup programs (x64 and ARM64) with Start menu shortcuts, an optional PATH entry and a clean uninstall; a universal macOS app in a disk image; `.deb` and `.rpm` packages with a menu entry; portable archives for every platform. SHA-256 checksums for every download and a software bill of materials for each archive.
- Installed apps read `~/.actilo/.env`, created from a commented template on first launch. `actilo settings` opens it.

### Settings
- Every setting uses the `ACTILO_` prefix and can live in a `.env` file next to the binary or in the working folder. See `.env.example`.
