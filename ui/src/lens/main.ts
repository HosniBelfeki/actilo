// Full-screen, click-through Lens layer on the Windows desktop. Hidden while
// idle; follows the engine's "companion" events while a task runs.

import { Engine, type AgentEvent, type LensState } from "../core/engine.ts";
import { Lens } from "../core/lens.ts";
import { Marks, type Mark } from "../core/marks.ts";
import { $ } from "../core/dom.ts";

const stage = $("stage");
const edge = $("edge");
const engine = new Engine(false);
const lens = new Lens(stage, { hideWhenIdle: true, x: 0.5, y: 0.72 });
// Annotations the model draws (labels, boxes, arrows). Labels stay clear of
// the Lens and its caption.
const marks = new Marks(stage, { avoid: () => lensRects(lens) });

engine.on("overlays", (list: Mark[]) => marks.set(list));
engine.on("snapshot", (s: { overlays?: Mark[] }) => marks.set(s.overlays));

engine.on("companion", (ev: AgentEvent) => {
  const state = String(ev.meta?.state ?? "idle") as LensState;
  if (ev.meta?.has_target && typeof ev.x === "number" && typeof ev.y === "number") {
    lens.moveTo(ev.x / 1000, ev.y / 1000);
  }
  lens.setState(state, ev.message ?? "");
  if (state === "approval") lens.countdown(30000);
  edge.classList.toggle("on", state === "approval");
});

engine.on("action", (ev: AgentEvent) => {
  if (/^(click|doubleclick|rightclick|click_element)\b/.test(ev.command ?? "")) lens.press();
});

engine.on("state", (ev: AgentEvent) => {
  if (ev.state !== "awaiting_review") edge.classList.remove("on");
});

engine.on("connection", (up: boolean) => {
  if (!up) {
    lens.setState("idle");
    marks.set([]);
    edge.classList.remove("on");
  }
});

engine.connect();

function lensRects(l: Lens): DOMRect[] {
  if (l.state === "idle") return [];
  return [".gl-caption", ".gl-lens", ".gl-reticle"]
    .map((sel) => l.root.querySelector(sel)?.getBoundingClientRect())
    .filter((r): r is DOMRect => Boolean(r));
}
