# Actilo protocol, version 1

Clients (the dashboard, the floating pill, the SDKs, your own tools) control the engine over HTTP on the address set by `--listen` (default `127.0.0.1:8080`). The machine-readable schema is [`protocol/actilo-protocol.v1.json`](../protocol/actilo-protocol.v1.json); the Go constants are in [`pkg/protocol`](../pkg/protocol/protocol.go).

## Authentication and origin

- Without `ACTILO_API_TOKEN`, the `Host` header must be a loopback name, an IP address, the listen host or the host of an origin in `ACTILO_ALLOWED_ORIGINS`. Other names get `403`.
- Browser requests to `/api/*` and `/ws` must come from the HUD's own origin, a loopback origin, or an origin listed in `ACTILO_ALLOWED_ORIGINS`. Requests without an `Origin` header (CLI, SDKs, scripts) pass this check.
- When `ACTILO_API_TOKEN` is set, send `Authorization: Bearer <token>`, or `?token=<token>` for WebSockets and the HUD page.
- `/healthz` and the static HUD files are always public.

## REST

| Method and path | Body | Reply |
| --- | --- | --- |
| `GET /healthz` | | `{ok, provider, driver, state}` |
| `GET /api/status` | | state, provider, model, capabilities, context, elements, overlays |
| `GET /api/readiness` | | readiness report (no key values) |
| `GET /api/modes` | | `[{id, label, acts}]` |
| `GET /api/routines` | | saved routines |
| `POST /api/run` | `{goal}` | `202 {status: "started" \| "steered"}`. A goal sent while a run is active steers it. |
| `POST /api/steer` | `{note}` | mid-flight correction |
| `POST /api/stop` | `{}` | stop and release keys |
| `POST /api/confirm` | `{confirm_id, allow}` | answer an approval request |
| `POST /api/preferences` | `{mode?, speed?}` | current `{mode, speed}` |
| `POST /api/reset` | `{}` | clear session memory and drawings |
| `POST /api/routines/run` | `{name}` | `202`, or `409` if a run is active |
| `POST /api/instant` | `{text}` | `{matched, plan}`. Matches only, runs nothing. |
| `POST /api/voice` | `{wav_b64}` | run a spoken request (16 kHz mono WAV) |
| `GET /api/providers` | | `{current, providers}`: which providers have a key, and where to create one (no key values) |
| `GET /api/models?provider=` | | the models that a provider offers |
| `POST /api/model` | `{provider, model}` | switch the model for the next task |
| `POST /api/key` | `{provider, key}` | check a key with its provider, save it in `~/.actilo/.env` and use it. From this computer only |
| `GET /api/update` | | `{current, latest, url}`; `latest` is empty when there is nothing newer |
| `GET /api/live` | WebSocket | a live conversation: binary messages are 16-bit mono PCM (16 kHz to Actilo, 24 kHz back), text messages are `{type, text}` with `ready`, `you`, `actilo`, `turn_end`, `interrupted` or `ended`. One at a time |
| `GET /api/events` | | Server-Sent Events, one JSON event per `data:` line |
| `POST /api/quit` | `{}` | Pilot only: stop the run and quit Actilo |

## WebSocket `/ws`

Add `?frames=0` to receive state without JPEG frames.

Client to engine: `{type, ...}` with `type` one of `run {goal}`, `steer {note}`, `prefs {mode, speed}`, `reset`, `stop`, `confirm {confirm_id, allow}`, `click {x, y}`, `routine_run {name}`, `audio_pcm {pcm_b64}`.

Engine to client:

- `snapshot`: `{protocol, state, mode, speed, provider, model, image?, context, elements, overlays}`
- `agent_event`: `{event: AgentEvent}`
- `ui_trigger`: `{kind}` (for example `toggle_listen` from the global hotkey)

## Agent events

| `type` | Meaning |
| --- | --- |
| `state` | Run state changed (`idle`, `running`, `awaiting_review`, `completed`, `stopped`, `error`) |
| `caption` | Short message for the user |
| `instant` | A local shortcut answered the request; `meta.lines` holds its commands |
| `action` | A command ran; `latency_ms` is its duration |
| `preview` | Dry run: the command that would have run, and whether it would ask first |
| `companion` | Actilo Lens update: `meta.state` (idle, listening, thinking, working, approval, dry_run, guide, error, done, handoff), `message` is the caption, `x`/`y` the target when `meta.has_target` is true |
| `confirm_request` | Approval needed; answer with `confirm` and the `confirm_id` |
| `question` | The agent asks the user something: `message` is the question, `meta.options` the answers to pick from (may be empty). Answer with `steer`. `question_closed` follows |
| `safety_blocked` | The gate or the mode refused a command |
| `frame` | A new observation was captured |
| `error`, `done` | Failure, or the final summary |

## Versioning

Adding an optional field keeps version 1. Removing, renaming or changing the meaning of a field needs version 2. Snapshots and the SSE `init` event carry `protocol: "1"`.
