<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/actilo-wordmark-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="brand/actilo-wordmark-light.svg">
    <img src="brand/actilo-wordmark-light.svg" alt="Actilo" width="300">
  </picture>
</h1>

<h3 align="center">Talk to your PC, it does the work</h3>

<p align="center">The open-source computer-use agent for Windows, macOS and Linux. It sees your screen, clicks and types for you, and asks before anything risky. Use any AI model, or connect Claude Code, Codex and Cursor over MCP.<br>
One Go binary. Any model. Four modes. Safety rules written in code, not in a prompt.</p>

<p align="center">
  <img src="https://img.shields.io/badge/version-0.5.0-C5F23A?labelColor=0E1014" alt="Version 0.5.0">
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0E1014" alt="Windows, macOS and Linux">
  <a href="https://github.com/HosniBelfeki/actilo/actions/workflows/ci.yml"><img src="https://github.com/HosniBelfeki/actilo/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.26%2B-0E1014?logo=go&logoColor=white" alt="Go 1.26+"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-0E1014" alt="MIT License"></a>
  <a href="docs/PROTOCOL.md"><img src="https://img.shields.io/badge/protocol-v1-0E1014" alt="Protocol v1"></a>
  <a href="sdk/typescript"><img src="https://img.shields.io/badge/SDK-TypeScript-3178C6?logo=typescript&logoColor=white" alt="TypeScript SDK"></a>
  <a href="sdk/python"><img src="https://img.shields.io/badge/SDK-Python-3776AB?logo=python&logoColor=white" alt="Python SDK"></a>
</p>

<p align="center"><b>5 MB on Windows · 10 MB on macOS · 4 MB on Linux.</b> One Go binary, no Python or Electron runtime.<br>
<a href="https://github.com/HosniBelfeki/actilo/releases/latest"><b>Download Actilo</b></a></p>

<p align="center">
  <a href="https://actilo.github.io/#story"><img src="docs/media/actilo-story.webp" width="900" alt="An illustrated 28-second story. At 5:58 PM the boss asks for the expense report before 6. You ask Actilo by voice. It copies three receipts into the sheet, adds the total, writes the email, asks for your approval, and sends it at 5:59."></a>
  <br>
  <sub>Three receipts, one expense report, one approval before it sends. An illustrated example with sample data.</sub>
</p>

<h3 align="center">See the agent work, and stop it any time</h3>

<p align="center">
  <a href="https://actilo.github.io"><img src="docs/media/actilo-mcp.webp" width="900" alt="Antigravity uses a browser through Actilo on Windows: it opens the four modes on actilo.github.io, then the GitHub page. Waves of light run around the browser window, the agent has its own cursor, and a badge names the agent and says how to stop it."></a>
  <br>
  <sub>Antigravity using Actilo as an MCP server on Windows. You see who is in control, and Esc twice stops it. Waiting time is cut.</sub>
</p>

<h3 align="center">A real session on Windows</h3>

<p align="center">
  <img src="docs/media/actilo-demo.gif" width="860" alt="Actilo in 23 seconds: a real session on Windows where you ask for 18 percent of 2,450 and a 15 percent tip on 89 dollars, and Actilo opens Calculator and answers 441 and 13.35; then the four modes (Drive, Background, Guide, Dry run) and the main features: any model, a local voice, approval before risky steps, Windows, macOS and Linux, an MCP server and SDKs, private by default.">
  <br>
  <sub>Actilo on its own, with no other agent: the session (shortened), the four modes and what you get.</sub>
</p>

<details>
<summary><b>More: both videos with sound, and the pill and the Lens</b></summary>
<br>

<p align="center">The story with sound, 28 seconds:</p>

https://github.com/user-attachments/assets/2da315ab-8879-476e-88b8-20f3a1ba329b

<p align="center">The full session with sound, 52 seconds:</p>

https://github.com/user-attachments/assets/a0566fb4-286e-46f7-91e4-3c19027297ef

<h3 align="center">The pill and the Lens</h3>

<p align="center">A small bar to talk or type, and a layer that marks exactly where Actilo is about to act.</p>

<p align="center">
  <img src="docs/media/actilo-pill-lens.gif" width="720" alt="Actilo exports a report as PDF: the request is typed into the pill, the orb spins while it plans, the Lens opens the File menu, clicks Export as PDF and then Export, and the pill ends on a lime check with a Saved toast.">
  <br>
  <sub>The pill and the Lens at work, drawn from Actilo's own UI styles on a sample app.</sub>
