// Actilo pill, liquid glass edition. One clear glass capsule: the Actilo orb
// (its ring shows what Actilo is doing), the request field, mic, model, mode
// and more/stop. While Actilo works, a status line under the field says what
// it is doing, with the step count and elapsed time, so your own text is
// never replaced. Menus, the model picker, approvals and dry-run results open
// as glass sheets below it. Replies can be read aloud (Phonon, see speaker.ts).

import { ApiError, Engine, MODES, normalizeMode, type AgentEvent, type Mode, type Snapshot } from "../core/engine.ts";
import { host, isDesktop } from "../core/host.ts";
import { $, h } from "../core/dom.ts";
import { Live } from "../core/live.ts";
import { Voice } from "../core/voice.ts";
import { Speaker } from "../core/speaker.ts";

type Sheet = "none" | "mode" | "more" | "model" | "ask" | "question" | "result" | "talk";
interface ProviderInfo { id: string; name: string; ready: boolean; needs_key?: boolean; key_env?: string; key_url?: string }
interface ModelInfo { id: string; name?: string; vision?: boolean }

// White line icons, 20x20, drawn with the button's stroke style.
const ICON: Record<string, string> = {
  drive: '<path d="M5 3.5 15 9l-4.3 1.2-1.9 4.3Z"/>',
  background: '<path d="M10 3.5 17 7l-7 3.5L3 7Z"/><path d="m3 10.5 7 3.5 7-3.5"/><path d="m3 14 7 3.5 7-3.5"/>',
  guide: '<path d="M7 10.5V5.5a1.25 1.25 0 0 1 2.5 0v4"/><path d="M9.5 9V4a1.25 1.25 0 0 1 2.5 0v5"/><path d="M12 9.25V5.75a1.25 1.25 0 0 1 2.5 0V11c0 3-2 5.25-4.75 5.25-1.75 0-3-.8-4-2.3L3.9 11.1a1.15 1.15 0 0 1 1.9-1.3L7 11.5"/>',
  "dry-run": '<path d="M2.5 10c1.8-3.4 4.3-5 7.5-5s5.7 1.6 7.5 5c-1.8 3.4-4.3 5-7.5 5s-5.7-1.6-7.5-5Z"/><circle cx="10" cy="10" r="2.2"/>',
  more: '<circle cx="5" cy="10" r=".9"/><circle cx="10" cy="10" r=".9"/><circle cx="15" cy="10" r=".9"/>',
  stop: '<rect x="6" y="6" width="8" height="8" rx="2"/>',
  check: '<path d="m5 10.5 3.2 3.2L15 7"/>',
  dashboard: '<rect x="3" y="3.5" width="14" height="13" rx="3"/><path d="M3 8h14M8 8v8.5"/>',
  erase: '<path d="M4.5 6h11M8 6V4.5h4V6M6 6l.8 10h6.4L14 6"/>',
  power: '<path d="M10 3v6.5"/><path d="M6.2 5.6a6 6 0 1 0 7.6 0"/>',
  ask: '<path d="M4 4.5h12v8.5H9.5L6 16v-3H4Z"/><path d="M8.5 7.6a1.6 1.6 0 1 1 2 1.6c-.4.1-.5.4-.5.8M10 11.4v.1"/>',
  shield: '<path d="M10 3 4.5 5v4.5c0 3.4 2.3 6.2 5.5 7.5 3.2-1.3 5.5-4.1 5.5-7.5V5L10 3Z"/>',
  eye: '<path d="M2.5 10c1.8-3.4 4.3-5 7.5-5s5.7 1.6 7.5 5c-1.8 3.4-4.3 5-7.5 5s-5.7-1.6-7.5-5Z"/><circle cx="10" cy="10" r="2.2"/>',
  download: '<path d="M10 3.5v8.5M6.5 8.8 10 12.3l3.5-3.5M4 15.5h12"/>',
  live: '<path d="M4 8.5v3M7 6v8M10 3.5v13M13 6v8M16 8.5v3"/>',
  mic: '<rect x="7.25" y="2.75" width="5.5" height="9.5" rx="2.75"/><path d="M4.5 9.5a5.5 5.5 0 0 0 11 0M10 15v2.25"/>',
  speak: '<path d="M4 8v4h3l4 3.5v-11L7 8H4Z"/><path d="M13.5 7.5a3.5 3.5 0 0 1 0 5M15.5 5.5a6.4 6.4 0 0 1 0 9"/>',
};

const LABEL: Record<string, string> = {
  idle: "", listening: "Listening…", thinking: "Planning…", working: "Working…", approval: "Needs your OK",
  dry_run: "Dry run", guide: "Showing you", error: "Stopped", done: "Done", handoff: "Your turn", offline: "Reconnecting…",
};

