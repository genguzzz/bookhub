// Comic reader chrome (docs/READER.md §3 "Comics"), separate from the text reader's: tap layouts instead of the 3×3
// grid, a bottom panel with the page slider (reversed for right-to-left) and Reading mode / Pages / Fit / Next chapter / Settings, a
// page-number pill while reading, a tabbed settings sheet (Mode / Display / Controls) and a page grid. Modelled on Mihon
// (Tachiyomi) and Kavita.
import type { ComicSettings, ReaderSettings, TapAction } from "@shared/reader-protocol";
import type { Relocation } from "../engine";
import { chips, h, icon, line, section, stepper, toggle } from "./dom";

type C = ComicSettings;

/** Zone (0..8, row-major; the engine already mirrors columns for right-to-left) → action. The centre always opens
 * the menu, so a zoomed page (whose taps arrive as the centre) never turns. */
const TAPS: Record<C["tapLayout"], TapAction[]> = {
  l: ["prev", "prev", "next", "prev", "menu", "next", "prev", "next", "next"],
  lr: ["prev", "menu", "next", "prev", "menu", "next", "prev", "menu", "next"],
  kindle: ["prev", "next", "next", "prev", "menu", "next", "prev", "next", "next"],
  off: ["menu", "menu", "menu", "menu", "menu", "menu", "menu", "menu", "menu"],
};
const TAP_NAMES: Record<C["tapLayout"], string> = { l: "L 形", lr: "左右", kindle: "Kindle", off: "关闭" };

export function comicTap(c: C, zone: number): TapAction {
  const a = (TAPS[c.tapLayout] ?? TAPS.l)[zone] ?? "menu";
  if (!c.tapInvert) return a;
  return a === "prev" ? "next" : a === "next" ? "prev" : a;
}

const FIT_NAMES: Record<C["fit"], string> = { screen: "整页", width: "适应宽度", height: "适应高度", original: "原始大小" };
const FIT_ORDER: C["fit"][] = ["screen", "width", "height", "original"];

/** What the comic chrome needs from the reader chrome (ui/index.ts Chrome). */
export interface ComicHost {
  settings(): ReaderSettings;
  setSettings(s: ReaderSettings, comicAuto?: boolean): void;
  goto(target: { href: string }): void;
  next(): { bookId: number; title: string } | null;
  openNext(): void;
  thumbnail(i: number): Promise<string> | null;
  openSheet(title: string, body: HTMLElement, extra?: HTMLElement[], onClose?: () => void): HTMLElement;
  closeSheet(): void;
  toast(title: string, body?: string): void;
}

/** The bottom panel and the page pill. */
export class ComicPanel {
  readonly el: HTMLElement;
  readonly pill: HTMLElement;
  private slider: HTMLInputElement;
  private cur: HTMLElement;
  private total: HTMLElement;
  private fitBtn: HTMLElement;
  private nextBtn: HTMLElement;
  private sliding = false;
  private pages = 0;
  private page = 0;

  constructor(private host: ComicHost) {
    this.slider = h("input", { type: "range", min: "0", max: "0", step: "1", value: "0", "aria-label": "页码" });
    this.cur = h("span", { class: "cnum" }, "1");
    this.total = h("span", { class: "cnum" }, "1");
    this.slider.addEventListener("pointerdown", () => (this.sliding = true));
    this.slider.addEventListener("input", () => {
      this.cur.textContent = String(Number(this.slider.value) + 1);
      this.fill();
    });
    this.slider.addEventListener("change", () => {
      this.sliding = false;
      this.host.goto({ href: `#page=${this.slider.value}` });
    });
    const tab = (name: string, label: string, fn: () => void) => h("button", { class: "tb", on: { click: fn } }, icon(name), h("span", null, label));
    this.fitBtn = tab("fit", "适应", () => this.cycleFit());
    this.nextBtn = tab("next", "下一话", () => this.host.openNext());
    this.el = h(
      "div",
      { class: "bar bottom cbottom" },
      h("div", { class: "cprog" }, this.cur, this.slider, this.total),
      h(
        "div",
        { class: "tabs ctabs" },
        tab("mode", "阅读模式", () => openComicSettings(this.host, "mode")),
        tab("grid", "页面", () => openPageGrid(this.host, this.pages, this.page)),
        this.fitBtn,
        this.nextBtn,
        tab("settings", "设置", () => openComicSettings(this.host, "display")),
      ),
    );
    this.pill = h("div", { class: "pgnum", "aria-hidden": "true" });
  }

