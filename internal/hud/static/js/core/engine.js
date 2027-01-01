// Engine client shared by the pill, the Lens layer and the HUD. Talks to the
// Actilo engine that served the page (same origin). Protocol: docs/PROTOCOL.md.
export const MODES = [
    { id: "drive", label: "Drive", hint: "Moves the pointer, clicks and types" },
    { id: "background", label: "Background", hint: "Acts, then gives your pointer back" },
    { id: "guide", label: "Guide", hint: "Points and explains, never acts" },
    { id: "dry-run", label: "Dry run", hint: "Shows what it would do, changes nothing" },
];
/** Reads the API token once: from ?token=, then from this tab's session storage. */
function readToken() {
    const params = new URLSearchParams(location.search);
    const fromUrl = params.get("token");
    if (fromUrl) {
        sessionStorage.setItem("actilo-token", fromUrl);
        params.delete("token");
        const rest = params.toString();
        history.replaceState(null, "", location.pathname + (rest ? `?${rest}` : ""));
        return fromUrl;
    }
    return sessionStorage.getItem("actilo-token") ?? "";
}
export class Engine {
    token = readToken();
    ws;
    retry = 600;
    handlers = new Map();
    connected = false;
    frames;
    constructor(frames = false) {
        this.frames = frames;
    }
    get isConnected() {
        return this.connected;
    }
    /** Subscribe to an agent event type, "snapshot", "ui_trigger", "connection" or "*". */
    on(type, fn) {
        let set = this.handlers.get(type);
        if (!set)
            this.handlers.set(type, (set = new Set()));
        set.add(fn);
        return () => set.delete(fn);
    }
    emit(type, value) {
        for (const fn of this.handlers.get(type) ?? []) {
            try {
                fn(value);
            }
            catch (err) {
                console.error(err);
            }
        }
        if (type !== "snapshot" && type !== "connection" && type !== "ui_trigger" && type !== "overlays") {
            for (const fn of this.handlers.get("*") ?? []) {
                try {
                    fn(value);
                }
                catch (err) {
                    console.error(err);
                }
            }
        }
    }
    connect() {
        const proto = location.protocol === "https:" ? "wss:" : "ws:";
        const url = new URL(`${proto}//${location.host}/ws`);
        if (!this.frames)
            url.searchParams.set("frames", "0");
        if (this.token)
            url.searchParams.set("token", this.token);
        const ws = new WebSocket(url);
        this.ws = ws;
        ws.addEventListener("open", () => {
            this.retry = 600;
            this.connected = true;
            this.emit("connection", true);
        });
        ws.addEventListener("message", (ev) => {
            let msg;
            try {
                msg = JSON.parse(String(ev.data));
            }
            catch {
                return;
            }
            if (msg?.type === "snapshot")
                this.emit("snapshot", msg);
            else if (msg?.type === "overlays")
                this.emit("overlays", msg.overlays ?? []);
            else if (msg?.type === "agent_event" && msg.event)
                this.emit(msg.event.type, msg.event);
            else if (msg?.type === "ui_trigger")
                this.emit("ui_trigger", msg.kind);
        });
        ws.addEventListener("close", () => {
            if (this.connected)
                this.emit("connection", false);
            this.connected = false;
            setTimeout(() => this.connect(), this.retry);
            this.retry = Math.min(this.retry * 1.7, 6000);
        });
    }
    send(msg) {
        if (this.ws?.readyState !== WebSocket.OPEN)
            return false;
        this.ws.send(JSON.stringify(msg));
        return true;
    }
    async api(path, body) {
        const headers = { Accept: "application/json" };
        if (this.token)
            headers.Authorization = `Bearer ${this.token}`;
        const init = { headers };
        if (body !== undefined) {
            init.method = "POST";
            headers["Content-Type"] = "application/json";
            init.body = JSON.stringify(body);
        }
        const res = await fetch(path, init);
        if (!res.ok)
            throw new ApiError(path, res.status, await errorText(res));
        const text = await res.text();
        return (text ? JSON.parse(text) : undefined);
    }
    run(goal) { return this.send({ type: "run", goal }); }
    steer(note) { return this.send({ type: "steer", note }); }
    stop() { return this.send({ type: "stop" }); }
    confirm(id, allow) { return this.send({ type: "confirm", confirm_id: id, allow }); }
    setMode(mode) { return this.send({ type: "prefs", mode }); }
    setSpeed(speed) { return this.send({ type: "prefs", speed }); }
    runRoutine(name) { return this.send({ type: "routine_run", name }); }
}
/** A refused request. detail is the engine's own sentence for the user, if any. */
export class ApiError extends Error {
    status;
    detail;
    constructor(path, status, detail) {
        super(`${path}: HTTP ${status}`);
        this.status = status;
        this.detail = detail;
    }
}
async function errorText(res) {
    try {
        const body = JSON.parse(await res.text());
        return typeof body.error === "string" ? body.error : "";
    }
    catch {
        return "";
    }
}
/** Normalizes legacy mode names ("act") to the current ones. */
export function normalizeMode(m) {
    if (m === "act" || !m)
        return "drive";
    return (MODES.some((x) => x.id === m) ? m : "drive");
}
