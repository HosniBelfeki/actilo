# @actilo/sdk

TypeScript client for the [Actilo](https://github.com/HosniBelfeki/actilo) engine. No runtime dependencies. Node 22+ and modern browsers.

```bash
npm install @actilo/sdk
```

```ts
import { Actilo } from "@actilo/sdk";

const actilo = new Actilo({ baseUrl: "http://127.0.0.1:8080", token: process.env.ACTILO_API_TOKEN });

// Live events
actilo.on("action", (ev) => console.log("ran", ev.command));
actilo.on("preview", (ev) => console.log("would run", ev.command, ev.message));

// Preview first, then decide approvals yourself
await actilo.setPreferences({ mode: "dry-run" });
const final = await actilo.runAndWait("archive last week's invoices", {
  onConfirm: (ev) => false, // every approval is denied unless you return true
});
console.log(final.message);
```

| Method | Endpoint |
| --- | --- |
| `health()`, `status()`, `readiness()`, `modes()`, `routines()` | GET |
| `run(goal)`, `steer(note)`, `stop()`, `reset()` | POST |
| `confirm(id, allow)`, `setPreferences({mode, speed})` | POST |
| `runRoutine(name)`, `instant(text)` | POST |
| `on(type, fn)`, `events()`, `connect()`, `close()` | WebSocket `/ws` |
| `runAndWait(goal, {onConfirm, timeoutMs})` | run + events |

HTTP errors throw `ActiloError` with `status` and `body`. Types for every message are exported from the package and follow [docs/PROTOCOL.md](https://github.com/HosniBelfeki/actilo/blob/main/docs/PROTOCOL.md).

## Develop

```bash
npm install
npm run typecheck
npm test        # Node's built-in test runner, no build step
npm run build   # emits dist/
```
