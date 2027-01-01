// Actilo HUD: the browser dashboard (actilo serve). Live screen, Lens,
// approvals, readiness, routines and a timeline of every step.

import { ApiError, Engine, MODES, normalizeMode, type AgentEvent, type Mode, type Snapshot } from "../core/engine.ts";
import { Lens } from "../core/lens.ts";
import { Marks, type Mark } from "../core/marks.ts";
import { Speaker } from "../core/speaker.ts";
import { $, h } from "../core/dom.ts";
import { Voice } from "../core/voice.ts";

const engine = new Engine(true);
const voice = new Voice();

const stage = $("stage");
const screen = $("screen") as HTMLImageElement;
const empty = $("stage-empty");
const lens = new Lens(stage, { x: 0.5, y: 0.5 });
const marks = new Marks(stage, {
  avoid: () => lens.state === "idle" ? [] : [".gl-caption", ".gl-lens"]
    .map((sel) => lens.root.querySelector(sel)?.getBoundingClientRect())
    .filter((r): r is DOMRect => Boolean(r)),
});
// The dashboard stays quiet unless you turn speech on (the desktop pill speaks).
const speaker = new Speaker(engine, false);
const speakBtn = $("speak") as HTMLButtonElement;

const form = $("command") as HTMLFormElement;
const input = $("goal") as HTMLInputElement;
const stopBtn = $("stop") as HTMLButtonElement;
const micBtn = $("mic") as HTMLButtonElement;
const stateBadge = $("state");
const providerBadge = $("provider");
const driverBadge = $("driver");
const modeGroup = $("modes");
const speedGroup = $("speeds");
const confirmCard = $("confirm");
const confirmReason = $("confirm-reason");
const confirmCmd = $("confirm-cmd");
const questionCard = $("question");
const ctxBox = $("context");
const readyList = $("readiness");
const routineList = $("routines");
const elementList = $("elements");
const timeline = $("timeline");

let confirmId: string | null = null;
let running = false;
let lastEsc = 0;

// ------------------------------------------------------------ controls

for (const m of MODES) {
  const b = h("button", { type: "button", role: "radio", "aria-checked": "false", "data-mode": m.id, title: m.hint, text: m.label });
  b.addEventListener("click", () => { engine.setMode(m.id); checkMode(m.id); });
  modeGroup.append(b);
}
for (const s of ["fast", "balanced", "deliberate"] as const) {
  const b = h("button", { type: "button", role: "radio", "aria-checked": String(s === "balanced"), "data-speed": s, text: s[0].toUpperCase() + s.slice(1) });
  b.addEventListener("click", () => { engine.setSpeed(s); checkSpeed(s); });
  speedGroup.append(b);
}

function checkMode(m: Mode): void {
  modeGroup.querySelectorAll("button").forEach((b) => b.setAttribute("aria-checked", String(b.dataset.mode === m)));
  document.body.dataset.mode = m;
}
function checkSpeed(s: string): void {
  speedGroup.querySelectorAll("button").forEach((b) => b.setAttribute("aria-checked", String(b.dataset.speed === s)));
}

// Requests to try. The simulated desktop has a chart and an email to play with.
const EXAMPLES = {
  sandbox: [
    ["Point, no click", "Where is the Bar Chart and Dark Mode control?"],
    ["Bar chart, legend below", "Switch to bar chart and put the legend below"],
    ["Send email (asks first)", "Send an email update to the team"],
  ],
  desktop: [
    ["Use the calculator", "Open the calculator and work out 18% of 2,450"],
    ["Write a note", "Open a text editor and write a short shopping list"],
    ["Explain my screen", "Tell me what is on my screen, without clicking anything"],
  ],
} as const;
let examplesFor = "";

function showExamples(driver: string): void {
  const kind = driver.startsWith("mock") ? "sandbox" : "desktop";
  if (kind === examplesFor) return;
  examplesFor = kind;
  $("examples").replaceChildren(h("span", { class: "examples-label", text: "Try" }), ...EXAMPLES[kind].map(([label, goal]) => {
    const b = h("button", { class: "chip", type: "button", title: goal, text: label });
    b.addEventListener("click", () => engine.run(goal));
    return b;
  }));
}

/** True when the picture of the screen would show this page, and in it itself. */
function showsItself(activeWindow: string): boolean {
  const s = window.screen as Screen & { availLeft?: number; availTop?: number };
  const mainDisplay = Math.abs(s.availLeft ?? 0) < 200 && Math.abs(s.availTop ?? 0) < 200; // Actilo sees only that one
  return mainDisplay && document.visibilityState === "visible" && activeWindow.startsWith(document.title);
}

