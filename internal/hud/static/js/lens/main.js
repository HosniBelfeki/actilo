// Full-screen, click-through Lens layer on the Windows desktop. Hidden while
// idle; follows the engine's "companion" events while a task runs.
import { Engine } from "../core/engine.js";
import { Lens } from "../core/lens.js";
import { Marks } from "../core/marks.js";
import { $ } from "../core/dom.js";
const stage = $("stage");
const edge = $("edge");
const engine = new Engine(false);
const lens = new Lens(stage, { hideWhenIdle: true, x: 0.5, y: 0.72 });
// Annotations the model draws (labels, boxes, arrows). Labels stay clear of
// the Lens and its caption.
const marks = new Marks(stage, { avoid: () => lensRects(lens) });
engine.on("overlays", (list) => marks.set(list));
engine.on("snapshot", (s) => marks.set(s.overlays));
engine.on("companion", (ev) => {
    const state = String(ev.meta?.state ?? "idle");
    if (ev.meta?.has_target && typeof ev.x === "number" && typeof ev.y === "number") {
        lens.moveTo(ev.x / 1000, ev.y / 1000);
    }
    lens.setState(state, ev.message ?? "");
    if (state === "approval")
        lens.countdown(30000);
    edge.classList.toggle("on", state === "approval");
});
engine.on("action", (ev) => {
    if (/^(click|doubleclick|rightclick|click_element)\b/.test(ev.command ?? ""))
        lens.press();
});
engine.on("state", (ev) => {
    if (ev.state !== "awaiting_review")
        edge.classList.remove("on");
});
engine.on("connection", (up) => {
    if (!up) {
        lens.setState("idle");
        marks.set([]);
        edge.classList.remove("on");
    }
});
engine.connect();
function lensRects(l) {
    if (l.state === "idle")
        return [];
    return [".gl-caption", ".gl-lens", ".gl-reticle"]
        .map((sel) => l.root.querySelector(sel)?.getBoundingClientRect())
        .filter((r) => Boolean(r));
}