  update(r: Relocation, s: ReaderSettings) {
    const p = r.page;
    if (!p) return;
    this.pages = p.total;
    this.page = p.current - 1;
    this.slider.max = String(Math.max(0, p.total - 1));
    this.slider.disabled = p.total <= 1;
    // right-to-left comics: the slider runs the way the pages turn
    this.slider.style.direction = s.comic.direction === "rtl" && s.comic.mode !== "webtoon" ? "rtl" : "ltr";
    if (!this.sliding) {
      this.slider.value = String(p.current - 1);
      this.cur.textContent = String(p.current);
    }
    this.total.textContent = String(p.total);
    this.fill();
    this.pill.textContent = `${p.current} / ${p.total}`;
    this.refresh(s);
  }

  /** Buttons that follow the settings and the book. */
  refresh(s: ReaderSettings) {
    this.fitBtn.querySelector("span")!.textContent = s.comic.mode === "webtoon" ? "条漫" : FIT_NAMES[s.comic.fit];
    this.fitBtn.toggleAttribute("disabled", s.comic.mode === "webtoon");
    this.nextBtn.hidden = !this.host.next();
  }

  private fill() {
    const max = Number(this.slider.max) || 1;
    const f = (Number(this.slider.value) / max) * 100;
    this.slider.style.setProperty("--fill", `${f}%`);
  }

  private cycleFit() {
    const s = this.host.settings();
    const fit = FIT_ORDER[(FIT_ORDER.indexOf(s.comic.fit) + 1) % FIT_ORDER.length];
    this.host.setSettings({ ...s, comic: { ...s.comic, fit } });
    this.host.toast(FIT_NAMES[fit]);
    this.refresh(this.host.settings());
  }
}

// ---------- settings sheet ----------

type Tab = "mode" | "display" | "touch";
const TAB_NAMES: [Tab, string][] = [["mode", "模式"], ["display", "显示"], ["touch", "操作"]];

/** The Reading mode cards: mode + direction together, the way readers think of them. */
const MODES: { id: string; label: string; sub: string; icon: string; apply: Partial<C> }[] = [
  { id: "ltr", label: "从左到右", sub: "单页", icon: "pageLtr", apply: { mode: "single", direction: "ltr" } },
  { id: "rtl", label: "从右到左", sub: "单页 · 日漫", icon: "pageRtl", apply: { mode: "single", direction: "rtl" } },
  { id: "double", label: "双页", sub: "横屏或平板", icon: "mode", apply: { mode: "double" } },
  { id: "webtoon", label: "条漫", sub: "上下连续滚动", icon: "webtoon", apply: { mode: "webtoon" } },
];
const modeId = (c: C) => (c.mode === "webtoon" ? "webtoon" : c.mode === "double" ? "double" : c.direction);

export function openComicSettings(host: ComicHost, start: Tab) {
  let tab: Tab = start;
  const seg = h("div", { class: "seg" });
  const body = h("div", { class: "sheet-body grouped" });
  const render = () => {
    seg.replaceChildren(...TAB_NAMES.map(([t, label]) => h("button", { class: t === tab ? "on" : "", on: { click: () => { tab = t; render(); } } }, label)));
    body.replaceChildren(...rows(host, tab, render));
  };
  host.openSheet("阅读设置", body, [seg]);
  render();
}

