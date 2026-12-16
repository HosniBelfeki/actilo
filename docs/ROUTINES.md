# Routines

A routine is a named list of Actilo commands you can replay. It is usually captured from a run that worked.

```bash
actilo run --trace-dir traces "open the sales dashboard and filter to this quarter"
actilo routine save sales-q traces/run-1797437294136.jsonl
actilo routine list
actilo routine run sales-q            # add --mode dry-run to preview first
```

In the HUD, saved routines appear in the Routines panel with a Run button. Over the API: `GET /api/routines`, `POST /api/routines/run {name}`, or the WebSocket message `{type: "routine_run", name}`.

## Rules

- Names are 1 to 64 characters: lower-case letters, digits, `-` and `_`.
- At most 60 steps. Captions, `done`, `clear` and `confirm` lines are left out when capturing.
- A routine never stores a secret: any step with a detected secret or a redacted value is refused.
- Replay never bypasses anything. Each step gets a fresh screen capture, passes the active mode and the safety gate, and every approval is asked again. A denied or failed step ends the routine.
- Routines are stored as JSON in `~/.actilo/routines` (or `$ACTILO_HOME/routines`) with owner-only permissions.

Coordinates in a routine refer to the screen layout at capture time. Prefer `click_element` steps, and preview with `--mode dry-run` after layout changes.