function svg(name: string, cls = ""): SVGSVGElement {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 20 20");
  s.setAttribute("aria-hidden", "true");
  if (cls) s.setAttribute("class", cls);
  s.innerHTML = ICON[name] ?? ""; // static markup defined above
  return s;
}

const engine = new Engine(false);
const voice = new Voice();
const live = new Live(engine);
const speaker = new Speaker(engine, true);

const app = $("app");
const field = $("field");
const input = $("goal") as HTMLInputElement;
const orb = $("orb") as HTMLButtonElement;
const micBtn = $("mic") as HTMLButtonElement;
const modelBtn = $("model") as HTMLButtonElement;
const modeBtn = $("mode") as HTMLButtonElement;
const modeIcon = $("mode-icon") as unknown as SVGSVGElement;
const actionBtn = $("action") as HTMLButtonElement;
const actionIcon = $("action-icon") as unknown as SVGSVGElement;
const panel = $("panel");
const statusRow = $("status");
const statusText = $("status-text");
const statusMeta = $("status-meta");

let mode: Mode = "drive";
let running = false;
let sheet: Sheet = "none";
let confirmId: string | null = null;
let questionOpen = false;
let sheetTimer = 0;
let stateTimer = 0;
let lastGoal = "";
let lastEventAt = Date.now();
let current = { provider: "", model: "" };
let runStartedAt = 0;
let steps = 0;

if (!isDesktop) document.body.classList.add("standalone");

// ------------------------------------------------------------ window shape

const fit = () => {
  if (!isDesktop) return;
  const height = app.getBoundingClientRect().height + 1;
  host.resize(height, sheet === "none" ? height / 2 : 26);
};
new ResizeObserver(fit).observe(app);

// ------------------------------------------------------------ state

/** Shows what Actilo is doing: the orb ring colour and the status line. */
function setState(key: string, detail = ""): void {
  app.dataset.state = key === "offline" ? "idle" : key;
  const text = oneLine(detail) || LABEL[key] || "";
  input.placeholder = questionOpen ? "Type your answer" : running ? "Type to steer, or say stop" : "Ask Actilo";
  orb.title = text ? `Actilo · ${text}` : "Actilo · drag to move";
  showStatus(key === "idle" ? "" : text);
  clearTimeout(stateTimer);
  if (["done", "handoff", "error"].includes(key)) {
    stateTimer = window.setTimeout(() => { if (!running && sheet !== "result") setState("idle"); }, key === "error" ? 9000 : 6000);
  }
}

function showStatus(text: string): void {
  const show = text !== "";
  if (statusRow.hidden === show) {
    statusRow.hidden = !show;
    fit();
  }
  if (show && statusText.textContent !== text) {
    statusText.textContent = text;
    statusText.title = text;
    statusText.classList.remove("swap");
    void statusText.offsetWidth; // replay the swap animation
    statusText.classList.add("swap");
  }
  renderMeta();
}

function renderMeta(): void {
  if (!running || !runStartedAt) { statusMeta.textContent = ""; return; }
  const secs = Math.floor((Date.now() - runStartedAt) / 1000);
  const clock = `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`;
  statusMeta.textContent = steps > 0 ? `Step ${steps} · ${clock}` : clock;
}