function rows(host: ComicHost, tab: Tab, rerender: () => void): HTMLElement[] {
  const s = host.settings();
  const c = s.comic;
  // mode and direction belong to the comic (a manga reads right-to-left): saved for this book; the rest globally
  const set = (patch: Partial<C>, perBook = false) => {
    const now = host.settings();
    host.setSettings({ ...now, comic: { ...now.comic, ...patch } }, perBook);
    // controls update themselves (ui/dom.ts); rebuild only when other sections or the tap diagrams change, after the
    // tapped control's transition
    if ("mode" in patch || "tapLayout" in patch || "tapInvert" in patch) setTimeout(rerender, 240);
  };
  const paged = c.mode !== "webtoon";
  if (tab === "mode") {
    const cur = modeId(c);
    const cards = MODES.map((m) =>
      h("button", { class: `mcard${m.id === cur ? " on" : ""}`, "aria-pressed": String(m.id === cur), on: { click: () => set(m.apply, true) } },
        icon(m.icon), h("b", null, m.label), h("small", null, m.sub)));
    const out = [section("阅读模式", h("div", { class: "mcards" }, ...cards))];
    if (c.mode === "double") {
      out.push(section("双页", line("翻页方向", chips([["ltr", "从左到右"], ["rtl", "从右到左"]], c.direction, (v) => set({ direction: v }, true))),
        line("封面单独显示", toggle(c.coverAlone, (v) => set({ coverAlone: v }), "封面单独显示"))));
    }
    if (paged) out.push(section("翻页动画", chips([["slide", "滑动"], ["curl", "仿真"], ["none", "无"]], c.turnMode, (v) => set({ turnMode: v }))));
    return out;
  }
  if (tab === "display") {
    const out: HTMLElement[] = [];
    if (paged) out.push(section("页面适应", chips(FIT_ORDER.map((f) => [f, FIT_NAMES[f]] as [C["fit"], string]), c.fit, (v) => set({ fit: v }))));
    else out.push(section("条漫", line("页间距", stepper(c.webtoonGap, 4, 0, 40, (v) => `${v}px`, (v) => set({ webtoonGap: v })))));
    out.push(
      section("背景", chips([["auto", "跟随深浅色"], ["black", "黑"], ["white", "白"]], c.background, (v) => set({ background: v }))),
      section("页面信息", line("显示页码", toggle(c.pageNumber, (v) => set({ pageNumber: v }), "显示页码"))),
      brightness(host),
    );
    return out;
  }
  // Controls
  const diagram = (layout: C["tapLayout"]) =>
    h("div", { class: "tapmap" }, ...(TAPS[layout]).map((a) => h("i", { class: `z-${c.tapInvert && a !== "menu" ? (a === "prev" ? "next" : "prev") : a}` })));
  const layouts = (Object.keys(TAPS) as C["tapLayout"][]).map((l) =>
    h("button", { class: `tcard${c.tapLayout === l ? " on" : ""}`, on: { click: () => set({ tapLayout: l }) } }, diagram(l), h("small", null, TAP_NAMES[l])));
  return [
    section("点击区域", h("div", { class: "tcards" }, ...layouts),
      h("div", { class: "hint tapkey" }, h("i", { class: "z-prev" }), "上一页", h("i", { class: "z-next" }), "下一页", h("i", { class: "z-menu" }), "菜单"),
      line("反转左右", toggle(c.tapInvert, (v) => set({ tapInvert: v }), "反转左右"))),
    section("手势", line("双击放大", toggle(c.doubleTapZoom, (v) => set({ doubleTapZoom: v }), "双击放大"))),
    section("加载", line("预加载页数", stepper(c.preload, 1, 1, 10, (v) => `${v}`, (v) => set({ preload: v })))),
    section("屏幕", line("阅读时保持常亮", toggle(s.keepAwake, (v) => host.setSettings({ ...host.settings(), keepAwake: v }), "保持常亮"))),
  ];
}

function brightness(host: ComicHost): HTMLElement {
  const s = host.settings();
  const bright = h("input", { type: "range", min: "5", max: "100", value: String(Math.round((s.brightness ?? 1) * 100)), "aria-label": "亮度" });
  bright.style.setProperty("--fill", `${(s.brightness ?? 1) * 100}%`);
  bright.disabled = s.brightness === null;
  bright.addEventListener("input", () => {
    const v = Number(bright.value) / 100;
    bright.style.setProperty("--fill", `${v * 100}%`);
    host.setSettings({ ...host.settings(), brightness: v });
  });
  return section("亮度", h("div", { class: "row slider" }, icon("sun"), bright),
    line("跟随系统", toggle(s.brightness === null, (v) => {
      bright.disabled = v;
      host.setSettings({ ...host.settings(), brightness: v ? null : Number(bright.value) / 100 });
    }, "亮度跟随系统")));
}

// ---------- page grid ----------

export function openPageGrid(host: ComicHost, pages: number, current: number) {
  const grid = h("div", { class: "pgrid" });
  const io = new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (!e.isIntersecting) continue;
      const cell = e.target as HTMLElement;
      io.unobserve(cell);
      const t = host.thumbnail(Number(cell.dataset.i));
      t?.then((u) => {
        const img = cell.querySelector("img")!;
        img.src = u;
        img.classList.remove("loading");
      }, () => cell.classList.add("failed"));
    }
  }, { root: null, rootMargin: "200px" });
  for (let i = 0; i < pages; i++) {
    const cell = h("button", { class: `pcell${i === current ? " on" : ""}`, "data-i": String(i), "aria-label": `第 ${i + 1} 页`, on: { click: () => { host.closeSheet(); host.goto({ href: `#page=${i}` }); } } },
      h("img", { class: "loading", alt: "" }), h("span", null, String(i + 1)));
    grid.append(cell);
  }
  const body = h("div", { class: "sheet-body" }, grid);
  host.openSheet(`页面 · 共 ${pages} 页`, body, [], () => io.disconnect());
  for (const cell of grid.children) io.observe(cell);
  requestAnimationFrame(() => (grid.children[current] as HTMLElement | undefined)?.scrollIntoView({ block: "center" }));
}
