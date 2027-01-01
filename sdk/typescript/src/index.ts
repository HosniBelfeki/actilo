// @actilo/sdk: a small, dependency-free client for the Actilo engine.
// Works in Node 22+ and browsers (global fetch and WebSocket).

import type {
  AgentEvent,
  Health,
  InstantPlan,
  ModeInfo,
  Preferences,
  Readiness,
  Routine,
  RunState,
  Snapshot,
} from "./protocol.ts";

export * from "./protocol.ts";

export interface ActiloOptions {
  /** Engine address. Default http://127.0.0.1:8080. */
  baseUrl?: string;
  /** API token, when the engine runs with ACTILO_API_TOKEN. */
  token?: string;
  /** Receive live JPEG frames in snapshots. Default false (lighter). */
  frames?: boolean;
  /** Custom fetch (tests, proxies). */
  fetch?: typeof fetch;
  /** Custom WebSocket constructor (tests, older runtimes). */
  WebSocket?: typeof WebSocket;
}

/** Error raised for non-2xx HTTP replies. */
export class ActiloError extends Error {
  readonly status: number;
  readonly body: string;
  constructor(message: string, status: number, body: string) {
    super(message);
    this.name = "ActiloError";
    this.status = status;
    this.body = body;
  }
}

export type Listener<T> = (value: T) => void;

const TERMINAL: ReadonlySet<RunState> = new Set<RunState>(["completed", "stopped", "error"]);

export class Actilo {
  readonly baseUrl: string;
  readonly #token: string;
  readonly #frames: boolean;
  readonly #fetch: typeof fetch;
  readonly #WS: typeof WebSocket | undefined;
  #ws: WebSocket | undefined;
  #opening: Promise<void> | undefined;
  readonly #listeners = new Map<string, Set<Listener<any>>>();

  constructor(options: ActiloOptions = {}) {
    let base = options.baseUrl ?? "http://127.0.0.1:8080";
    while (base.endsWith("/")) base = base.slice(0, -1);
    this.baseUrl = base;
    this.#token = options.token ?? "";
    this.#frames = options.frames ?? false;
    const f = options.fetch ?? globalThis.fetch;
    if (!f) throw new Error("Actilo: no fetch implementation available");
    this.#fetch = f.bind(globalThis);
    this.#WS = options.WebSocket ?? globalThis.WebSocket;
  }

  // ---------------------------------------------------------------- REST

  async #request<T>(path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (this.#token) headers.Authorization = `Bearer ${this.#token}`;
    const init: RequestInit = { headers };
    if (body !== undefined) {
      init.method = "POST";
      headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    const res = await this.#fetch(this.baseUrl + path, init);
    const text = await res.text();
    if (!res.ok) {
      throw new ActiloError(`Actilo ${path}: HTTP ${res.status} ${text.trim()}`, res.status, text);
    }
    return (text ? JSON.parse(text) : undefined) as T;
  }