form.addEventListener("submit", (e) => {
  e.preventDefault();
  const g = input.value.trim();
  if (!g) return;
  running ? engine.steer(g) : engine.run(g);
  input.value = "";
});
stopBtn.addEventListener("click", () => engine.stop());
$("allow").addEventListener("click", () => answer(true));
$("deny").addEventListener("click", () => answer(false));

window.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (confirmId) answer(false);
  const now = Date.now();
  if (now - lastEsc < 650) engine.stop();
  lastEsc = now;
});

stage.addEventListener("click", (e) => {
  if (stage.classList.contains("is-self")) return;
  const r = stage.getBoundingClientRect();
  engine.send({ type: "click", x: Math.round(((e.clientX - r.left) / r.width) * 1000), y: Math.round(((e.clientY - r.top) / r.height) * 1000) });
});

micBtn.addEventListener("click", async () => {
  if (voice.active) { voice.stop(); return; }
  micBtn.classList.add("is-on");
  lens.setState("listening", "Listening");
  await voice.start({
    onLevel: () => undefined,
    onTranscript: (t, final) => { input.value = t; if (final && t) { engine.run(t); input.value = ""; } },
    onAudio: (wav) => void engine.api("/api/voice", { wav_b64: wav })
      .catch((err) => lens.setState("error", (err instanceof ApiError && err.detail) || "I could not hear that. Try again.")),
    onEnd: () => { micBtn.classList.remove("is-on"); if (lens.state === "listening") lens.setState("idle"); },
  });
});

function answer(allow: boolean): void {
  if (confirmId) engine.confirm(confirmId, allow);
  confirmId = null;
  confirmCard.hidden = true;
}

// ------------------------------------------------------------ engine

engine.on("connection", (up: boolean) => {
  document.body.classList.toggle("offline", !up);
  if (!up) empty.textContent = "Reconnecting to the Actilo engine…";
});

engine.on("snapshot", (s: Snapshot) => {
  const self = showsItself(s.context?.active_window ?? "");
  stage.classList.toggle("is-self", self);
  if (self) {
    empty.textContent = "Your screen shows here when you go to another window.";
    empty.hidden = false;
  } else if (s.image) {
    screen.src = `data:image/jpeg;base64,${s.image}`;
    empty.hidden = true;
  }
  if (s.context) showExamples(s.context.driver_name || "");
  providerBadge.textContent = s.provider || "mock";
  driverBadge.textContent = s.context?.driver_name || "auto";
  setState(s.state);
  checkMode(normalizeMode(s.mode));
  if (s.speed) checkSpeed(s.speed);
  const c = s.context;
  if (c) {
    ctxBox.replaceChildren(row("Window", c.active_window || "(none)"), row("Screen", `${c.screen_width} × ${c.screen_height}`), row("Model", s.model || "-"));
    if (lens.state === "idle" && c.screen_width > 0) lens.moveTo(c.cursor_x / c.screen_width, c.cursor_y / c.screen_height);
  }
  if (s.elements) renderElements(s.elements);
  marks.set(s.overlays as Mark[] | undefined);
});

engine.on("*", (ev: AgentEvent) => {
  if (ev.state) setState(ev.state);
  switch (ev.type) {
    case "companion": {
      const st = String(ev.meta?.state ?? "idle") as Parameters<Lens["setState"]>[0];
      if (ev.meta?.has_target && typeof ev.x === "number" && typeof ev.y === "number") lens.moveTo(ev.x / 1000, ev.y / 1000);
      lens.setState(st, ev.message ?? "");
      if (st === "approval" && !ev.message?.startsWith("Question")) lens.countdown(30000);
      return;
    }
    case "confirm_request":
      void speaker.say(ev.message ? `Approval needed. ${ev.message}` : "Approval needed.");
      confirmId = ev.confirm_id ?? null;
      confirmReason.textContent = ev.message || "This step needs your approval.";
      confirmCmd.textContent = ev.command ?? "";
      confirmCard.hidden = false;
      // Enter must not approve a command that nobody read.
      ($(/^(run|read|write)\b/.test(ev.command ?? "") ? "deny" : "allow") as HTMLButtonElement).focus();
      break;
    case "question":
      showQuestion(ev);
      break;
    case "question_closed":
      questionCard.hidden = true;
      return;
    case "action":
      if (/^(click|doubleclick|rightclick|click_element)\b/.test(ev.command ?? "")) lens.press();
      break;
    case "done":
      confirmCard.hidden = true;
      if (ev.message) void speaker.say(ev.message);
      break;
    case "frame":
      return;
  }
  addTimeline(ev);
});

