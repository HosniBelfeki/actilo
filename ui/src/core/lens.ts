// The Actilo Lens: a precise reticle on the exact point, a small light glass
// lens beside it on a tether, and a caption in plain words. The light design
// stays readable on bright and dark windows (white glass, soft shadow,
// colored rim). States come from internal/companion.

import type { LensState } from "./engine.ts";

const GLYPHS: Record<string, string> = {
  idle: '<path d="M7 4.5v11l2.6-2.4 1.8 3.7 1.9-.9-1.8-3.6h3.6Z"/>',
  listening: '<path d="M4 8v4M7 6v8M10 4.5v11M13 6v8M16 8v4"/>',
  thinking: '<circle cx="5" cy="10" r=".6"/><circle cx="10" cy="10" r=".6"/><circle cx="15" cy="10" r=".6"/>',
  working: '<path d="M5.5 4.5 15 9.5l-4.2 1.1-1.6 4.2-3.7-10.3Z"/>',
  approval: '<path d="M7.5 5.5v9M12.5 5.5v9"/>',
  dry_run: '<path d="M2.8 10c1.7-3.2 4.1-4.8 7.2-4.8s5.5 1.6 7.2 4.8c-1.7 3.2-4.1 4.8-7.2 4.8S4.5 13.2 2.8 10Z"/><circle cx="10" cy="10" r="1.9"/>',
  guide: '<circle cx="10" cy="10" r="5.5"/><circle cx="10" cy="10" r="1.4"/>',
  error: '<path d="M10 5.2v5.6"/><circle cx="10" cy="14.4" r=".4"/>',
  done: '<path d="m5.2 10.4 3.1 3.1 6.5-7"/>',
  handoff: '<path d="M7 10.5V5.8a1.1 1.1 0 0 1 2.2 0V9.5m0-.5V4.8a1.1 1.1 0 0 1 2.2 0V9m0 0V5.8a1.1 1.1 0 0 1 2.2 0v5.4c0 2.7-1.9 4.6-4.4 4.6-1.6 0-2.7-.7-3.6-2l-2-3a1 1 0 0 1 1.6-1.2L7 10.5"/>',
};

export const LENS_STATES: LensState[] = [
  "idle", "listening", "thinking", "working", "approval", "dry_run", "guide", "error", "done", "handoff",
];

export interface LensOptions {
  x?: number;
  y?: number;
  /** Caption under the lens, without the key hint (for tight spaces). */
  compact?: boolean;
  /** Hide the whole Lens while idle (desktop layer). */
  hideWhenIdle?: boolean;
  /** Key hint shown in the caption. */
  stopHint?: string;
}

export class Lens {
  readonly root: HTMLDivElement;
  private readonly container: HTMLElement;
  private readonly glyph: SVGSVGElement;
  private readonly caption: HTMLSpanElement;
  private readonly progress: HTMLDivElement;
  private x: number;
  private y: number;
  private timers: number[] = [];
  private raf = 0;

  constructor(container: HTMLElement, opts: LensOptions = {}) {
    this.container = container;
    this.x = opts.x ?? 0.5;
    this.y = opts.y ?? 0.5;

    const root = document.createElement("div");
    root.className = "gl";
    root.setAttribute("aria-hidden", "true");
    root.dataset.state = "idle";
    if (opts.compact) root.classList.add("gl-compact");
    if (opts.hideWhenIdle) root.classList.add("gl-hide-idle");

    const reticle = document.createElement("div");
    reticle.className = "gl-reticle";
    for (const c of ["tl", "tr", "bl", "br"]) {
      const b = document.createElement("i");
      b.className = `gl-corner ${c}`;
      reticle.append(b);
    }

    const tether = document.createElement("div");
    tether.className = "gl-tether";

    const lens = document.createElement("div");
    lens.className = "gl-lens";
    this.progress = document.createElement("div");
    this.progress.className = "gl-ring";
    this.glyph = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    this.glyph.setAttribute("viewBox", "0 0 20 20");
    this.glyph.setAttribute("class", "gl-glyph");
    lens.append(this.progress, this.glyph);

    const cap = document.createElement("div");
    cap.className = "gl-caption";
    const dot = document.createElement("span");
    dot.className = "gl-dot";
    this.caption = document.createElement("span");
    this.caption.className = "gl-text";
    const kbd = document.createElement("kbd");
    kbd.textContent = opts.stopHint ?? "Esc Esc";
    cap.append(dot, this.caption, kbd);

    root.append(reticle, tether, lens, cap);
    container.append(root);
    this.root = root;
    this.setGlyph("idle");
    this.place();
  }