  health(): Promise<Health> { return this.#request("/healthz"); }
  status(): Promise<Record<string, unknown>> { return this.#request("/api/status"); }
  readiness(): Promise<Readiness> { return this.#request("/api/readiness"); }
  modes(): Promise<ModeInfo[]> { return this.#request("/api/modes"); }
  routines(): Promise<Routine[]> { return this.#request("/api/routines"); }

  /** Ask how a request would be answered locally, without running anything. */
  instant(text: string): Promise<InstantPlan> { return this.#request("/api/instant", { text }); }

  /** Start a task. While a task runs, a new goal steers it instead. */
  run(goal: string): Promise<{ status: "started" | "steered"; goal: string }> {
    if (!goal.trim()) return Promise.reject(new Error("goal is required"));
    return this.#request("/api/run", { goal });
  }

  steer(note: string): Promise<unknown> { return this.#request("/api/steer", { note }); }
  stop(): Promise<unknown> { return this.#request("/api/stop", {}); }
  reset(): Promise<unknown> { return this.#request("/api/reset", {}); }
  runRoutine(name: string): Promise<unknown> { return this.#request("/api/routines/run", { name }); }

  confirm(confirmId: string, allow: boolean): Promise<unknown> {
    return this.#request("/api/confirm", { confirm_id: confirmId, allow });
  }

  setPreferences(prefs: Preferences): Promise<unknown> {
    return this.#request("/api/preferences", prefs);
  }

  // ----------------------------------------------------------- live events

  /** Subscribe to an event type ("action", "confirm_request", "done", ...),
   *  "snapshot", or "*" for every agent event. Returns an unsubscribe function. */
  on(type: "snapshot", fn: Listener<Snapshot>): () => void;
  on(type: string, fn: Listener<AgentEvent>): () => void;
  on(type: string, fn: Listener<any>): () => void {
    let set = this.#listeners.get(type);
    if (!set) this.#listeners.set(type, (set = new Set()));
    set.add(fn);
    void this.connect().catch((err) => this.#emit("error", { ts: new Date().toISOString(), type: "error", message: String(err) }));
    return () => set!.delete(fn);
  }

  #emit(type: string, value: unknown): void {
    for (const key of [type, "*"]) {
      if (key === "*" && type === "snapshot") continue;
      for (const fn of this.#listeners.get(key) ?? []) {
        try { fn(value); } catch { /* a listener error must not break the stream */ }
      }
    }
  }

  /** Open the WebSocket. Safe to call more than once. */
  connect(): Promise<void> {
    if (this.#ws && this.#ws.readyState <= 1) return this.#opening ?? Promise.resolve();
    if (!this.#WS) return Promise.reject(new Error("Actilo: no WebSocket implementation available"));
    const url = new URL(this.baseUrl.replace(/^http/, "ws") + "/ws");
    if (!this.#frames) url.searchParams.set("frames", "0");
    if (this.#token) url.searchParams.set("token", this.#token);
    const ws = new this.#WS(url.toString());
    this.#ws = ws;
    this.#opening = new Promise<void>((resolve, reject) => {
      ws.addEventListener("open", () => resolve(), { once: true });
      ws.addEventListener("error", () => reject(new Error(`Actilo: cannot connect to ${url.origin}`)), { once: true });
    });
    ws.addEventListener("message", (ev: MessageEvent) => this.#onMessage(ev.data));
    ws.addEventListener("close", () => { this.#ws = undefined; this.#opening = undefined; });
    return this.#opening;
  }

  #onMessage(data: unknown): void {
    let msg: any;
    try { msg = JSON.parse(typeof data === "string" ? data : String(data)); } catch { return; }
    if (msg?.type === "snapshot") this.#emit("snapshot", msg);
    else if (msg?.type === "agent_event" && msg.event) this.#emit(msg.event.type, msg.event);
    else if (msg?.type === "ui_trigger") this.#emit("ui_trigger", msg);
  }

  /** Close the WebSocket. */
  close(): void {
    this.#ws?.close();
    this.#ws = undefined;
  }

  /** Async iterator over every agent event. */
  async *events(signal?: AbortSignal): AsyncGenerator<AgentEvent> {
    const queue: AgentEvent[] = [];
    let wake: (() => void) | undefined;
    const off = this.on("*", (ev) => { queue.push(ev); wake?.(); });
    try {
      while (!signal?.aborted) {
        if (queue.length === 0) {
          await new Promise<void>((r) => {
            wake = r;
            signal?.addEventListener("abort", () => r(), { once: true });
          });
          wake = undefined;
        }
        while (queue.length) yield queue.shift()!;
      }
    } finally {
      off();
    }
  }

  /** Run a goal and resolve with the final event (done, stopped or error).
   *  Confirmation requests are passed to onConfirm; without it they are denied.
   *  Questions are passed to onQuestion, which returns the answer. */
  async runAndWait(
    goal: string,
    opts: {
      timeoutMs?: number;
      onConfirm?: (ev: AgentEvent) => boolean | Promise<boolean>;
      onQuestion?: (ev: AgentEvent) => string | Promise<string>;
    } = {},
  ): Promise<AgentEvent> {
    await this.connect();
    return new Promise<AgentEvent>((resolve, reject) => {
      const offs: Array<() => void> = [];
      const finish = (fn: () => void) => { offs.forEach((o) => o()); clearTimeout(timer); fn(); };
      const timer = setTimeout(() => finish(() => reject(new Error("Actilo: timed out waiting for the run to finish"))), opts.timeoutMs ?? 15 * 60_000);
      offs.push(this.on("done", (ev) => finish(() => resolve(ev))));
      offs.push(this.on("state", (ev) => {
        if (ev.state && ev.state !== "completed" && TERMINAL.has(ev.state)) finish(() => resolve(ev));
      }));
      offs.push(this.on("confirm_request", async (ev) => {
        let allow = false;
        try { allow = opts.onConfirm ? await opts.onConfirm(ev) : false; } catch { allow = false; }
        if (ev.confirm_id) await this.confirm(ev.confirm_id, allow).catch(() => undefined);
      }));
      offs.push(this.on("question", async (ev) => {
        let answer = "";
        try { answer = opts.onQuestion ? await opts.onQuestion(ev) : ""; } catch { answer = ""; }
        await this.steer(answer || NO_ANSWER).catch(() => undefined);
      }));
      this.run(goal).catch((err) => finish(() => reject(err)));
    });
  }
}

const NO_ANSWER = "Nobody can answer here. Take the choice that can be undone, or stop and say what has to be decided.";

export default Actilo;
