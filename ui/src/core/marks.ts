// Annotations ("marks") the model draws on screen: points, boxes, circles,
// arrows and labels. One renderer for the dashboard and the desktop Lens.
//
// Coordinates arrive in 0..1000 on both axes. Everything is laid out in real
// pixels of the container, so text is never stretched, and labels are placed
// so they never overlap each other, the Lens caption, or the screen edge.

import type { Snapshot } from "./engine.ts";

export type Mark = NonNullable<Snapshot["overlays"]>[number];

interface Box { x1: number; y1: number; x2: number; y2: number }

const DEFAULT_COLOR = "#c5f23a";
const LABEL_H = 30;
const GAP = 14;
const MARGIN = 8;

export interface MarksOptions {
  /** Rectangles (client coordinates) labels must not cover, e.g. the Lens caption. */
  avoid?: () => DOMRect[];
}

export class Marks {
  readonly root: HTMLDivElement;
  private readonly svg: SVGSVGElement;
  private readonly labels: HTMLDivElement;
  private readonly opts: MarksOptions;
  private marks: Mark[] = [];
  private sig = "";
  private raf = 0;

  constructor(container: HTMLElement, opts: MarksOptions = {}) {
    this.opts = opts;
    this.root = document.createElement("div");
    this.root.className = "mk";
    this.root.setAttribute("aria-hidden", "true");
    this.svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    this.svg.setAttribute("class", "mk-shapes");
    this.labels = document.createElement("div");
    this.labels.className = "mk-labels";
    this.root.append(this.svg, this.labels);
    container.append(this.root);
    new ResizeObserver(() => this.schedule()).observe(this.root);
  }

  /** Replace the drawn marks. Same input twice does nothing. */
  set(marks: Mark[] | undefined): void {
    const next = marks ?? [];
    const sig = JSON.stringify(next.map((m) => [m.id, m.kind, m.x, m.y, m.x2, m.y2, m.radius, m.color, m.text]));
    if (sig === this.sig) return;
    this.sig = sig;
    this.marks = next;
    this.schedule();
  }

  private schedule(): void {
    cancelAnimationFrame(this.raf);
    this.raf = requestAnimationFrame(() => this.render());
  }

  private render(): void {
    const rect = this.root.getBoundingClientRect();
    const w = rect.width, h = rect.height;
    this.svg.replaceChildren();
    this.labels.replaceChildren();
    if (!w || !h) return;
    this.svg.setAttribute("viewBox", `0 0 ${w} ${h}`);

    const px = (v: number) => (v / 1000) * w;
    const py = (v: number) => (v / 1000) * h;
    const taken: Box[] = (this.opts.avoid?.() ?? [])
      .filter((r) => r.width > 0 && r.height > 0)
      .map((r) => ({ x1: r.left - rect.left, y1: r.top - rect.top, x2: r.right - rect.left, y2: r.bottom - rect.top }));

    for (const m of this.marks) {
      const color = safeColor(m.color);
      const x = px(m.x), y = py(m.y);
      let anchorTop = y, anchorBottom = y;

      if (m.kind === "rect") {
        const x2 = px(m.x2 ?? m.x), y2 = py(m.y2 ?? m.y);
        const bx = Math.min(x, x2), by = Math.min(y, y2);
        const bw = Math.abs(x2 - x), bh = Math.abs(y2 - y);
        this.shape("rect", { x: bx, y: by, width: bw, height: bh, rx: 8, class: "mk-rect" }, color);
        anchorTop = by;
        anchorBottom = by + bh;
      } else if (m.kind === "circle" || m.kind === "point") {
        const r = m.radius ? Math.max(10, px(m.radius)) : 18;
        this.shape("circle", { cx: x, cy: y, r: r + 8, class: "mk-halo" }, color);
        this.shape("circle", { cx: x, cy: y, r, class: "mk-ring" }, color);
        this.shape("circle", { cx: x, cy: y, r: 3.5, class: "mk-core" }, color);
        anchorTop = y - r;
        anchorBottom = y + r;
      } else if (m.kind === "arrow" || m.kind === "line") {
        const x2 = px(m.x2 ?? m.x), y2 = py(m.y2 ?? m.y);
        this.shape("line", { x1: x, y1: y, x2, y2, class: "mk-line" }, color);
        if (m.kind === "arrow") this.arrowHead(x, y, x2, y2, color);
      }

      const text = (m.text ?? "").trim();
      if (text) this.label(text, color, x, anchorTop, anchorBottom, w, h, taken);
    }
  }

