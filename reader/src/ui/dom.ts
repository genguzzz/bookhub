// Tiny DOM helpers and the reader's icon set (stroke icons, 24×24).

type Child = Node | string | null | undefined | false;
type Props = Record<string, unknown> & { class?: string; style?: string; on?: Record<string, (e: Event) => void> };

export function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Props | null = null, ...children: (Child | Child[])[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  if (props) {
    for (const [k, v] of Object.entries(props)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === "on") for (const [ev, fn] of Object.entries(v as Record<string, (e: Event) => void>)) el.addEventListener(ev, fn);
      else if (k === "class") el.className = String(v);
      else if (k === "style") el.setAttribute("style", String(v));
      else if (k === "html") el.innerHTML = String(v);
      else if (k in el && typeof v !== "string") (el as unknown as Record<string, unknown>)[k] = v;
      else el.setAttribute(k, v === true ? "" : String(v));
    }
  }
  for (const c of children.flat()) if (c !== null && c !== undefined && c !== false) el.append(c);
  return el;
}

const PATHS: Record<string, string> = {
  back: '<path d="M15 5l-7 7 7 7"/>',
  grid: '<rect x="4" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="4" y="13.5" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.2"/>',
  fit: '<rect x="6" y="3" width="12" height="18" rx="1.5"/><path d="M3 9v6M21 9v6"/>',
  next: '<path d="M6 6l6 6-6 6M13 6l6 6-6 6"/>',
  mode: '<rect x="3" y="5" width="8" height="14" rx="1"/><rect x="13" y="5" width="8" height="14" rx="1"/>',
  webtoon: '<rect x="7" y="2" width="10" height="20" rx="1.5"/><path d="M7 8.5h10M7 15h10"/>',
  pageLtr: '<rect x="4" y="3" width="11" height="18" rx="1.2"/><path d="M17 12h4M19 10l2 2-2 2"/>',
  pageRtl: '<rect x="9" y="3" width="11" height="18" rx="1.2"/><path d="M7 12H3M5 10l-2 2 2 2"/>',
  close: '<path d="M6 6l12 12M18 6L6 18"/>',
  bookmark: '<path d="M7 4h10v16l-5-4-5 4z"/>',
  bookmarkOn: '<path d="M7 4h10v16l-5-4-5 4z" fill="currentColor"/>',
  more: '<circle cx="5" cy="12" r="1.2" fill="currentColor"/><circle cx="12" cy="12" r="1.2" fill="currentColor"/><circle cx="19" cy="12" r="1.2" fill="currentColor"/>',
  toc: '<path d="M8 6h12M8 12h12M8 18h12"/><circle cx="4" cy="6" r=".8" fill="currentColor"/><circle cx="4" cy="12" r=".8" fill="currentColor"/><circle cx="4" cy="18" r=".8" fill="currentColor"/>',
  note: '<path d="M4 20h4L19 9l-4-4L4 16z"/><path d="M13.5 6.5l4 4"/>',
  search: '<circle cx="11" cy="11" r="6.5"/><path d="M20 20l-4.2-4.2"/>',
  settings: '<path d="M4 7h10M18 7h2M4 17h4M12 17h8"/><circle cx="16" cy="7" r="2"/><circle cx="10" cy="17" r="2"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  moon: '<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z"/>',
  copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
  trash: '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
  fullscreen: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
  refresh: '<path d="M20 12a8 8 0 1 1-2.3-5.7M20 4v5h-5"/>',
  awake: '<path d="M12 3v3M12 18v3M3 12h3M18 12h3"/><circle cx="12" cy="12" r="4"/>',
};

export function icon(name: keyof typeof PATHS | string): SVGSVGElement {
  const wrap = document.createElement("div");
  wrap.innerHTML = `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${PATHS[name] ?? ""}</svg>`;
  return wrap.firstElementChild as SVGSVGElement;
}

export function clamp(v: number, lo: number, hi: number) {
  return Math.min(hi, Math.max(lo, v));
}

export function pct(f: number) {
  return `${(f * 100).toFixed(f < 0.1 ? 1 : 0)}%`;
}

/** Remove an element after its exit transition (opacity/transform), with a timeout guard. */
export function leave(el: HTMLElement, cls = "show", ms = 320) {
  el.classList.remove(cls);
  setTimeout(() => el.remove(), ms);
}

// ---- settings form controls (text and comic settings sheets) ----
// Controls keep their own state and show a tap at once (the switch slides, the number changes, the chosen
// button lights up), then report the new value. Sheets are not rebuilt for a value change, so the transitions
// run and taps don't wait for a re-render.

/** Buttons of which one is on; tapping another moves `on` to it. */
function oneOf<T extends string>(box: HTMLElement, opts: [T, string][], cur: T | null, fn: (v: T) => void, btnClass = "") {
  for (const [v, label] of opts) {
    const b = h("button", { class: `${btnClass}${v === cur ? " on" : ""}`.trim(), "aria-pressed": String(v === cur) }, label);
    b.addEventListener("click", () => {
      if (b.classList.contains("on")) return;
      for (const x of Array.from(box.children)) {
        x.classList.toggle("on", x === b);
        x.setAttribute("aria-pressed", String(x === b));
      }
      fn(v);
    });
    box.append(b);
  }
  return box;
}

/** Chips; `cur` null: none chosen. */
export const chips = <T extends string>(opts: [T, string][], cur: T | null, fn: (v: T) => void) => oneOf(h("div", { class: "chips" }), opts, cur, fn, "chip");

/** Equal-width choices in one pill (alignment, page-turn style, …). */
export const seg = <T extends string>(opts: [T, string][], cur: T, fn: (v: T) => void) => oneOf(h("div", { class: "seg inline" }), opts, cur, fn);

export function toggle(on: boolean, fn: (v: boolean) => void, label: string) {
  const el = h("button", { class: `switch${on ? " on" : ""}`, role: "switch", "aria-checked": String(on), "aria-label": label });
  el.addEventListener("click", () => {
    const v = !el.classList.contains("on");
    el.classList.toggle("on", v);
    el.setAttribute("aria-checked", String(v));
    fn(v);
  });
  return el;
}

const round2 = (v: number) => Math.round(v * 100) / 100;

export function stepper(val: number, step: number, lo: number, hi: number, fmt: (v: number) => string, fn: (v: number) => void) {
  let cur = val;
  const out = h("span", null);
  const less = h("button", { "aria-label": "减小" }, "−");
  const more = h("button", { "aria-label": "增大" }, "+");
  const show = () => {
    out.textContent = fmt(cur);
    less.disabled = cur <= lo;
    more.disabled = cur >= hi;
  };
  const by = (d: number) => {
    const next = round2(clamp(cur + d, lo, hi));
    if (next === cur) return;
    cur = next;
    show();
    fn(cur);
  };
  less.addEventListener("click", () => by(-step));
  more.addEventListener("click", () => by(step));
  show();
  return h("div", { class: "stepper" }, less, out, more);
}

/** One row of a settings card: name on the left, control on the right (iOS grouped list). */
export const line = (name: string, ctl: HTMLElement, sub?: string) =>
  h("div", { class: "row" }, h("span", { class: "name" }, name, sub ? h("small", null, sub) : ""), ctl);

/** A settings group: a small heading (with an optional action on its right) over a card of rows and blocks. */
export const section = (label: string | [string, HTMLElement], ...kids: (HTMLElement | string)[]) => {
  const [title, action] = Array.isArray(label) ? label : [label, null];
  return h("div", { class: "grp" }, title || action ? h("div", { class: "grp-h" }, h("span", null, title), action) : "", h("div", { class: "card" }, ...kids));
};