function setState(st: string): void {
  running = st === "running" || st === "awaiting_review";
  stateBadge.textContent = st.replace("_", " ");
  stateBadge.dataset.state = st;
  stopBtn.disabled = !running;
  input.placeholder = running ? "Type to steer the running task" : "Ask Actilo to do something";
  if (!running) confirmCard.hidden = questionCard.hidden = true;
}

/** A question from the agent: pick an answer, or type one in the field below. */
function showQuestion(ev: AgentEvent): void {
  void speaker.say(ev.message ?? "");
  const options = (Array.isArray(ev.meta?.options) ? ev.meta.options : []).map((o) => {
    const b = h("button", { class: "btn", text: String(o) });
    b.addEventListener("click", () => engine.steer(String(o)));
    return b;
  });
  questionCard.replaceChildren(
    h("div", { class: "confirm-title", text: ev.message ?? "" }),
    h("div", { class: "confirm-reason", text: options.length ? "Pick one, or type another answer below." : "Type your answer below." }),
    h("div", { class: "confirm-actions" }, ...options));
  questionCard.hidden = false;
  input.placeholder = "Type your answer";
  input.focus();
}

function row(k: string, v: string): HTMLElement {
  return h("div", { class: "kv" }, h("span", { text: k }), h("b", { text: v }));
}

const LABELS: Record<string, string> = {
  state: "State", caption: "Says", action: "Did", preview: "Would do", instant: "Instant",
  confirm_request: "Asked", question: "Asks", safety_blocked: "Blocked", error: "Error", done: "Done",
};

function addTimeline(ev: AgentEvent): void {
  const tag = h("span", { class: `tag tag-${ev.type}`, text: LABELS[ev.type] ?? ev.type });
  const lat = ev.latency_ms ? h("span", { class: "lat", text: `${ev.latency_ms} ms` }) : null;
  const li = h("li", {}, tag, h("span", { class: "msg", text: ev.command || ev.message || ev.state || "" }), lat);
  timeline.prepend(li);
  while (timeline.children.length > 80) timeline.lastElementChild?.remove();
}

function renderElements(list: NonNullable<Snapshot["elements"]>): void {
  elementList.replaceChildren();
  if (!list.length) {
    elementList.append(h("li", { class: "muted", text: "No accessibility tree from this driver. Actilo uses the vision grid." }));
    return;
  }
  for (const el of list) {
    elementList.append(h("li", {},
      h("span", { class: "id", text: String(el.id) }),
      h("span", { class: "role", text: el.role }),
      h("span", { class: "label", text: el.label }),
      el.value ? h("span", { class: el.redacted ? "value redacted" : "value", text: el.value }) : null));
  }
}

async function loadSide(): Promise<void> {
  try {
    const r = await engine.api<{ checks: Array<{ severity: string; message: string; fix?: string }> }>("/api/readiness");
    readyList.replaceChildren(...r.checks.map((c) => h("li", { class: `sev sev-${c.severity}`, title: c.fix ? `Fix: ${c.fix}` : undefined, text: c.message })));
  } catch {
    readyList.replaceChildren(h("li", { class: "muted", text: "Readiness unavailable" }));
  }
  try {
    const list = await engine.api<Array<{ name: string; steps: string[] }>>("/api/routines");
    routineList.replaceChildren();
    if (!list.length) routineList.append(h("li", { class: "muted", text: "No routines yet. Save one with: actilo routine save <name> <trace.jsonl>" }));
    for (const r of list) {
      const run = h("button", { class: "btn btn-small", text: "Run" });
      run.addEventListener("click", () => engine.runRoutine(r.name));
      routineList.append(h("li", { class: "routine" }, h("span", { text: `${r.name} · ${r.steps.length} steps` }), run));
    }
  } catch {
    routineList.replaceChildren();
  }
}

setState("idle");
checkMode("drive");
engine.connect();
void loadSide();

// ------------------------------------------------------------ spoken replies

function showSpeak(): void {
  speakBtn.hidden = !speaker.available;
  speakBtn.setAttribute("aria-pressed", String(speaker.enabled));
  speakBtn.title = speaker.enabled ? "Reading replies aloud (click to mute)" : "Read replies aloud";
}
speaker.onSpeaking = (on) => speakBtn.classList.toggle("is-speaking", on);
speakBtn.addEventListener("click", () => {
  speaker.enabled = !speaker.enabled;
  showSpeak();
  if (speaker.enabled) void speaker.say("Spoken replies are on.");
});
void speaker.refresh().then(showSpeak);