</p>

</details>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#why-actilo">Why Actilo</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#four-modes">Modes</a> ·
  <a href="#safety">Safety</a> ·
  <a href="#how-actilo-compares">Compare</a> ·
  <a href="#build-on-actilo">SDKs and MCP</a> ·
  <a href="docs/ARCHITECTURE.md">Architecture</a> ·
  <a href="https://actilo.github.io">Website</a>
</p>

---

## Why Actilo

Actilo sees your screen, understands what you ask, and acts: it clicks, types and scrolls while you watch. The model writes one short command per line, and each line runs as soon as it arrives, so the first action starts while the model is still writing. Speak or type a new note at any time to steer. Move the mouse or press Esc twice and it stops.

- **Tiny and self-contained.** A 5 MB Windows installer, a 10 MB macOS app and a 4 MB Linux package. One Go binary, with no Python, Node or Electron runtime on the machine that runs it.
- **Windows, macOS and Linux.** Native drivers for Windows (UI Automation) and macOS, Wayland (GNOME and KDE Plasma) and X11 on Linux, and a Docker sandbox to try it safely.
- **Talk to it.** The microphone works with the key you already have for OpenAI, Google Gemini, OpenRouter or Vercel. Replies are spoken by an on-device voice that runs on your CPU.
- **Live conversation.** Talk with Actilo and interrupt it while it works. See [Voice](#voice).
- **Any model.** OpenAI, Anthropic, Google Gemini, OpenRouter, Vercel AI Gateway, Ollama on your own machine, or the offline demo model.
- **Four modes.** Drive, Background, Guide and Dry run. See [Four modes](#four-modes).
- **Safety in code, not in the prompt.** Approval for risky steps, an egress allowlist, secret redaction, and a HUD that refuses cross-site requests.
- **It looks closer, asks, and tries another way.** Actilo zooms into small text, asks you when only you can decide, and changes its approach when a step does nothing.
- **Commands and files, with your OK.** For work that is slow to click, Actilo can propose a command line or a text file. You see all of it, and nothing runs before you allow it.
- **Instant shortcuts.** "Scroll down", "new tab", "go to example.com" run locally, with no model call.
- **Routines.** Save a successful run, replay it later. Every step passes the safety gate again.
- **Built to integrate.** A versioned protocol, an MCP server, and SDKs for TypeScript and Python.

## Quick start

**Install with one line.** On Windows, in PowerShell:

```powershell
irm https://actilo.github.io/install.ps1 | iex
```

On macOS and Linux:

```bash
curl -fsSL https://actilo.github.io/install.sh | sh
```

The script takes the installer from the latest release and checks its SHA-256 first. Read it before you run it: [install.ps1](site/install.ps1), [install.sh](site/install.sh).

**Or download** the installer for your system from the [latest release](https://github.com/HosniBelfeki/actilo/releases/latest):

| System | File | Size |
| --- | --- | --- |
| Windows 10 and 11 | `Actilo-Setup-<version>-x64.exe` (or `-arm64.exe`) | 5 MB |
| macOS 13 or later, Apple silicon and Intel | `Actilo-<version>-macOS-universal.dmg` | 10 MB |
| Ubuntu, Debian | `actilo_<version>_amd64.deb` (or `arm64`) | 4 MB |
| Fedora, RHEL, openSUSE | `actilo_<version>_amd64.rpm` (or `arm64`) | 4 MB |

**Add your model key.** On the first start the pill asks for it: pick a provider, paste the key, and Actilo checks it and is ready. The key stays on your computer, in `~/.actilo/.env`, and goes only to that provider. You can also edit that file with `actilo settings`.

GitHub shows the SHA-256 of every download, and `gh attestation verify <file> --repo HosniBelfeki/actilo` checks that it was built from this repository.

**Docker sandbox** (no Go toolchain, no API key): a virtual desktop plus the dashboard.

```bash
git clone https://github.com/HosniBelfeki/actilo.git
cd actilo
docker compose up --build
# open http://localhost:8095
```

**Windows desktop**: run Actilo Pilot on your real desktop. Start with Dry run: it shows what it would do and changes nothing.

```powershell
actilo doctor
actilo pilot --mode dry-run
```

With the installer, start Actilo from the Start menu (no console window). Pilot shows two things, both drawn with Microsoft Edge WebView2, which ships with Windows 11:

- **The pill**: a small frosted bar at the top of the screen (Windows acrylic, so your windows stay visible through it). Type or talk, pick the mode, approve or deny risky steps, stop. Drag it by the Actilo mark.
- **The Lens**: a click-through layer that marks exactly where Actilo is about to act, with a short caption. It is hidden while Actilo is idle.

Press **Ctrl+Shift+Space** to talk. Press **Esc twice** anywhere to stop. Quit from the pill's **⋯** menu; that also stops the engine. Logs go to `~/.actilo/logs/pilot.log`. Actilo's own windows are excluded from screen capture, so the model never sees them.

**macOS** (preview): the same Pilot on your Mac. Build it with Go, or cross-compile it from any OS (`GOOS=darwin GOARCH=arm64 go build ./cmd/actilo`).

```bash
actilo doctor
actilo pilot --mode dry-run
```

macOS asks for two permissions for the app you run Actilo from (Terminal, iTerm...): **Screen Recording** and **Accessibility**, in System Settings > Privacy & Security. Quit and reopen that app after you grant them. The first shortcut also asks to let it control System Events. `actilo doctor` tells you which one is missing. The pill opens in a small browser window; use its mic and stop buttons (the global hotkeys are Windows-only for now). Use **cmd** shortcuts: Actilo tells the model it is on a Mac.

**Pick a model**

```bash
actilo models                               # providers, key variables, default models
export ANTHROPIC_API_KEY=...                # or OPENAI_API_KEY, GEMINI_API_KEY, ...
actilo run --provider anthropic --mode dry-run "rename the report to final.pdf"
```

`actilo doctor` tells you what is missing and how to fix it. `actilo privacy` lists exactly what leaves your computer and where it goes.

## How it works

```mermaid
flowchart LR
    U["You: voice, text, steering"] --> I{"Instant shortcut?"}
    I -- yes --> G
    I -- no --> P["Planner model<br/>one command per line"]
    S["Screen: JPEG on a 0..1000 grid<br/>window title, accessibility tree"] --> P
    P -->|each line as it arrives| G["Mode check + safety gate"]
    D["Decision lane<br/>(can only add approvals)"] --> G
    G -->|allowed| E["Driver: Windows, macOS, Wayland, X11, sandbox"]
    G -->|risky| A["Your approval"] --> E
    E -->|screen settles| S
    U -.->|Esc Esc, mouse move| E
```

1. **See.** A compressed screenshot, the active window and the accessibility tree. Password fields are redacted, and all screen text is marked as untrusted data.
2. **Plan.** The model streams compact commands such as `click_element 4` or `type hello`.
3. **Check.** Each line passes the mode check and the safety gate. A fast decision lane gives a second opinion and can only add an approval, never remove one.
4. **Act.** The driver performs the step, waits for the screen to settle (perceptual hash, no fixed sleeps), and looks again.
5. **Confirm.** Before it reports a task as done, Actilo compares a new screenshot with what you asked. If something is missing it goes on, and if it cannot confirm the result it says so.

## Four modes

| Mode | What it does |
| --- | --- |
| **Drive** | Moves the pointer, clicks and types. Moving your mouse hands control back. |
| **Background** | Acts, then puts your pointer back where it was. Pointer-only moves are skipped. |
| **Guide** | Points, draws and explains. Never clicks or types. |
| **Dry run** | Plans on your real screen and shows where it would act. Nothing changes, and it tells you which steps would ask for approval. |

Set it with `--mode`, `ACTILO_MODE`, the HUD switch, or `setPreferences({ mode })` in the SDKs.

## Voice

Actilo can read its answers aloud with [Phonon](https://huggingface.co/gradium/phonon-31m-en), a small English text-to-speech model that runs on your CPU. Nothing you hear leaves your machine.

**In the app:** open the pill's **More** menu and choose **Install local voice**. It is optional: a 73 MB download, made only when you ask, with every file checked against a fixed SHA-256. It needs no Docker, Python or account, and **Remove local voice** deletes it. Available on Windows x64, macOS and Linux.

**With a speech server** (Docker, Windows on ARM, other voices or languages):

```bash
docker compose --profile voice up -d tts      # speech server on 127.0.0.1:8880
```

Then set `ACTILO_TTS_URL=http://127.0.0.1:8880/v1` (already in `.env.example`) and restart Actilo. Replies are spoken sentence by sentence, so Actilo starts talking while the rest is still being prepared. Pick a voice with `ACTILO_TTS_VOICE` (list them at `http://127.0.0.1:8880/v1/audio/voices`), and turn speech on or off from the pill's **More** menu.

| Model | License | Notes |
| --- | --- | --- |
| `hf://gradium/phonon-31m-en` (default) | Apache 2.0 | No account needed |
| `hf://gradium/phonon-40m-en` | CC BY-NC 4.0, no commercial use | Gated: accept the terms on Hugging Face, set `HF_TOKEN` |

Set `PHONON_MODEL` to switch. Any OpenAI-compatible speech server works the same way. While the local voice is installed, Actilo uses it instead of the server.

**Live conversation.** Talk with Actilo like on a call, and interrupt it while it works. Add `AI_GATEWAY_API_KEY`, tap the microphone in the pill and choose **Live conversation**. It answers out loud, sees your screen when you speak, starts, changes and stops tasks, and tells you how they ended. Steps such as Send, Pay and Delete still need your click: the voice cannot approve them.

While it is on, your microphone and a picture of the screen (when you speak, at most every 3 seconds) go to Gemini Live 1 through the Vercel AI Gateway, which bills the usage to your key. It turns off after 3 quiet minutes. `ACTILO_LIVE_MODEL=off` removes it.

**Microphone.** Tap it, say a task and pause. The provider of your model turns your voice into text: OpenAI, Google Gemini, OpenRouter or Vercel AI Gateway, with the same key. Claude cannot hear, so with an Anthropic key Actilo uses another provider that you added a key for. With Ollama, or any model on your own server, your voice is not sent anywhere: set `ACTILO_STT_URL` to an OpenAI-compatible `/audio/transcriptions` server.

## Safety

Actilo assumes the screen may try to trick the model. The checks run in code:

- **Approval** before clicking controls named Send, Pay, Delete, Publish, Submit and similar (English, French and Arabic), before dangerous shortcuts, installers and destructive shell commands, and before typing anything that looks like a key, token or card number.
- **Commands and files always ask.** Actilo shows the whole command or file name first, and no setting skips that. Files that hold passwords or keys are refused, and a command does not see your keys. `ACTILO_COMMANDS=off` turns the feature off.
- **Hard blocks** on `file:`, `javascript:` and other non-web URL schemes.
- **Egress allowlist.** Model clients can only reach the host you configured (plus loopback). Redirects are checked too. Add hosts with `ACTILO_EGRESS_ALLOW`.
- **Keys stay with their vendor.** A provider only reads its own key variable, so an OpenAI key is never sent to another vendor.
- **HUD protection.** The local API refuses cross-site browser requests, and `ACTILO_API_TOKEN` adds a token. Docker publishes the HUD on loopback only.
- **Redaction.** Traces and logs have secrets removed before they reach disk.
- **Takeover.** Esc twice, the Stop button, or moving the mouse stops the run and releases held keys. A Wayland desktop does not tell apps where the mouse is, so there you use the Stop button or end the screen sharing.

Details: [docs/SAFETY.md](docs/SAFETY.md). Report vulnerabilities privately: [SECURITY.md](SECURITY.md).

## How Actilo compares

Actilo is the open, local alternative to the computer-use agents that the big AI companies ship. The table compares what each one is and where it runs. It is not a score: see [Benchmarks](#benchmarks).

| | **Actilo** | OpenAI Skydive | Perplexity Personal Computer | Claude computer use (Anthropic) | Gemini computer use (Google) | Freefall |
| --- | --- | --- | --- | --- | --- | --- |
| What it is | Voice and screen agent for your desktop | Agent inside the ChatGPT desktop app | Agent inside the Perplexity app | Tool in the Claude API: your app runs the actions | Tool in the Gemini API: your app runs the actions | Voice and screen agent |
| Platforms | Windows 10 and 11; macOS 13 or later (preview); Linux (Wayland on GNOME and KDE Plasma, X11) and a Docker sandbox | macOS 26 or later; Windows 10 (2004) or later | macOS 15 or later; Windows 10 and 11 | Any environment you build | Any environment you build | macOS 14 or later; Windows and Linux in preview |
| Models | OpenAI, Anthropic, Gemini, OpenRouter, Vercel AI Gateway, Ollama (local) | OpenAI | Perplexity's choice; local models on Apple silicon | Claude | Gemini | OpenAI, Anthropic, Gemini, OpenRouter, DeepSeek, local |
| Download size | 5.3 MB Windows, 10.3 MB macOS, 4.1 MB Linux | Part of the ChatGPT app | Part of the Perplexity app | API, nothing to install | API, nothing to install | 30.9 MB Windows, 146.7 MB macOS, 77.6 MB Linux (includes on-device speech models) |
| Source code | Open, MIT | Closed | Closed | Closed (API) | Closed (API) | Open, MIT |
| Access | Free; your key or a local model | ChatGPT Pro or Business Premium | Perplexity account | API key | API key | Free; your key or a local model |
| Voice out | Phonon, on your CPU; Gemini Live 1 in a live conversation | Not stated | Not stated | Not stated | Not stated | Not stated |
| Sandbox to try it safely | Yes (Docker virtual desktop) | Not stated | Not stated | You build it | You build it | Not stated |
| Safety rules | In code, readable, tested | Not stated | Not stated | Your app decides | Prompt-injection detection option | Confirmation before risky steps |

"Not stated" means the vendor's documentation we checked does not cover it, not that the product lacks it. Sources, checked on 19 December 2026: [Skydive docs](https://learn.chatgpt.com/docs/features/skydive), [Perplexity Personal Computer help](https://www.perplexity.ai/help-center/en/articles/14659663-what-is-personal-computer), [Claude computer use tool](https://platform.claude.com/docs/en/agents-and-tools/tool-use/computer-use-tool), [Gemini computer use](https://aistudio.google.com/docs/computer-use), [Freefall](https://www.opensourcealternatives.to/item/freefall), [Freefall 0.3.0 release](https://github.com/walidboulanouar/freefall/releases/tag/v0.3.0). Products change quickly: open an issue if a cell is out of date.

### Benchmarks

Actilo has no published task-success score yet. We planned a benchmark for 0.2.0 and moved it: preparing it showed that Actilo missed most controls of complex windows, so 0.2.0 fixes that first. The plan is still to run a public computer-use benchmark (such as OSWorld) with several models and publish the full method, the traces and the results here, including failures. Until then, treat any comparison of how well these agents complete tasks as unmeasured.

## Build on Actilo

**TypeScript** ([sdk/typescript](sdk/typescript))

```ts
import { Actilo } from "@actilo/sdk";

const actilo = new Actilo({ baseUrl: "http://127.0.0.1:8080" });
await actilo.setPreferences({ mode: "dry-run" });
const result = await actilo.runAndWait("open the quarterly report", {
  onConfirm: (ev) => false, // deny risky steps unless you decide otherwise
});
console.log(result.message);
```

**Python** ([sdk/python](sdk/python), standard library only)

```python
from actilo_sdk import Actilo

actilo = Actilo("http://127.0.0.1:8080")
actilo.set_preferences(mode="guide")
print(actilo.run_and_wait("where is the export button?")["message"])
```

**MCP** for Claude Code, Codex, Cursor and other agents. One command adds Actilo, and `--remove` takes it out:

```bash
actilo connect claude-code     # or codex, claude-desktop, cursor, windsurf, antigravity
```

Add `--mode dry-run` to let the agent plan without touching anything. For any other client, put this in its settings:

```json
{
  "mcpServers": {
    "actilo": { "command": "actilo", "args": ["mcp", "--mode", "dry-run"] }
  }
}
```

**Work side by side (Windows).** The agent has a window of its own, and you go on in any other one. Switch apps, cover its window or minimize it: it keeps working behind yours.

- It presses buttons and links through the app, without your mouse and without your focus. To type, it waits until you pause, takes the focus for a moment, and gives back your window and your mouse.
- You can help in its window, for example to sign in. It waits until you have not clicked or typed there for 5 seconds.
- While you are elsewhere, its screenshots show only its own window, and nothing of yours.
- Web pages open in a browser of its own, with a separate profile that is not signed in to your accounts. `ACTILO_AGENT_BROWSER=false` uses your browser instead.
- Only **Esc twice** stops it. Moving the mouse does not. `ACTILO_SHARE_DESKTOP=false` brings back the old way, where the agent has the whole screen and the mouse stops it.

You always see who is in control: waves of light run around the agent's window and stay with it, also behind another window, the agent's own cursor glides to each target, and a badge names the client and the current step. After you stop it, it has to ask you before it goes on. The agent's screenshots contain none of this.

[![Actilo MCP server on Glama](https://glama.ai/mcp/servers/HosniBelfeki/actilo/badges/score.svg)](https://glama.ai/mcp/servers/HosniBelfeki/actilo)

Actilo is listed on [Glama](https://glama.ai/mcp/servers/HosniBelfeki/actilo), where you can browse its tools and check its quality score before you install it.

**Protocol.** REST, WebSocket and Server-Sent Events, described in [docs/PROTOCOL.md](docs/PROTOCOL.md) and [protocol/actilo-protocol.v1.json](protocol/actilo-protocol.v1.json).

## Commands

```text
actilo pilot     Floating pill, overlay and hotkeys on your desktop
actilo serve     Dashboard and REST/WebSocket API
actilo run       Run one task from the terminal
actilo connect   Add Actilo to Claude Code, Codex, Cursor and others
actilo mcp       MCP server on stdio
actilo routine   list | show | save <name> <trace.jsonl> | run <name> | delete
actilo doctor    What is missing, and how to fix it (--json for tools)
actilo models    Supported providers, key variables and default models
actilo privacy   What leaves this computer, and where it goes
actilo replay    Summarize a recorded trace
```

## The command language

The model writes one command per line, on a 0 to 1000 grid so it does not depend on screen resolution:

```text
say Switching the chart to bars
click_element 1
type Quarterly summary
press ctrl+s
confirm 10000 703,524 Send the report to the team
done Chart switched and report sent
```

Full reference: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#command-language).

## The desktop UI

The animation of the pill and the Lens is near the top of this page.

The pill, the Lens layer and the dashboard are written in TypeScript (`ui/src`) and compiled into `internal/hud/static/js`, which is embedded in the binary. No Node.js is needed to run Actilo; you need it only to change the UI:

```bash
cd ui && npm install && npm run build
```

On Windows, `internal/desktop` hosts the pages in frameless WebView2 windows: the pill gets Windows acrylic behind it, the Lens layer is transparent and click-through. If WebView2 is missing, Pilot opens the pill in a browser window instead. On macOS the pill opens in a small Chrome, Edge or Brave app window, or in your default browser. The Lens design and its ten states: [site/companion.html](site/companion.html).

## Project layout

<details>
<summary>Where things live</summary>

```text
cmd/actilo        CLI entry point
internal/agent    Streaming see, plan, check, act loop
internal/modes    Drive, Background, Guide, Dry run
internal/instant  Local shortcuts with no model call
internal/decide   Fast decision lane (offline heuristic or any OpenAI-compatible model)
internal/safety   Safety gate
internal/egress   Host allowlist for model traffic
internal/redact   Secret redaction for traces and logs
internal/routine  Saved, replayable step lists
internal/readiness  doctor checks
internal/driver   Windows (UIA), macOS, Wayland, X11 and sandbox drivers
internal/hud      Dashboard, REST, SSE and WebSocket API (serves the UI)
internal/desktop  Windows pill and Lens layer (WebView2, acrylic, click-through)
ui                TypeScript source of the pill, Lens and dashboard
internal/mcp      MCP server
pkg/protocol      Public protocol types
sdk/typescript    @actilo/sdk
sdk/python        actilo-sdk
site              Project website (GitHub Pages)
brand             Logo, icons and brand guide
```

</details>

## Roadmap

- More than one monitor, and window switching.
- A public computer-use benchmark (such as OSWorld) with several models, with the method, traces and results published here.
- A native macOS pill and global hotkeys on macOS.
- The native pill and global hotkeys on Linux, and more than one monitor on Wayland.

Ideas and votes are welcome in [issues](https://github.com/HosniBelfeki/actilo/issues).

## Contributing

Pull requests are welcome: drivers (a native pill on macOS and Linux), providers, safety rules, instant shortcuts in more languages, and SDK improvements. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT. See [LICENSE](LICENSE).

<p align="center"><sub>If Actilo is useful to you, a star helps other developers find it.</sub></p>
