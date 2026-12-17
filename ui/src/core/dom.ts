// Tiny DOM helpers. Text always goes through textContent: captions and
// labels can contain on-screen text, which is untrusted.

type Attrs = Record<string, string | number | boolean | undefined>;

export function h<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Attrs = {},
  ...children: Array<Node | string | null | undefined | false>
): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false) continue;
    if (k === "class") el.className = String(v);
    else if (k === "text") el.textContent = String(v);
    else el.setAttribute(k, v === true ? "" : String(v));
  }
  for (const c of children) {
    if (c === null || c === undefined || c === false) continue;
    el.append(typeof c === "string" ? document.createTextNode(c) : c);
  }
  return el;
}

export function $(id: string): HTMLElement {
  const el = document.getElementById(id);
  if (!el) throw new Error(`#${id} not found`);
  return el;
}

/** Static icon markup (trusted, defined in code). 20x20 viewBox, stroke icons. */
export const ICONS = {
  mic: '<path d="M10 13a3 3 0 0 0 3-3V5a3 3 0 1 0-6 0v5a3 3 0 0 0 3 3Z"/><path d="M15.5 9.5a5.5 5.5 0 0 1-11 0M10 15v2.5"/>',
  stop: '<rect x="5.5" y="5.5" width="9" height="9" rx="2"/>',
  send: '<path d="M4 10h11M11 5.5 15.5 10 11 14.5"/>',
  chevron: '<path d="m6 8 4 4 4-4"/>',
  close: '<path d="m6 6 8 8M14 6l-8 8"/>',
  more: '<circle cx="5" cy="10" r="1"/><circle cx="10" cy="10" r="1"/><circle cx="15" cy="10" r="1"/>',
  check: '<path d="m5 10.5 3.2 3.2L15 7"/>',
  shield: '<path d="M10 3 4.5 5v4.5c0 3.4 2.3 6.2 5.5 7.5 3.2-1.3 5.5-4.1 5.5-7.5V5L10 3Z"/>',
  eye: '<path d="M2.5 10c1.8-3.4 4.3-5 7.5-5s5.7 1.6 7.5 5c-1.8 3.4-4.3 5-7.5 5s-5.7-1.6-7.5-5Z"/><circle cx="10" cy="10" r="2.2"/>',
  grip: '<circle cx="7.5" cy="6" r=".9"/><circle cx="12.5" cy="6" r=".9"/><circle cx="7.5" cy="10" r=".9"/><circle cx="12.5" cy="10" r=".9"/><circle cx="7.5" cy="14" r=".9"/><circle cx="12.5" cy="14" r=".9"/>',
} as const;

export function icon(name: keyof typeof ICONS, cls = "icon"): SVGSVGElement {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 20 20");
  s.setAttribute("class", cls);
  s.setAttribute("aria-hidden", "true");
  s.innerHTML = ICONS[name];
  return s;
}
