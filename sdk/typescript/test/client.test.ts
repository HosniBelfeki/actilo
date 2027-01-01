import { test } from "node:test";
import assert from "node:assert/strict";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { Actilo, ActiloError, type AgentEvent } from "../src/index.ts";

type Seen = { method: string; url: string; auth?: string; body: string };

async function withServer(
  handler: (req: IncomingMessage, res: ServerResponse, body: string) => void,
  fn: (base: string, seen: Seen[]) => Promise<void>,
): Promise<void> {
  const seen: Seen[] = [];
  const server = createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      seen.push({ method: req.method ?? "", url: req.url ?? "", auth: req.headers.authorization, body });
      handler(req, res, body);
    });
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const { port } = server.address() as AddressInfo;
  try {
    await fn(`http://127.0.0.1:${port}`, seen);
  } finally {
    await new Promise<void>((r) => server.close(() => r()));
  }
}

const json = (res: ServerResponse, status: number, value: unknown) => {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(value));
};

test("REST calls send JSON bodies and the bearer token", async () => {
  await withServer(
    (req, res) => json(res, req.url === "/api/run" ? 202 : 200, req.url === "/api/run" ? { status: "started", goal: "x" } : { ok: true }),
    async (base, seen) => {
      const dive = new Actilo({ baseUrl: base + "/", token: "test-token", WebSocket: undefined });
      const r = await dive.run("open the report");
      assert.equal(r.status, "started");
      await dive.setPreferences({ mode: "dry-run" });
      await dive.confirm("cfm-1", false);
      assert.deepEqual(seen.map((s) => s.url), ["/api/run", "/api/preferences", "/api/confirm"]);
      assert.ok(seen.every((s) => s.method === "POST" && s.auth === "Bearer test-token"));
      assert.deepEqual(JSON.parse(seen[0].body), { goal: "open the report" });
      assert.deepEqual(JSON.parse(seen[2].body), { confirm_id: "cfm-1", allow: false });
    },
  );
});

test("HTTP errors become ActiloError with the status", async () => {
  await withServer(
    (_req, res) => { res.writeHead(401); res.end("missing or wrong API token"); },
    async (base) => {
      const dive = new Actilo({ baseUrl: base });
      await assert.rejects(dive.health(), (err: unknown) => err instanceof ActiloError && err.status === 401);
    },
  );
});

test("empty goals are rejected locally", async () => {
  const dive = new Actilo({ fetch: (async () => { throw new Error("must not be called"); }) as typeof fetch });
  await assert.rejects(dive.run("   "));
});

// A minimal WebSocket stand-in that records the URL and lets the test push messages.
class FakeSocket extends EventTarget {
  static last: FakeSocket | undefined;
  readyState = 0;
  readonly url: string;
  constructor(url: string) {
    super();
    this.url = url;
    FakeSocket.last = this;
    queueMicrotask(() => { this.readyState = 1; this.dispatchEvent(new Event("open")); });
  }
  push(value: unknown) {
    const ev = new Event("message") as Event & { data: string };
    ev.data = JSON.stringify(value);
    this.dispatchEvent(ev);
  }
  send() {}
  close() { this.readyState = 3; this.dispatchEvent(new Event("close")); }
}

test("events are dispatched by type and the WS URL carries token and frames=0", async () => {
  const dive = new Actilo({ baseUrl: "http://127.0.0.1:9", token: "t", WebSocket: FakeSocket as unknown as typeof WebSocket });
  const got: string[] = [];
  dive.on("action", (ev) => got.push(`action:${ev.command}`));
  dive.on("*", (ev: AgentEvent) => got.push(`any:${ev.type}`));
  dive.on("snapshot", (s) => got.push(`snap:${s.state}`));
  await dive.connect();

  const sock = FakeSocket.last!;
  const url = new URL(sock.url);
  assert.equal(url.protocol, "ws:");
  assert.equal(url.pathname, "/ws");
  assert.equal(url.searchParams.get("token"), "t");
  assert.equal(url.searchParams.get("frames"), "0");

  sock.push({ type: "snapshot", state: "idle" });
  sock.push({ type: "agent_event", event: { type: "action", command: "click 1,2" } });
  sock.push("not json");
  assert.deepEqual(got, ["snap:idle", "action:click 1,2", "any:action"]);
  dive.close();
});

test("slashes at the end of the address are removed", () => {
  assert.equal(new Actilo({ baseUrl: "http://127.0.0.1:8080///" }).baseUrl, "http://127.0.0.1:8080");
  const began = performance.now();
  new Actilo({ baseUrl: `http://x${"/".repeat(50_000)}y` });
  assert.ok(performance.now() - began < 200);
});