  get state(): LensState {
    return this.root.dataset.state as LensState;
  }

  setState(state: LensState, caption = ""): void {
    if (!LENS_STATES.includes(state)) state = "idle";
    this.clearTimers();
    if (this.root.dataset.state === state && (state === "error" || state === "done")) {
      this.root.dataset.state = "idle";
      void this.root.offsetWidth; // replay the one-shot animation
    }
    this.root.dataset.state = state;
    this.setGlyph(state);
    this.caption.textContent = caption;
    this.root.classList.toggle("gl-has-caption", caption !== "");
    if (state === "done") this.later(2600, () => this.setState("idle"));
    if (state === "handoff") this.later(3200, () => this.setState("idle"));
  }

  /** Move the reticle to fractions (0..1) of the container. */
  moveTo(fx: number, fy: number): void {
    const nx = clamp(fx), ny = clamp(fy);
    const st = this.state;
    if ((st === "working" || st === "dry_run") && Math.abs(nx - this.x) + Math.abs(ny - this.y) > 0.02) {
      this.wake(this.x, this.y, nx, ny);
    }
    this.x = nx;
    this.y = ny;
    this.place();
  }

  press(): void {
    const r = document.createElement("div");
    r.className = "gl-ripple";
    this.root.append(r);
    r.addEventListener("animationend", () => r.remove(), { once: true });
  }

  /** Approval countdown: the ring drains over ms. */
  countdown(ms: number): void {
    cancelAnimationFrame(this.raf);
    const start = performance.now();
    const tick = (now: number) => {
      if (this.state !== "approval") return;
      const p = Math.max(0, 1 - (now - start) / ms);
      this.root.style.setProperty("--gl-progress", p.toFixed(3));
      if (p > 0) this.raf = requestAnimationFrame(tick);
    };
    this.root.style.setProperty("--gl-progress", "1");
    this.raf = requestAnimationFrame(tick);
  }

  destroy(): void {
    this.clearTimers();
    this.root.remove();
  }

  private setGlyph(state: string): void {
    this.glyph.innerHTML = GLYPHS[state] ?? GLYPHS.idle; // static markup defined above
  }

  private place(): void {
    this.root.style.left = `${this.x * 100}%`;
    this.root.style.top = `${this.y * 100}%`;
    const rect = this.container.getBoundingClientRect();
    const roomRight = (1 - this.x) * rect.width;
    const roomBelow = (1 - this.y) * rect.height;
    this.root.classList.toggle("gl-flip-x", roomRight < 320 && this.x * rect.width > roomRight);
    this.root.classList.toggle("gl-flip-y", roomBelow < 96 && this.y * rect.height > roomBelow);
  }

  private wake(x1: number, y1: number, x2: number, y2: number): void {
    const rect = this.container.getBoundingClientRect();
    const ax = x1 * rect.width, ay = y1 * rect.height;
    const dx = x2 * rect.width - ax, dy = y2 * rect.height - ay;
    const w = document.createElement("div");
    w.className = "gl-wake";
    w.dataset.state = this.state;
    w.style.left = `${ax}px`;
    w.style.top = `${ay}px`;
    w.style.width = `${Math.hypot(dx, dy)}px`;
    w.style.transform = `rotate(${Math.atan2(dy, dx)}rad)`;
    this.container.append(w);
    w.addEventListener("animationend", () => w.remove(), { once: true });
  }

  private later(ms: number, fn: () => void): void {
    this.timers.push(window.setTimeout(fn, ms));
  }

  private clearTimers(): void {
    for (const t of this.timers) clearTimeout(t);
    this.timers = [];
    cancelAnimationFrame(this.raf);
  }
}

function clamp(v: number): number {
  return Math.min(1, Math.max(0, Number.isFinite(v) ? v : 0));
}