/** Model text can carry markdown and line breaks; the status line shows one clean line. */
function oneLine(s: string): string {
  return s.replace(/[*_`#>]+/g, "").replace(/\s+/g, " ").trim();
}

function setRunning(on: boolean): void {
  if (on && !running) { runStartedAt = Date.now(); steps = 0; }
  if (!on) runStartedAt = 0;
  running = on;
  app.classList.toggle("is-running", on);
  modelBtn.disabled = on;
  actionBtn.classList.toggle("is-stop", on);
  actionBtn.setAttribute("aria-label", on ? "Stop" : "More");
  actionBtn.title = on ? "Stop (Esc Esc)" : "More";
  actionIcon.innerHTML = ICON[on ? "stop" : "more"];
  input.placeholder = on ? "Type to steer, or say stop" : "Ask Actilo";
  renderMeta();
}

function applyMode(m: Mode): void {
  mode = m;
  app.dataset.mode = m;
  modeIcon.innerHTML = ICON[m] ?? ICON.drive;
  const info = MODES.find((x) => x.id === m);
  modeBtn.title = `Mode: ${info?.label ?? m}. ${info?.hint ?? ""}`;
}

function showModel(provider: string, model: string): void {
  current = { provider, model };
  modelBtn.title = model ? `Model: ${model} (${provider})` : "Model";
}

// ------------------------------------------------------------ sheets

function closeSheet(): void {
  sheet = "none";
  panel.replaceChildren();
  panel.hidden = true;
  app.classList.remove("has-panel");
  for (const b of [modeBtn, actionBtn, modelBtn]) b.setAttribute("aria-expanded", "false");
  clearTimeout(sheetTimer);
  fit();
}

function openSheet(kind: Sheet, ...content: HTMLElement[]): void {
  closeSheet();
  sheet = kind;
  panel.append(...content);
  panel.hidden = false;
  app.classList.add("has-panel");
  fit();
}

function item(icon: string, title: string, hint: string, onClick: () => void, opts: { checked?: boolean; danger?: boolean; tag?: string } = {}): HTMLButtonElement {
  const b = h("button", { class: `item${opts.danger ? " danger" : ""}`, role: "menuitemradio", "aria-checked": String(Boolean(opts.checked)) },
    svg(icon),
    h("span", { class: "t" }, h("b", { text: title }), hint ? h("span", { text: hint }) : null),
    opts.tag ? h("span", { class: "tag", text: opts.tag }) : null,
    opts.checked ? svg("check") : null);
  b.addEventListener("click", onClick);
  return b;
}

function showModeSheet(): void {
  if (sheet === "mode") return closeSheet();
  const items = MODES.map((m) => item(m.id, m.label, m.hint, () => {
    engine.setMode(m.id);
    applyMode(m.id);
    closeSheet();
    input.focus();
  }, { checked: m.id === mode }));
  openSheet("mode", h("div", { class: "title" }, "Mode"), ...items);
  modeBtn.setAttribute("aria-expanded", "true");
}

function showMoreSheet(): void {
  if (sheet === "more") return closeSheet();
  const local = localVoiceItem();
  const items = [
    ...(update.latest ? [item("download", `Get Actilo ${update.latest}`, `You have ${update.current}`, () => { closeSheet(); host.openSite(update.url); })] : []),
    ...(local && !speaker.available ? [] : [speechItem()]),
    ...(local ? [local] : []),
    ...(speaker.status?.live?.available ? [item("live", "How to talk", talkMode() === "live" ? "Live conversation" : "One sentence at a time", showTalkSheet)] : []),
    item("dashboard", "Open dashboard", "Live view, routines and readiness", () => { closeSheet(); host.open("/"); }),
    item("erase", "Clear memory", "Forget this session's earlier requests", () => { closeSheet(); void engine.api("/api/reset", {}); setState("done", "Memory cleared"); }),
  ];
  if (isDesktop) items.push(item("power", "Quit Actilo", "Stops the engine and closes Actilo", () => host.quit(), { danger: true }));
  openSheet("more", ...items);
  actionBtn.setAttribute("aria-expanded", "true");
}

// The microphone can hold a live conversation or take one sentence at a time.
// The first use asks, because a live conversation sends sound all the time.
const TALK_KEY = "actilo-talk";
type Talk = "live" | "sentence";

function talkMode(): Talk | null {
  const v = localStorage.getItem(TALK_KEY);
  return v === "live" || v === "sentence" ? v : null;
}

function showTalkSheet(): void {
  const choose = (t: Talk) => {
    localStorage.setItem(TALK_KEY, t);
    closeSheet();
    if (live.active) live.stop();
    if (voice.active) voice.stop();
    void toggleTalk();
  };
  const model = (speaker.status?.live?.model ?? "").replace(/^.*\//, "");
  openSheet("talk",
    h("div", { class: "title" }, "How do you want to talk?"),
    item("live", "Live conversation", "Talk freely and interrupt. It sees your screen while you speak", () => choose("live"), { checked: talkMode() === "live" }),
    item("mic", "One sentence at a time", "Say a task, pause, and Actilo does it", () => choose("sentence"), { checked: talkMode() === "sentence" }),
    h("div", { class: "note", text: `While live is on, your microphone goes to ${model || "the voice model"} through the Vercel AI Gateway. It turns off after 3 quiet minutes.` }));
}

function speechItem(): HTMLButtonElement {
  if (!speaker.available) {
    const why = speaker.status?.tts.configured
      ? "Speech server is not answering"
      : "Set ACTILO_TTS_URL to turn it on";
    const b = item("speak", "Read replies aloud", why, () => { void speaker.refresh(); closeSheet(); });
    b.classList.add("off");
    return b;
  }
  const on = speaker.enabled;
  return item("speak", "Read replies aloud", on ? `On · voice ${speaker.status?.tts.voice ?? "default"}` : "Off", () => {
    speaker.enabled = !on;
    closeSheet();
    if (!on) void speaker.say("Spoken replies are on.");
  }, { checked: on });
}

/** The optional voice on this computer: install, progress or remove. */
function localVoiceItem(): HTMLButtonElement | undefined {
  const v = speaker.status?.local;
  if (!v?.supported) return undefined;
  const mb = Math.round(v.total_bytes / 1e6);
  if (v.installing) {
    const pct = Math.min(99, Math.floor((100 * v.done_bytes) / Math.max(1, v.total_bytes)));
    return item("speak", `Installing local voice · ${pct}%`, "Click to cancel", () => void changeLocalVoice("remove"));
  }
  if (v.installed) {
    return item("erase", "Remove local voice", "Deletes Phonon from this computer", () => void changeLocalVoice("remove"));
  }
  return item("speak", "Install local voice", v.error || `Phonon, in English. ${mb} MB download, works offline`, () => void changeLocalVoice("install"));
}

/** A newer version, if the engine found one. Actilo never installs it by itself. */
let update = { current: "", latest: "", url: "" };

let localTimer = 0;

async function changeLocalVoice(action: "install" | "remove"): Promise<void> {
  try {
    await speaker.setLocal(action);
  } catch {
    closeSheet();
    setState("error", action === "install" ? "The local voice could not be installed." : "The local voice could not be removed.");
    return;
  }
  redrawMore();
  followInstall();
}

/** Shows progress until the install ends, then says so out loud. */
function followInstall(): void {
  clearTimeout(localTimer);
  if (!speaker.status?.local?.installing) return;
  localTimer = window.setTimeout(async () => {
    const before = speaker.status;
    // A missed answer is not the end of the install: keep the last status.
    if (!(await speaker.refresh())) speaker.status = before;
    const v = speaker.status?.local;
    redrawMore();
    if (v?.installing) return followInstall();
    if (v?.installed) {
      speaker.enabled = true;
      if (!running) setState("done", "Local voice is ready");
      void speaker.say("Local voice is ready.");
    } else if (v?.error) {
      setState("error", v.error);
    }
  }, 700);
}

function redrawMore(): void {
  if (sheet !== "more") return;
  closeSheet();
  showMoreSheet();
}

async function showModelSheet(): Promise<void> {
  if (sheet === "model") return closeSheet();
  const head = h("div", { class: "title" }, "Model", h("small", { text: current.provider === "mock" ? "Offline demo" : current.model }));
  const chips = h("div", { class: "chips", role: "tablist", "aria-label": "Provider" });
  const search = h("input", { class: "search", type: "text", placeholder: "Search, or type a model id and press Enter", "aria-label": "Search models" }) as HTMLInputElement;
  const list = h("div", { class: "list", role: "listbox", "aria-label": "Models" });
  const keyBox = h("div", { hidden: "" });
  const note = h("div", { class: "note", text: "Loading…" });
  openSheet("model", head, chips, keyBox, search, list, note);
  modelBtn.setAttribute("aria-expanded", "true");

  let providers: ProviderInfo[] = [];
  let selected = current.provider;
  let models: ModelInfo[] = [];

  const render = () => {
    const q = search.value.trim().toLowerCase();
    const shown = models.filter((m) => !q || m.id.toLowerCase().includes(q) || (m.name ?? "").toLowerCase().includes(q)).slice(0, 150);
    list.replaceChildren(...shown.map((m) => {
      const isCurrent = selected === current.provider && m.id === current.model;
      const b = h("button", { class: "item", role: "option", "aria-selected": String(isCurrent) },
        h("span", { class: "t" }, h("b", { text: m.id }), m.name && m.name !== m.id ? h("span", { text: m.name }) : null),
        m.vision ? h("span", { class: "tag", text: "sees images" }) : null,
        isCurrent ? svg("check") : null);
      b.addEventListener("click", () => void choose(m.id));
      return b;
    }));
    fit();
  };

  const load = async (id: string) => {
    selected = id;
    chips.querySelectorAll<HTMLElement>(".chip").forEach((c) => c.setAttribute("aria-selected", String(c.dataset.id === id)));
    const info = providers.find((p) => p.id === id);
    models = [];
    list.replaceChildren();
    const missing = Boolean(info && !info.ready);
    keyBox.hidden = !missing;
    search.hidden = list.hidden = missing;
    if (info && missing) {
      const form = keyForm(info, note);
      keyBox.replaceChildren(form.row);
      note.className = "note";
      note.textContent = "The key stays on this computer and goes only to " + info.name + ".";
      fit();
      form.input.focus();
      return;
    }
    keyBox.replaceChildren();
    note.className = "note";
    note.textContent = "Loading models…";
    fit();
    try {
      const res = await engine.api<{ models: ModelInfo[]; error?: string }>(`/api/models?provider=${encodeURIComponent(id)}`);
      models = res.models;
      note.className = res.error ? "note warn" : "note";
      if (res.error && info?.needs_key) {
        keyBox.replaceChildren(keyForm(info, note).row); // the key may have expired
        keyBox.hidden = false;
      }
      note.textContent = res.error
        ? "Couldn't load the list. Paste a new key, or type a model id and press Enter."
        : `${models.length} models · pick one that can see images`;
    } catch {
      note.className = "note warn";
      note.textContent = "Couldn't load the list. Type a model id and press Enter.";
    }
    render();
  };

  const choose = async (model: string) => {
    note.className = "note";
    note.textContent = "Switching…";
    try {
      const res = await engine.api<{ provider: string; model: string }>("/api/model", { provider: selected, model });
      showModel(res.provider, res.model);
      closeSheet();
      setState("done", `Model: ${res.model}`);
      input.focus();
    } catch (err) {
      note.className = "note warn";
      note.textContent = String(err).includes("409") ? "Finish or stop the current task first." : "Couldn't switch to that model.";
    }
  };

  search.addEventListener("input", render);
  search.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && search.value.trim()) void choose(search.value.trim());
    if (e.key === "Escape") closeSheet();
  });

  try {
    const res = await engine.api<{ current: { provider: string; model: string }; providers: ProviderInfo[] }>("/api/providers");
    showModel(res.current.provider, res.current.model);
    providers = res.providers.filter((p) => p.id !== "mock" || res.current.provider === "mock").sort((a, b) => rank(a) - rank(b));
    const anyReady = providers.some((p) => p.ready && p.needs_key);
    chips.replaceChildren(...providers.map((p) => {
      const c = h("button", { class: `chip${p.ready || !anyReady ? "" : " dim"}`, role: "tab", "data-id": p.id, "aria-selected": "false", title: p.ready ? p.name : `${p.name}: needs ${p.key_env ?? "a key"}`, text: p.name });
      c.addEventListener("click", () => void load(p.id));
      return c;
    }));
    // Without a key yet, start with a place to paste one, not with the demo.
    const first = res.current.provider === "mock" && !anyReady ? providers.find((p) => p.needs_key)?.id : undefined;
    await load(first ?? res.current.provider);
    if (!search.hidden) search.focus();
  } catch {
    note.className = "note warn";
    note.textContent = "The engine did not answer.";
  }
}

/** Providers with a key first, then the ones to add, the offline demo last. */
function rank(p: ProviderInfo): number {
  if (p.id === "mock") return 9;
  if (p.ready && p.needs_key) return 0;
  const order = ["openai", "anthropic", "gemini", "openrouter", "vercel", "ollama"];
  const at = order.indexOf(p.id);
  return 1 + (at < 0 ? order.length : at);
}

/** One field for a provider's key. Saving checks it and switches to that provider. */
function keyForm(p: ProviderInfo, note: HTMLElement): { row: HTMLElement; input: HTMLInputElement } {
  const key = h("input", { class: "search", type: "password", placeholder: `Paste your ${p.name} key`, "aria-label": `${p.name} API key`, autocomplete: "off", spellcheck: "false" }) as HTMLInputElement;
  const save = h("button", { class: "btn primary", text: "Save" }) as HTMLButtonElement;
  const get = h("button", { class: "btn", text: "Get a key" });
  get.addEventListener("click", () => { if (p.key_url) host.openSite(p.key_url); });
  const submitKey = async () => {
    if (!key.value.trim() || save.disabled) return;
    save.disabled = true;
    note.className = "note";
    note.textContent = "Checking the key…";
    try {
      const res = await engine.api<{ provider: string; model: string }>("/api/key", { provider: p.id, key: key.value });
      key.value = "";
      showModel(res.provider, res.model);
      closeSheet();
      setState("done", `${p.name} is ready. Ask me something`);
      void speaker.refresh();
      input.focus();
    } catch (err) {
      note.className = "note warn";
      note.textContent = (err instanceof ApiError && err.detail) || "The key could not be saved.";
      save.disabled = false;
      fit();
    }
  };
  save.addEventListener("click", () => void submitKey());
  key.addEventListener("keydown", (e) => {
    if (e.key === "Enter") void submitKey();
    if (e.key === "Escape") closeSheet();
  });
  return { row: h("div", { class: "key" }, key, p.key_url ? get : null, save), input: key };
}

function showAsk(ev: AgentEvent): void {
  confirmId = ev.confirm_id ?? null;
  void speaker.say(ev.message ? `Approval needed. ${ev.message}` : "Approval needed.");
  const seconds = Number(ev.meta?.seconds) || 30;
  const allow = h("button", { class: "btn primary", text: "Allow" });
  const deny = h("button", { class: "btn", text: "Deny" });
  allow.addEventListener("click", () => answer(true));
  deny.addEventListener("click", () => answer(false));
  const timer = h("div", { class: "timer" }, h("i"));
  const box = h("div", { class: "ask", role: "alertdialog", "aria-label": "Approval needed" },
    h("div", { class: "ask-head" }, svg("shield"), "Approve this step?"),
    h("p", { text: ev.message || "This step can't be undone easily." }),
    ev.command ? h("code", { text: ev.command }) : null,
    h("div", { class: "actions" }, deny, allow),
    timer);
  // Enter must not approve a command that nobody read.
  const mustRead = /^(run|read|write)\b/.test(ev.command ?? "");
  openSheet("ask", box);
  (timer.firstElementChild as HTMLElement).style.animationDuration = `${seconds}s`;
  sheetTimer = window.setTimeout(() => { if (sheet === "ask") closeSheet(); }, seconds * 1000);
  if (isDesktop) host.focus();
  (mustRead ? deny : allow).focus();
}

/** A question from the agent. Any text in the main field is the answer too. */
function showQuestion(ev: AgentEvent): void {
  questionOpen = true;
  input.placeholder = "Type your answer";
  const text = ev.message ?? "";
  void speaker.say(text);
  const reply = (words: string) => {
    engine.steer(words);
    closeSheet();
    if (isDesktop) host.release();
  };
  const options = (Array.isArray(ev.meta?.options) ? ev.meta.options : []).map((o) => {
    const b = h("button", { class: "btn", text: String(o) });
    b.addEventListener("click", () => reply(String(o)));
    return b;
  });
  const free = h("input", { class: "search", type: "text", placeholder: options.length ? "Or type another answer" : "Type your answer", "aria-label": "Your answer" }) as HTMLInputElement;
  free.addEventListener("keydown", (e) => { if (e.key === "Enter" && free.value.trim()) reply(free.value.trim()); });
  openSheet("question", h("div", { class: "ask question", role: "dialog", "aria-label": "Question" },
    h("div", { class: "ask-head" }, svg("ask"), text),
    options.length ? h("div", { class: "options" }, ...options) : null,
    free));
  if (isDesktop) host.focus();
  free.focus();
}

function answer(allow: boolean): void {
  if (confirmId) engine.confirm(confirmId, allow);
  confirmId = null;
  closeSheet();
  if (isDesktop) host.release();
}

function showDryRunResult(summary: string): void {
  const plan = summary.replace(/^Dry run, nothing was changed\.\s*(Plan:\s*)?/i, "").trim();
  const close = h("button", { class: "btn", text: "Close" });
  close.addEventListener("click", () => { closeSheet(); setState("idle"); });
  const go = h("button", { class: "btn primary", text: lastGoal ? "Run it for real" : "Switch to Drive" });
  go.addEventListener("click", () => {
    engine.setMode("drive");
    applyMode("drive");
    closeSheet();
    if (lastGoal) { engine.run(lastGoal); if (isDesktop) host.release(); }
    else { setState("idle"); input.focus(); }
  });
  openSheet("result", h("div", { class: "ask" },
    h("div", { class: "ask-head" }, svg("eye"), "Dry run finished. Nothing was changed."),
    plan ? h("p", { text: `Plan: ${plan}` }) : null,
    h("div", { class: "actions" }, close, go)));
}

// ------------------------------------------------------------ engine events

engine.on("connection", (up: boolean) => {
  app.classList.toggle("is-offline", !up);
  setState(up ? (running ? "thinking" : "idle") : "offline");
});

// Every (re)connect sends a snapshot: it is the source of truth, so the pill
// never stays stuck on "Planning" after a missed event.
engine.on("snapshot", (s: Snapshot) => {
  applyMode(normalizeMode(s.mode));
  const busy = s.state === "running" || s.state === "awaiting_review";
  setRunning(busy);
  if (!busy && ["thinking", "working", "listening"].includes(app.dataset.state ?? "") && !talking()) setState("idle");
  // Opened (or reconnected) in the middle of a task: say so at once instead
  // of waiting for the next event.
  if (busy && app.dataset.state === "idle") setState(s.state === "awaiting_review" ? "approval" : "working");
  if (s.model && !current.model) showModel(s.provider, s.model);
});

engine.on("*", () => { lastEventAt = Date.now(); });

engine.on("state", (ev: AgentEvent) => {
  if (ev.state === "running" || ev.state === "awaiting_review") setRunning(true);
  if (ev.state === "completed" || ev.state === "stopped" || ev.state === "error" || ev.state === "idle") {
    setRunning(false);
    if (sheet === "ask" || sheet === "question") closeSheet();
    if (ev.state === "error") {
      setState("error", ev.message ?? "Something went wrong");
      void speaker.say(ev.message ? `I stopped. ${ev.message}` : "I stopped.");
    }
    else if (ev.state === "stopped" && app.dataset.state !== "handoff") setState(talking() ? "listening" : "idle");
  }
});

engine.on("companion", (ev: AgentEvent) => {
  const st = String(ev.meta?.state ?? "idle");
  if (st === "error") return; // the state event carries the full message
  if (st === "idle") { if (sheet !== "result") setState(talking() ? "listening" : "idle"); return; }
  setState(st, ev.message ?? "");
});

engine.on("confirm_request", (ev: AgentEvent) => showAsk(ev));
engine.on("question", (ev: AgentEvent) => showQuestion(ev));
engine.on("question_closed", () => {
  questionOpen = false;
  if (sheet === "question") closeSheet();
});

engine.on("done", (ev: AgentEvent) => {
  const msg = ev.message ?? "";
  if (/^Dry run, nothing was changed/i.test(msg)) {
    setState("dry_run", "Dry run: nothing was changed");
    showDryRunResult(msg);
  } else {
    setState("done", msg || "Done");
    if (msg) void speaker.say(msg);
  }
});

engine.on("action", (ev: AgentEvent) => {
  steps += 1;
  renderMeta();
  // A click is visible at a glance: the orb's cursor taps and a ripple goes out.
  if (/^(click|doubleclick|rightclick|click_element|drag)/.test(ev.command ?? "")) tap();
});

let tapTimer = 0;
function tap(): void {
  app.classList.remove("tap");
  void app.offsetWidth; // restart the animation for back-to-back clicks
  app.classList.add("tap");
  clearTimeout(tapTimer);
  tapTimer = window.setTimeout(() => app.classList.remove("tap"), 720);
}

engine.on("model", (ev: AgentEvent) => {
  showModel(String(ev.meta?.provider ?? current.provider), ev.message ?? "");
  void speaker.refresh(); // another provider can mean another ear
});

engine.on("ui_trigger", (kind: string) => {
  if (kind === "toggle_listen") {
    if (isDesktop) host.focus();
    void toggleTalk();
  }
});

setInterval(() => {
  renderMeta();
  if (running && Date.now() - lastEventAt > 20000 && sheet !== "ask" && !questionOpen) {
    showStatus("Still waiting for the model… Esc Esc to cancel");
  }
}, 1000);

// ------------------------------------------------------------ input

function submit(): void {
  const text = input.value.trim();
  if (!text) return;
  if (running && /^(stop|cancel|arr[eê]te|stp)$/i.test(text)) engine.stop();
  else if (running) engine.steer(text);
  else {
    lastGoal = text;
    engine.run(text);
    setState("thinking", text);
  }
  input.value = "";
  field.classList.remove("has-text");
  closeSheet();
  if (isDesktop) host.release(); // your app gets the keyboard back
}

input.addEventListener("input", () => {
  field.classList.toggle("has-text", input.value.trim() !== "");
  speaker.stop();
});
input.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { e.preventDefault(); submit(); }
  if (e.key === "Escape") {
    if (sheet === "ask") answer(false);
    else if (sheet !== "none") closeSheet();
    else if (running) engine.stop();
  }
});
$("send").addEventListener("click", submit);
modeBtn.addEventListener("click", showModeSheet);
modelBtn.addEventListener("click", () => void showModelSheet());
actionBtn.addEventListener("click", () => (running ? engine.stop() : showMoreSheet()));
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && sheet === "ask" && document.activeElement !== input) answer(false);
});

// The orb moves the window; empty glass around the row does too.
const row = document.querySelector<HTMLElement>(".row");
row?.addEventListener("mousedown", (e) => {
  if (e.button !== 0) return;
  const t = e.target as HTMLElement;
  if (t === row || t.closest(".orb")) {
    e.preventDefault();
    host.drag();
  }
});

// ------------------------------------------------------------ voice: stays on until you turn it off

async function toggleVoice(): Promise<void> {
  if (voice.active) { voice.stop(); return; }
  micBtn.classList.add("is-on");
  micBtn.setAttribute("aria-pressed", "true");
  const by = speaker.status?.stt.by;
  setState("listening", by ? `Listening… ${by} turns your voice into text` : "Listening… tap the mic to stop");
  await voice.start({
    onLevel: (l) => {
      const v = l.toFixed(2);
      micBtn.style.setProperty("--level", v);
      app.style.setProperty("--level", v); // the orb's voice bars follow your voice
    },
    onSpeaking: (on) => micBtn.classList.toggle("is-speaking", on),
    onTranscript: (text, final) => {
      if (!final) { input.value = text; field.classList.toggle("has-text", text !== ""); return; }
      input.value = text;
      if (text) submit();
    },
    onAudio: (wav) => {
      lastGoal = "";
      setState("thinking", running ? "Steering by voice…" : "Understanding…");
      if (isDesktop) host.release();
      speaker.stop();
      void engine.api<{ status: string; text?: string }>("/api/voice", { wav_b64: wav })
        .then((r) => {
          if (r?.status === "silence") setState(running ? "working" : "listening", "Didn't catch that. Try again.");
          else if (r?.text) setState(running ? "working" : "thinking", `“${r.text}”`);
        })
        .catch((err) => setState("error", (err instanceof ApiError && err.detail) || "I could not hear that. Try again."));
    },
    onEnd: (err) => {
      micBtn.classList.remove("is-on", "is-speaking");
      micBtn.setAttribute("aria-pressed", "false");
      micBtn.style.removeProperty("--level");
      app.style.removeProperty("--level");
      if (err) setState("error", err);
      else if (app.dataset.state === "listening") setState("idle");
    },
  });
}

const talking = (): boolean => voice.active || live.active;

/** The microphone button and Ctrl+Shift+Space. */
async function toggleTalk(): Promise<void> {
  if (live.active) { live.stop(); return; }
  if (voice.active) { voice.stop(); return; }
  if (sheet === "talk") { closeSheet(); return; }
  if (!speaker.status) await speaker.refresh();
  if (!speaker.status?.live?.available) return toggleVoice();
  const how = talkMode();
  if (how === null) { showTalkSheet(); return; }
  return how === "live" ? startLive() : toggleVoice();
}

/** A live conversation: both sides can talk at any time while Actilo works. */
async function startLive(): Promise<void> {
  speaker.stop();
  speaker.muted = true;
  micBtn.classList.add("is-on", "is-live");
  micBtn.setAttribute("aria-pressed", "true");
  setState("listening", "Connecting…");
  // Text about the conversation never hides what a running task is doing.
  const show = (text: string) => { if (!running && sheet !== "ask") setState("listening", text); };
  await live.start({
    onReady: () => show("Live. Just talk, tap the mic to end"),
    onLevel: (l) => {
      const v = l.toFixed(2);
      micBtn.style.setProperty("--level", v);
      app.style.setProperty("--level", v);
    },
    onYou: (text) => show(`“${text}”`),
    onActilo: (text) => show(text),
    onTalking: (on) => app.classList.toggle("is-speaking", on),
    onEnd: (reason) => {
      speaker.muted = false;
      micBtn.classList.remove("is-on", "is-live");
      micBtn.setAttribute("aria-pressed", "false");
      micBtn.style.removeProperty("--level");
      app.style.removeProperty("--level");
      app.classList.remove("is-speaking");
      if (reason && !running) setState("error", sentence(reason));
      else if (!running && app.dataset.state === "listening") setState("idle");
    },
  });
}

/** Engine errors start with a small letter. */
function sentence(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

micBtn.addEventListener("click", () => void toggleTalk());

// ------------------------------------------------------------ start

speaker.onSpeaking = (on) => app.classList.toggle("is-speaking", on);
void speaker.refresh().then((s) => {
  followInstall();
  if (s?.tts.configured && !s.tts.ready && speaker.enabled) {
    setState("error", s.local?.supported
      ? "No voice: the speech server is not answering. Open More to install the local voice."
      : "No voice: the speech server is not answering.");
  }
});

applyMode("drive");
setRunning(false);
setState("idle");
closeSheet();
engine.connect();
void engine.api<{ current: { provider: string; model: string }; providers: ProviderInfo[] }>("/api/providers")
  .then((r) => {
    showModel(r.current.provider, r.current.model);
    // First start: Actilo only has the demo model, so ask for a key at once.
    if (isDesktop && r.current.provider === "mock" && !r.providers.some((p) => p.needs_key && p.ready)) void showModelSheet();
  })
  .catch(() => undefined);
void engine.api<typeof update>("/api/update").then((u) => {
  update = u;
  if (u.latest && !running && sheet === "none") setState("done", `Actilo ${u.latest} is out. Open More to get it`);
}).catch(() => undefined);
input.focus();