  private shape(tag: string, attrs: Record<string, string | number>, color: string): SVGElement {
    const el = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
    el.style.setProperty("--mk", color);
    this.svg.append(el);
    return el;
  }

  private arrowHead(x1: number, y1: number, x2: number, y2: number, color: string): void {
    const a = Math.atan2(y2 - y1, x2 - x1), s = 11;
    const p = (ang: number) => `${x2 - s * Math.cos(a + ang)},${y2 - s * Math.sin(a + ang)}`;
    this.shape("polygon", { points: `${x2},${y2} ${p(0.45)} ${p(-0.45)}`, class: "mk-head" }, color);
  }

  /** A glass chip sized to its text, above the target if there is room. */
  private label(text: string, color: string, x: number, top: number, bottom: number, w: number, h: number, taken: Box[]): void {
    const chip = document.createElement("div");
    chip.className = "mk-label";
    chip.style.setProperty("--mk", color);
    const span = document.createElement("span");
    span.textContent = text; // on-screen text is untrusted: never innerHTML
    chip.append(span);
    chip.title = text;
    this.labels.append(chip);
    // Measured only to place the chip: it keeps its natural width, so a
    // rounding difference can never clip the last letter.
    const cw = Math.min(Math.ceil(chip.getBoundingClientRect().width / chipScale(chip)) || 120, w - 2 * MARGIN);

    let cx = Math.round(x - cw / 2);
    cx = Math.max(MARGIN, Math.min(cx, w - MARGIN - cw));
    const tries: Array<{ y: number; below: boolean }> = [
      { y: top - GAP - LABEL_H, below: false },
      { y: bottom + GAP, below: true },
    ];
    for (let i = 1; i <= 6; i++) {
      tries.push({ y: top - GAP - LABEL_H - i * (LABEL_H + 6), below: false });
      tries.push({ y: bottom + GAP + i * (LABEL_H + 6), below: true });
    }
    let pick = tries.find((t) => t.y >= MARGIN && t.y + LABEL_H <= h - MARGIN && !hits({ x1: cx, y1: t.y, x2: cx + cw, y2: t.y + LABEL_H }, taken));
    if (!pick) pick = { y: Math.max(MARGIN, Math.min(top - GAP - LABEL_H, h - MARGIN - LABEL_H)), below: false };

    chip.style.left = `${cx}px`;
    chip.style.top = `${pick.y}px`;
    taken.push({ x1: cx - 4, y1: pick.y - 4, x2: cx + cw + 4, y2: pick.y + LABEL_H + 4 });

    // Connector from the chip to the target, so a stacked label still points home.
    const ax = Math.max(cx + 12, Math.min(x, cx + cw - 12));
    const ay = pick.below ? pick.y : pick.y + LABEL_H;
    const ty = pick.below ? bottom + 2 : top - 2;
    if (Math.abs(ty - ay) > 4) this.shape("line", { x1: ax, y1: ay, x2: x, y2: ty, class: "mk-tether" }, color);
  }
}

/** The entry animation scales the chip; undo it so the measure is the real width. */
function chipScale(chip: HTMLElement): number {
  const t = getComputedStyle(chip).transform;
  const m = /^matrix\(([^,]+)/.exec(t);
  const s = m ? Math.abs(parseFloat(m[1])) : 1;
  return s > 0.5 && s <= 1.5 ? s : 1;
}

function hits(b: Box, taken: Box[]): boolean {
  return taken.some((t) => b.x1 < t.x2 && t.x1 < b.x2 && b.y1 < t.y2 && t.y1 < b.y2);
}

// Color words models use, mapped to the Actilo palette.
const NAMED: Record<string, string> = {
  red: "#ef4444", orange: "#f97316", amber: "#f59e0b", yellow: "#eab308", green: "#22c55e",
  teal: "#14b8a6", cyan: "#06b6d4", blue: "#3b82f6", indigo: "#6366f1", purple: "#8b5cf6",
  violet: "#8b5cf6", pink: "#ec4899", magenta: "#d946ef", white: "#f8fafc", gray: "#94a3b8", grey: "#94a3b8",
};

/** Only #rgb / #rrggbb colors and the names above reach CSS. */
function safeColor(c: string | undefined): string {
  const v = (c ?? "").trim().toLowerCase();
  if (/^#([0-9a-f]{3}|[0-9a-f]{6})$/.test(v)) return v;
  return NAMED[v] ?? DEFAULT_COLOR;
}
