// Reader chrome (docs/READER.md §1): top bar (back, title, bookmark, more), bottom bar (chapter −/+, progress
// slider with chapter preview, TOC / Notes / Search / Settings), sheets, selection menu, prompts, toasts, loading/error.
import type { Annotation, HighlightColor } from "@shared/api-types";
import type { Locator, ReaderSettings, TapAction, TocItem, TurnMode } from "@shared/reader-protocol";
import type { Relocation, SearchHit, SelectionInfo } from "../engine";
import { FONT_NAMES, fontInstalled, HIGHLIGHT_COLORS, LATIN_FONT_NAMES, THEME_ORDER, THEMES, type ThemeColors } from "../themes";
import { chips, clamp, h, icon, line, pct, section, seg, stepper, toggle } from "./dom";
import { ComicPanel, openComicSettings, type ComicHost } from "./comic";
import "./style.css";

export interface ReaderApi {
  settings(): ReaderSettings;
  kind(): "text" | "comic" | null;
  platform(): "web" | "ios";
  title(): string;
  toc(): TocItem[];
  currentHref(): string | null;
  annotations(): Annotation[];
  canAnnotate(): boolean;
  chapterAt(fraction: number): string | null;
  /** Text books: the page on screen is Latin-script text. */
  latin(): boolean;
  setSettings(s: ReaderSettings, comicAuto?: boolean): void;
  bookScope: boolean;
  goto(target: Locator | { href: string } | { fraction: number }): void;
  stepChapter(dir: 1 | -1): void;
  close(): void;
  toggleBookmark(): void;
  search(q: string, onHit: (h: SearchHit) => void, signal: AbortSignal): Promise<void>;
  clearSearch(): void;
  createAnnotation(sel: SelectionInfo, kind: "highlight" | "note", color: HighlightColor, style: Annotation["style"], note: string | null): void;
  updateAnnotation(id: number, patch: Partial<Pick<Annotation, "note" | "color" | "style">>): void;
  deleteAnnotation(id: number): void;
  clearSelection(): void;
  haptic(style: "light" | "selection" | "success"): void;
  /** Comics: a small image of page i for the page grid. */
  thumbnail(i: number): Promise<string> | null;
  next(): { bookId: number; title: string } | null;
  openNext(): void;
  reopen(): void;
}

const TURN_NAMES: Record<TurnMode, string> = { curl: "仿真", slide: "滑动", cover: "覆盖", none: "无动画", scroll: "上下滚动" };
const ZONE_NAMES: Record<TapAction, string> = { prev: "上一页", next: "下一页", menu: "菜单", none: "无" };
const ZONE_CYCLE: TapAction[] = ["prev", "menu", "next", "none"];

export class Chrome {
  readonly root: HTMLElement;
  readonly page: HTMLElement;
  readonly fx: HTMLCanvasElement;
  private top: HTMLElement;
  private bottom: HTMLElement;
  private titleEl: HTMLElement;
  private comic: ComicPanel;
  private bmBtn: HTMLButtonElement;
  private slider: HTMLInputElement;
  private valEl: HTMLElement;
  private bubble: HTMLElement;
  private prevCh: HTMLButtonElement;
  private nextCh: HTMLButtonElement;
  private ftr: HTMLElement;
  private ribbon: HTMLElement;
  private dim: HTMLElement;
  private cover: HTMLElement;
  private menuOn = false;
  private sheet: { el: HTMLElement; backdrop: HTMLElement; onClose?: () => void; hover: boolean } | null = null;
  /** Options for the next openSheet (set by the edge hot zones; comic sheets open through ComicHost). */
  private sheetOpts: { side?: "left"; hover?: boolean } = {};
  private edgeTimer: ReturnType<typeof setTimeout> | undefined;
  private selMenu: HTMLElement | null = null;
  private selKind: "selection" | "annotation" | null = null;
  private pop: HTMLElement | null = null;
  private dialog: { el: HTMLElement; backdrop: HTMLElement } | null = null;
  private promptEl: HTMLElement | null = null;
  private toastEl: HTMLElement;
  private toastTimer: ReturnType<typeof setTimeout> | undefined;
  private rel: Relocation | null = null;
  private sliding = false;
  private clockTimer: ReturnType<typeof setInterval>;
  private colors: ThemeColors = THEMES.day;
  private searchState = { query: "", hits: [] as SearchHit[] };
  onMenu: (visible: boolean) => void = () => {};

  constructor(private api: ReaderApi, mount: HTMLElement) {
    this.root = mount;
    this.page = h("div", { class: "page" });
    const book = h("div", { class: "book" });
    this.ftr = h("div", { class: "ftr" });
    this.ribbon = h("div", { class: "ribbon" });
    const end = h("div", { class: "comic-end" });
    this.dim = h("div", { class: "dim" });
    this.page.append(book, this.ftr, this.ribbon, end);
    this.fx = h("canvas", { class: "fx" });
    const stage = h("div", { class: "stage" }, this.page, this.fx, this.dim);

    this.titleEl = h("div", { class: "title" });
    this.bmBtn = h("button", { class: "ib bm", title: "书签", "aria-label": "书签", on: { click: () => this.api.toggleBookmark() } }, icon("bookmark"));
    this.top = h(
      "div",
      { class: "bar top" },
      h("button", { class: "ib", title: "关闭", "aria-label": "关闭", on: { click: () => this.api.close() } }, icon("close")),
      this.titleEl,
      this.bmBtn,
      h("button", { class: "ib", title: "更多", "aria-label": "更多", on: { click: (e) => this.openMore(e.currentTarget as HTMLElement) } }, icon("more")),
    );

    this.slider = h("input", { type: "range", min: "0", max: "1000", value: "0", "aria-label": "阅读进度" });
    this.valEl = h("span", { class: "val" }, "0%");
    this.bubble = h("div", { class: "bubble" });
    this.prevCh = h("button", { class: "step", on: { click: () => this.api.stepChapter(-1) } }, "上一章");
    this.nextCh = h("button", { class: "step", on: { click: () => this.api.stepChapter(1) } }, "下一章");
    const progWrap = h("div", { style: "position:relative;flex:1;display:flex" }, this.slider, this.bubble);
    this.slider.addEventListener("input", () => this.onSlide());
    this.slider.addEventListener("pointerdown", () => (this.sliding = true));
    this.slider.addEventListener("change", () => {
      this.sliding = false;
      this.bubble.classList.remove("show");
      this.api.goto({ fraction: Number(this.slider.value) / 1000 });
    });
    const tab = (name: string, label: string, fn: () => void) => h("button", { class: "tb", on: { click: fn } }, icon(name), label);
    this.bottom = h(
      "div",
      { class: "bar bottom tbottom" },
      h("div", { class: "prog" }, this.prevCh, progWrap, this.valEl, this.nextCh),
      h(
        "div",
        { class: "tabs" },
        tab("toc", "目录", () => this.openToc("toc")),
        tab("note", "笔记", () => this.openToc("notes")),
        tab("search", "搜索", () => this.openSearch()),
        tab("settings", "主题与设置", () => this.openSettings()),
      ),
    );
    this.cover = h("div", { class: "cover" });
    this.toastEl = h("div", { class: "toast", role: "status" });
    this.comic = new ComicPanel(this.comicHost());
    this.root.append(stage, this.top, this.bottom, this.comic.el, this.comic.pill, this.cover, this.toastEl, ...this.edges());
    this.clockTimer = setInterval(() => this.renderFooter(), 30_000);
  }

  // ---------- theme / layout ----------
  applyTheme(c: ThemeColors, s: ReaderSettings, platform: "web" | "ios") {
    this.colors = c;
    const st = document.documentElement.style;
    st.setProperty("--page-bg", c.bg);
    st.background = c.bg; // reader.html's boot script set it before the first paint
    st.setProperty("--page-fg", c.fg);
    st.setProperty("--bh-page-bg", c.bg);
    st.setProperty("--ui-bar", c.ui.bar);
    st.setProperty("--ui-text", c.ui.text);
    st.setProperty("--ui-soft", c.ui.soft);
    st.setProperty("--ui-line", c.ui.line);
    st.setProperty("--ui-accent", c.ui.accent);
    st.setProperty("--ui-sheet", c.ui.sheet);
    st.setProperty("--ui-chip", c.ui.chip);
    st.setProperty("--ui-group", c.ui.group);
    st.setProperty("--ui-card", c.ui.card);
    st.setProperty("--ui-ctl", c.ui.ctl);
    st.setProperty("--mx", `${this.api.kind() === "comic" ? 12 : s.marginX}px`);
    document.documentElement.dataset.turn = s.turnMode;
    this.root.classList.toggle("no-pgnum", !s.comic.pageNumber);
    if (this.api.kind() === "comic") this.comic.refresh(s);
    document.documentElement.style.colorScheme = c.dark ? "dark" : "light";
    // brightness: the web dims the book itself; the app sets the screen brightness
    this.dim.style.opacity = platform === "web" && s.brightness !== null ? String((1 - s.brightness) * 0.75) : "0";
    this.renderFooter();
  }

  setSafeArea(a: { top: number; bottom: number; left: number; right: number }) {
    const st = document.documentElement.style;
    st.setProperty("--safe-top", `${a.top}px`);
    st.setProperty("--safe-bottom", `${a.bottom}px`);
    st.setProperty("--safe-left", `${a.left}px`);
    st.setProperty("--safe-right", `${a.right}px`);
  }

  /** Text and comics have different chrome (ui/comic.ts): bottom panel, tap layouts, settings sheet. */
  setKind(kind: "text" | "comic") {
    this.root.classList.toggle("comic-ui", kind === "comic");
  }

  private comicHost(): ComicHost {
    return {
      settings: () => this.api.settings(),
      setSettings: (s, auto) => this.api.setSettings(s, auto),
      goto: (t) => this.api.goto(t),
      next: () => this.api.next(),
      openNext: () => this.api.openNext(),
      thumbnail: (i) => this.api.thumbnail(i),
      openSheet: (title, body, extra, onClose) => this.openSheet(title, body, extra, onClose),
      closeSheet: () => this.closeSheet(),
      toast: (title, body) => this.toast(title, body),
    };
  }

  setTitle(t: string) {
    this.titleEl.textContent = t;
    document.title = t;
  }

  // ---------- loading / errors ----------
  showLoading(msg = "正在打开…") {
    this.cover.className = "cover";
    this.cover.replaceChildren(
      h("div", { class: "skel" }, h("div", { class: "ln t" }), ...Array.from({ length: 9 }, (_, i) => h("div", { class: "ln", style: `width:${[100, 96, 100, 88, 100, 93, 100, 72, 0][i] || 60}%` })), h("div", { class: "msg" }, msg)),
    );
  }

  hideLoading() {
    this.cover.classList.add("hide");
  }

  showError(message: string) {
    this.cover.className = "cover";
    this.cover.replaceChildren(
      h(
        "div",
        { class: "err-box" },
        h("h3", null, "未能打开这本书"),
        h("p", null, message),
        h(
          "div",
          { class: "actions" },
          h("button", { class: "btn", on: { click: () => this.api.close() } }, "返回"),
          h("button", { class: "btn primary", on: { click: () => this.api.reopen() } }, "重试"),
        ),
      ),
    );
  }

  setEnd() {
    const end = this.page.querySelector(".comic-end")!;
    const next = this.api.next();
    end.replaceChildren(
      h(
        "div",
        { class: "card" },
        h("h2", null, "已读完"),
        h("p", null, next ? `下一本：${next.title}` : "这是这个系列的最后一本"),
        next
          ? h("button", { class: "btn primary", on: { click: () => this.api.openNext() } }, "继续阅读下一本")
          : h("button", { class: "btn", on: { click: () => this.api.close() } }, "返回书架"),
      ),
    );
  }

  // ---------- menu ----------
  get menuVisible() {
    return this.menuOn;
  }

  toggleMenu(on = !this.menuOn) {
    if (on === this.menuOn) return;
    this.menuOn = on;
    this.root.classList.toggle("menu-on", on);
    this.closePop();
    this.onMenu(on);
  }

  /** Close the topmost layer. Returns false if nothing was open. */
  dismiss(): boolean {
    if (this.dialog) return this.closeDialog(), true;
    if (this.pop) return this.closePop(), true;
    if (this.selMenu) return this.hideSelection(), true;
    if (this.sheet) return this.closeSheet(), true;
    if (this.menuOn) return this.toggleMenu(false), true;
    return false;
  }

  get layerOpen() {
    return !!(this.dialog || this.sheet || this.pop || this.selMenu);
  }

  // ---------- progress ----------
  relocate(r: Relocation, bookmarked: boolean) {
    this.rel = r;
    if (this.api.kind() === "comic") this.comic.update(r, this.api.settings());
    if (!this.sliding) {
      this.slider.value = String(Math.round(r.percentage * 1000));
      this.slider.style.setProperty("--fill", `${r.percentage * 100}%`);
    }
    this.valEl.textContent = pct(r.percentage);
    const hasToc = this.api.toc().length > 0;
    this.prevCh.disabled = !hasToc;
    this.nextCh.disabled = !hasToc;
    this.ribbon.classList.toggle("on", bookmarked);
    this.bmBtn.replaceChildren(icon(bookmarked ? "bookmarkOn" : "bookmark"));
    this.bmBtn.classList.toggle("on", bookmarked);
    this.renderFooter();
  }

  private onSlide() {
    const f = Number(this.slider.value) / 1000;
    this.slider.style.setProperty("--fill", `${f * 100}%`);
    const label = this.api.chapterAt(f);
    this.bubble.replaceChildren(h("b", null, pct(f)), label ?? "");
    this.bubble.style.left = `${clamp(f * 100, 12, 88)}%`;
    this.bubble.classList.add("show");
    this.valEl.textContent = pct(f);
  }

  private renderFooter() {
    const s = this.api.settings();
    const r = this.rel;
    if (!r || this.api.kind() === null) {
      this.ftr.replaceChildren();
      return;
    }
    const f = s.footer;
    const now = new Date();
    const clock = `${String(now.getHours()).padStart(2, "0")}:${String(now.getMinutes()).padStart(2, "0")}`;
    const scroll = s.turnMode === "scroll" && this.api.kind() === "text";
    this.ftr.replaceChildren(
      h("span", { class: "ch" }, f.chapter && r.chapter ? r.chapter : ""),
      f.page && r.page && !scroll ? h("span", { class: "pg" }, `${r.page.current} / ${r.page.total}`) : "",
      h("span", { class: "rt" }, f.progress ? h("span", null, pct(r.percentage)) : "", f.clock ? h("span", null, clock) : ""),
    );
  }

  // ---------- more ----------
  private openMore(anchor: HTMLElement) {
    if (this.pop) return this.closePop();
    const r = anchor.getBoundingClientRect();
    const s = this.api.settings();
    const rows: HTMLElement[] = [];
    if (this.api.platform() === "web" && document.fullscreenEnabled) {
      rows.push(
        h("button", { class: "row-btn", on: { click: () => { this.closePop(); if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen().catch(() => this.toast("未能进入全屏", undefined, true)); } } },
          icon("fullscreen"), document.fullscreenElement ? "退出全屏" : "全屏阅读"),
      );
    }
    rows.push(
      h("button", { class: "row-btn", on: { click: () => { this.closePop(); this.api.setSettings({ ...s, keepAwake: !s.keepAwake }); this.toast(s.keepAwake ? "已关闭屏幕常亮" : "已开启屏幕常亮"); } } },
        icon("awake"), s.keepAwake ? "关闭屏幕常亮" : "保持屏幕常亮"),
      h("button", { class: "row-btn", on: { click: () => { this.closePop(); this.api.reopen(); } } }, icon("refresh"), "重新打开"),
    );
    this.pop = h("div", { class: "pop", style: `top:${r.bottom + 6}px;right:${Math.max(8, innerWidth - r.right)}px` }, ...rows);
    this.root.append(this.pop);
    setTimeout(() => document.addEventListener("pointerdown", this.popOutside, { once: true }), 0);
  }

  private popOutside = (e: Event) => {
    if (this.pop && !this.pop.contains(e.target as Node)) this.closePop();
    else if (this.pop) document.addEventListener("pointerdown", this.popOutside, { once: true });
  };

  private closePop() {
    this.pop?.remove();
    this.pop = null;
  }

  // ---------- edge hot zones (desktop) ----------
  /** Mouse at the left edge shows the TOC, at the right edge Theme & settings, as side panels that close again when the
   * mouse goes back to the page. CSS shows the strips only with a fine hovering pointer on a wide window. */
  private edges(): HTMLElement[] {
    return (["left", "right"] as const).map((side) => {
      const el = h("div", { class: `edge ${side}`, "aria-hidden": "true" });
      el.addEventListener("mouseenter", () => {
        clearTimeout(this.edgeTimer);
        this.edgeTimer = setTimeout(() => this.openFromEdge(side), 140);
      });
      el.addEventListener("mouseleave", () => clearTimeout(this.edgeTimer));
      el.addEventListener("click", () => this.openFromEdge(side));
      return el;
    });
  }

  private openFromEdge(side: "left" | "right") {
    clearTimeout(this.edgeTimer);
    if (this.dialog || this.selMenu || this.pop || this.api.kind() === null) return;
    if (this.sheet && !this.sheet.hover) return; // a panel opened from the menu stays until closed
    if (this.sheet?.hover && this.sheet.el.classList.contains("left") === (side === "left")) return;
    this.closePop();
    if (this.menuOn) this.toggleMenu(false);
    this.sheetOpts = { hover: true, side: side === "left" ? "left" : undefined };
    if (side === "left") this.openToc("toc");
    else this.openSettings();
  }

  // ---------- sheets ----------
  private openSheet(title: string, body: HTMLElement, extra: HTMLElement[] = [], onClose?: () => void) {
    this.closeSheet(true);
    const opts = this.sheetOpts;
    this.sheetOpts = {};
    const backdrop = h("div", { class: `backdrop${opts.hover ? " clear" : ""}`, on: { click: () => this.closeSheet() } });
    const el = h(
      "div",
      { class: `sheet${opts.side === "left" ? " left" : ""}${opts.hover ? " hover" : ""}`, role: "dialog", "aria-label": title },
      h("div", { class: "grip" }),
      h("div", { class: "sheet-head" }, h("h3", null, title), h("button", { class: "ib", "aria-label": "关闭", on: { click: () => this.closeSheet() } }, icon("close"))),
      ...extra,
      body,
    );
    this.root.append(backdrop, el);
    requestAnimationFrame(() => {
      backdrop.classList.add("show");
      el.classList.add("show");
    });
    this.sheet = { el, backdrop, onClose, hover: !!opts.hover };
    this.dragToClose(el);
    if (opts.hover) {
      // a panel shown by hovering an edge closes when the mouse leaves it for the page
      let t: ReturnType<typeof setTimeout> | undefined;
      el.addEventListener("mouseleave", () => {
        clearTimeout(t);
        t = setTimeout(() => {
          if (this.sheet?.el === el && this.sheet.hover && !el.matches(":hover") && !el.contains(document.activeElement)) this.closeSheet();
        }, 260);
      });
      el.addEventListener("mouseenter", () => clearTimeout(t));
      // working in the panel (typing, a click) keeps it open like one opened from the menu
      el.addEventListener("keydown", () => this.sheet?.el === el && (this.sheet.hover = false));
    }
    return el;
  }

  private dragToClose(el: HTMLElement) {
    const grip = el.querySelector(".grip") as HTMLElement;
    const head = el.querySelector(".sheet-head") as HTMLElement;
    let y0 = -1;
    let captured = false;
    const down = (e: PointerEvent) => {
      // buttons in the header (Close) keep their click: the drag never starts on them
      if (innerWidth >= 760 || (e.target as Element).closest("button")) return;
      y0 = e.clientY;
      captured = false;
      el.style.transition = "none";
    };
    const move = (e: PointerEvent) => {
      if (y0 < 0) return;
      if (!captured && Math.abs(e.clientY - y0) > 4) {
        captured = true;
        (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
      }
      el.style.transform = `translateY(${Math.max(0, e.clientY - y0)}px)`;
    };
    const up = (e: PointerEvent) => {
      if (y0 < 0) return;
      const dy = e.clientY - y0;
      y0 = -1;
      captured = false;
      el.style.transition = "";
      el.style.transform = "";
      if (dy > 90) this.closeSheet();
    };
    for (const t of [grip, head]) {
      t.addEventListener("pointerdown", down);
      t.addEventListener("pointermove", move);
      t.addEventListener("pointerup", up);
      t.addEventListener("pointercancel", up);
    }
  }

  closeSheet(immediate = false) {
    const s = this.sheet;
    if (!s) return;
    this.sheet = null;
    s.onClose?.();
    if (immediate) {
      s.el.remove();
      s.backdrop.remove();
      return;
    }
    s.el.classList.remove("show");
    s.backdrop.classList.remove("show");
    setTimeout(() => {
      s.el.remove();
      s.backdrop.remove();
    }, 320);
  }

  // TOC / bookmarks / notes
  openToc(tab: "toc" | "bookmarks" | "notes") {
    const body = h("div", { class: "sheet-body" });
    const seg = h("div", { class: "seg" });
    const tabs: [typeof tab, string][] = [["toc", "目录"], ["bookmarks", "书签"], ["notes", "笔记"]];
    const render = (t: typeof tab) => {
      seg.replaceChildren(...tabs.map(([k, label]) => h("button", { class: k === t ? "on" : "", on: { click: () => render(k) } }, label)));
      body.replaceChildren(t === "toc" ? this.tocList() : this.annotationList(t === "bookmarks" ? "bookmark" : "note"));
      body.scrollTop = 0;
      if (t === "toc") body.querySelector(".cur")?.scrollIntoView({ block: "center" });
    };
    this.sheetOpts = { ...this.sheetOpts, side: "left" };
    this.openSheet(this.api.title() || "目录", body, [seg]);
    render(tab);
  }

  private tocList(): HTMLElement {
    const toc = this.api.toc();
    if (!toc.length) return h("div", { class: "empty" }, this.api.kind() === "comic" ? "这本书没有目录，可以拖动进度条跳页" : "这本书没有目录");
    const cur = this.api.currentHref();
    const list = h("div", { class: "toc" });
    const walk = (items: TocItem[]) => {
      for (const t of items) {
        const a = h("a", { style: `padding-left:${6 + t.level * 16}px`, class: cur && sameHref(cur, t.href) ? "cur" : "" }, t.label);
        a.addEventListener("click", () => {
          if (!t.href) return;
          this.api.goto({ href: t.href });
          this.closeSheet();
          this.toggleMenu(false);
        });
        list.append(a);
        if (t.children) walk(t.children);
      }
    };
    walk(toc);
    return list;
  }

  private annotationList(kind: "bookmark" | "note"): HTMLElement {
    const items = this.api
      .annotations()
      .filter((a) => (kind === "bookmark" ? a.kind === "bookmark" : a.kind !== "bookmark"))
      .sort((a, b) => a.locator.fraction - b.locator.fraction);
    if (!this.api.canAnnotate()) return h("div", { class: "empty" }, "在线阅读的章节不保存书签和笔记");
    if (!items.length) return h("div", { class: "empty" }, kind === "bookmark" ? "还没有书签。点右上角的书签按钮添加" : "还没有笔记。长按文字可以划线或写笔记");
    const list = h("div", { class: "list" });
    let group: string | null = "\u0000";
    for (const a of items) {
      if (a.chapter !== group) {
        group = a.chapter;
        if (group) list.append(h("div", { class: "group" }, group));
      }
      const item = h(
        "div",
        { class: "item" },
        h("div", { class: "q", style: a.color ? `--c:${HIGHLIGHT_COLORS[a.color]}` : "" }, a.text || "（无摘录）"),
        a.note ? h("div", { class: "note" }, a.note) : "",
        h("div", { class: "meta" }, h("span", null, pct(a.locator.fraction)), h("span", null, new Date(a.createdAt).toLocaleDateString("zh-CN"))),
      );
      const askDelete = () =>
        this.confirm("删除这条" + (kind === "bookmark" ? "书签" : "笔记") + "？", "删除后不能恢复。", "删除", () => {
          this.api.deleteAnnotation(a.id);
          item.remove();
        });
      // long press: our own timer (iOS WebKit fires no contextmenu on a long press); right click: contextmenu
      let press: { timer: ReturnType<typeof setTimeout>; x: number; y: number } | null = null;
      let pressed = false;
      item.addEventListener("pointerdown", (e) => {
        if (e.pointerType === "mouse") return;
        pressed = false;
        press = { x: e.clientX, y: e.clientY, timer: setTimeout(() => {
          pressed = true;
          press = null;
          this.api.haptic("selection");
          askDelete();
        }, 500) };
      });
      const cancelPress = () => {
        if (press) clearTimeout(press.timer);
        press = null;
      };
      item.addEventListener("pointermove", (e) => {
        if (press && Math.hypot(e.clientX - press.x, e.clientY - press.y) > 8) cancelPress();
      });
      item.addEventListener("pointerup", cancelPress);
      item.addEventListener("pointercancel", cancelPress);
      item.addEventListener("click", () => {
        if (pressed) {
          pressed = false;
          return;
        }
        this.api.goto(a.locator);
        this.closeSheet();
        this.toggleMenu(false);
      });
      item.addEventListener("contextmenu", (e) => {
        e.preventDefault();
        if (!pressed && !press) askDelete();
      });
      list.append(item);
    }
    list.append(h("div", { class: "empty", style: "padding:16px 0" }, this.api.platform() === "ios" ? "长按条目可以删除" : "右键或长按条目可以删除"));
    return list;
  }

  // Search
  openSearch(query?: string) {
    if (this.api.kind() !== "text") {
      this.toast("漫画和 PDF 不支持全文搜索");
      return;
    }
    const input = h("input", { type: "search", placeholder: "搜索书中内容", enterkeyhint: "search", value: query ?? this.searchState.query });
    const state = h("div", { class: "search-state" });
    const body = h("div", { class: "sheet-body" });
    let ctl: AbortController | null = null;
    const run = async () => {
      const q = input.value.trim();
      ctl?.abort();
      this.api.clearSearch();
      if (!q) return;
      ctl = new AbortController();
      const my = ctl;
      this.searchState = { query: q, hits: [] };
      const list = h("div", { class: "list" });
      body.replaceChildren(list);
      state.textContent = "正在搜索…";
      let group = "";
      try {
        await this.api.search(q, (hit) => {
          if (my.signal.aborted) return;
          this.searchState.hits.push(hit);
          if (hit.chapter !== group) {
            group = hit.chapter;
            list.append(h("div", { class: "group" }, group));
          }
          const item = h("div", { class: "item" }, h("div", null, hit.pre, h("mark", null, hit.match), hit.post));
          item.addEventListener("click", () => {
            this.api.goto(hit.target);
            if (innerWidth < 760) this.closeSheet();
            this.toggleMenu(false);
          });
          list.append(item);
          state.textContent = `正在搜索… 已找到 ${this.searchState.hits.length} 处`;
        }, my.signal);
        if (!my.signal.aborted) {
          const n = this.searchState.hits.length;
          state.textContent = n ? `共找到 ${n} 处` : "";
          if (!n) body.replaceChildren(h("div", { class: "empty" }, `没有找到「${q}」`));
        }
      } catch (e) {
        state.textContent = "";
        this.toast("未能完成搜索", (e as Error).message, true);
      }
    };
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") run();
      e.stopPropagation();
    });
    const box = h("div", { class: "search-box" }, input, h("button", { class: "btn primary", on: { click: run } }, "搜索"));
    this.openSheet("搜索", body, [box, state], () => {
      ctl?.abort();
    });
    setTimeout(() => input.focus(), 320);
    if (query) run();
  }

  // Settings
  openSettings() {
    if (this.api.kind() === "comic") return openComicSettings(this.comicHost(), "display");
    const body = h("div", { class: "sheet-body grouped" });
    const render = () => body.replaceChildren(...this.settingsRows());
    this.rerenderSettings = render;
    this.openSheet("主题与设置", body, [], () => (this.rerenderSettings = null));
    render();
  }

  private rerenderSettings: (() => void) | null = null;

  /** Called after settings change from outside (system theme, host). */
  refreshSettings() {
    this.rerenderSettings?.();
  }

  private settingsRows(): HTMLElement[] {
    const api = this.api;
    const s = api.settings(); // the initial values; handlers read api.settings() at tap time
    // Controls update themselves (ui/dom.ts); the sheet is rebuilt only when rows appear or disappear, after the
    // tapped control has finished its transition.
    const set = (patch: Partial<ReaderSettings>, rebuild = false) => {
      api.setSettings({ ...api.settings(), ...patch });
      if (rebuild) setTimeout(() => this.rerenderSettings?.(), 240);
    };
    // A typography control is the reader's own typesetting: like Apple Books, touching one turns "keep the book's style" off
    // (it would otherwise have no visible effect); the sheet is rebuilt so that switch shows it.
    const typeset = (patch: Partial<ReaderSettings>) => set({ ...patch, publisherStyles: false }, api.settings().publisherStyles);
    const sw = toggle;
    const latin = api.latin();
    const rows: HTMLElement[] = [];

    // Apple Books order: text size and themes first, then brightness; the finer settings below
    const fsv = h("span", { class: "fsv" }, String(s.fontSize));
    const smaller = h("button", { "aria-label": "缩小字号" }, h("span", { style: "font-size:15px" }, "A"));
    const larger = h("button", { "aria-label": "放大字号" }, h("span", { style: "font-size:24px" }, "A"));
    const showSize = (v: number) => {
      fsv.textContent = String(v);
      smaller.disabled = v <= 12;
      larger.disabled = v >= 40;
    };
    const size = (d: number) => {
      const v = clamp(api.settings().fontSize + d, 12, 40);
      showSize(v);
      set({ fontSize: v });
    };
    smaller.addEventListener("click", () => size(-1));
    larger.addEventListener("click", () => size(1));
    showSize(s.fontSize);

    const swatches = h("div", { class: "swatches" });
    for (const t of THEME_ORDER) {
      const c = THEMES[t];
      const b = h(
        "button",
        { class: `swatch${!s.followSystem && s.theme === t ? " on" : ""}`, "aria-label": c.name },
        h("span", { class: "aa", style: `background:${c.bg};color:${c.fg}` }, "Aa"),
        h("span", { class: "nm" }, c.name),
      );
      b.addEventListener("click", () => {
        for (const x of Array.from(swatches.children)) x.classList.toggle("on", x === b);
        const following = api.settings().followSystem;
        set({ theme: t, followSystem: false }, following); // leaving follow-system hides its two rows
      });
      swatches.append(b);
    }
    rows.push(
      section(
        "",
        h("div", { class: "fontsz" }, smaller, fsv, larger),
        swatches,
        line("跟随系统深浅色", sw(s.followSystem, (v) => set({ followSystem: v }, true), "跟随系统")),
        s.followSystem ? line("浅色时", seg([["day", "白天"], ["sepia", "护眼"]], s.dayTheme, (v) => set({ dayTheme: v }))) : "",
        s.followSystem ? line("深色时", seg([["night", "夜间"], ["black", "纯黑"]], s.nightTheme, (v) => set({ nightTheme: v }))) : "",
      ),
    );

    // brightness
    const bright = h("input", { type: "range", min: "5", max: "100", value: String(Math.round((s.brightness ?? 1) * 100)), "aria-label": "亮度" });
    bright.style.setProperty("--fill", `${(s.brightness ?? 1) * 100}%`);
    bright.disabled = s.brightness === null;
    bright.addEventListener("input", () => {
      const v = Number(bright.value) / 100;
      bright.style.setProperty("--fill", `${v * 100}%`);
      set({ brightness: v });
    });
    const followBright = (v: boolean) => {
      bright.disabled = v;
      set({ brightness: v ? null : Number(bright.value) / 100 });
    };
    rows.push(section("亮度", h("div", { class: "row slider" }, icon("sun"), bright), line("跟随系统", sw(s.brightness === null, followBright, "亮度跟随系统"))));

    // fonts: CJK books name the CJK faces; Latin books get a Latin face per choice (themes.ts LATIN_STACKS)
    const families = Object.keys(FONT_NAMES) as ReaderSettings["fontFamily"][];
    const names = latin ? LATIN_FONT_NAMES : FONT_NAMES;
    const missingHint = h("div", { class: "hint" });
    const showMissing = (f: ReaderSettings["fontFamily"]) => {
      const missing = !latin && !fontInstalled(f);
      missingHint.hidden = !missing;
      missingHint.textContent = missing ? `这台设备没有安装${FONT_NAMES[f]}字体，正文用默认字体显示` : "";
    };
    // with the book's own styles kept, the book's fonts show: no chip is lit
    const fonts = chips(families.map((f) => [f, names[f]] as [ReaderSettings["fontFamily"], string]), s.publisherStyles ? null : s.fontFamily, (f) => {
      showMissing(f);
      typeset({ fontFamily: f });
    });
    fonts.classList.add("scroll");
    families.forEach((f, i) => fonts.children[i].classList.toggle("missing", !latin && !fontInstalled(f)));
    showMissing(s.fontFamily);
    rows.push(section("字体", fonts, missingHint));

    rows.push(
      section(
        "排版",
        line("行距", stepper(s.lineHeight, 0.1, 1.2, 2.6, (v) => v.toFixed(1), (v) => typeset({ lineHeight: v }))),
        line("段距", stepper(s.paragraphSpacing, 0.2, 0, 2, (v) => v.toFixed(1), (v) => typeset({ paragraphSpacing: v }))),
        // Latin text keeps the font's own letter spacing (text/bookStyles.ts)
        latin ? "" : line("字距", stepper(s.letterSpacing, 0.02, 0, 0.2, (v) => v.toFixed(2), (v) => typeset({ letterSpacing: v }))),
        line("左右边距", stepper(s.marginX, 4, 0, 64, (v) => `${v}`, (v) => set({ marginX: v }))),
        line("上下边距", stepper(s.marginY, 4, 0, 80, (v) => `${v}`, (v) => set({ marginY: v })), "从屏幕边缘算起"),
        line("对齐", seg([["justify", "两端对齐"], ["start", "左对齐"]], s.textAlign, (v) => typeset({ textAlign: v }))),
        line("首行缩进", sw(s.textIndent, (v) => typeset({ textIndent: v }), "首行缩进")),
        line("保留原书样式", sw(s.publisherStyles, (v) => set({ publisherStyles: v }), "保留原书样式"), "用书籍自带的字体和排版，调整上面的选项会关闭"),
      ),
      section("翻页方式", h("div", { class: "pad" }, seg((Object.keys(TURN_NAMES) as TurnMode[]).map((m) => [m, TURN_NAMES[m]] as [TurnMode, string]), s.turnMode, (v) => set({ turnMode: v })))),
    );

    // tap zones: a page-shaped map, centred; tap a cell to cycle its action
    const DEFAULT_ZONES: TapAction[] = ["prev", "menu", "next", "prev", "menu", "next", "prev", "menu", "next"];
    const cells = Array.from({ length: 9 }, () => h("button"));
    const reset = h("button", { class: "grp-act" }, "恢复默认");
    const showZones = (z: TapAction[]) => {
      cells.forEach((c, i) => {
        c.dataset.a = z[i];
        c.textContent = ZONE_NAMES[z[i]];
        c.setAttribute("aria-label", `第 ${i + 1} 格：${ZONE_NAMES[z[i]]}`);
      });
      reset.disabled = z.every((a, i) => a === DEFAULT_ZONES[i]);
    };
    const setZones = (z: TapAction[]) => {
      showZones(z);
      set({ tapZones: z });
    };
    cells.forEach((c, i) => c.addEventListener("click", () => {
      const z = [...api.settings().tapZones];
      z[i] = ZONE_CYCLE[(ZONE_CYCLE.indexOf(z[i]) + 1) % ZONE_CYCLE.length];
      setZones(z);
    }));
    reset.addEventListener("click", () => setZones(DEFAULT_ZONES));
    showZones(s.tapZones);
    rows.push(section(["点击区域", reset], h("div", { class: "zonebox" }, h("div", { class: "zones" }, ...cells), h("div", { class: "hint" }, "点格子切换：上一页、菜单、下一页、无"))));

    const footer = (k: keyof ReaderSettings["footer"]) => (v: boolean) => set({ footer: { ...api.settings().footer, [k]: v } });
    rows.push(
      section(
        "页脚",
        line("章节名", sw(s.footer.chapter, footer("chapter"), "章节名")),
        line("页码", sw(s.footer.page, footer("page"), "页码")),
        line("进度", sw(s.footer.progress, footer("progress"), "进度")),
        line("时间", sw(s.footer.clock, footer("clock"), "时间")),
      ),
    );
    rows.push(section("", line("仅对本书生效", sw(api.bookScope, (v) => { api.bookScope = v; this.toast(v ? "之后的修改只用于这本书" : "之后的修改用于所有书"); }, "仅对本书生效"))));
    return rows;
  }

  // ---------- selection & annotations ----------
  showSelection(sel: SelectionInfo) {
    this.hideSelection();
    this.selKind = "selection";
    if (!this.api.canAnnotate()) {
      this.selMenu = this.floatMenu(sel.rect, [
        this.act("复制", () => this.copy(sel.text)),
        this.act("搜索", () => this.openSearch(sel.text.slice(0, 40))),
      ]);
      return;
    }
    const dots = (Object.keys(HIGHLIGHT_COLORS) as HighlightColor[]).map((c) =>
      h("button", { class: "dot", style: `background:${HIGHLIGHT_COLORS[c]}`, "aria-label": `高亮 ${c}`, on: { click: () => {
        this.api.createAnnotation(sel, "highlight", c, "highlight", null);
        this.hideSelection(true);
      } } }),
    );
    this.selMenu = this.floatMenu(sel.rect, [
      ...dots,
      h("span", { class: "sep" }),
      this.act("下划线", () => {
        this.api.createAnnotation(sel, "highlight", "red", "underline", null);
        this.hideSelection(true);
      }),
      this.act("笔记", () => {
        this.hideSelection(true);
        this.noteDialog(sel.text, "", (note) => this.api.createAnnotation(sel, "note", "yellow", "highlight", note));
      }),
      this.act("复制", () => {
        this.copy(sel.text);
        this.hideSelection(true);
      }),
      this.act("搜索", () => {
        this.hideSelection(true);
        this.openSearch(sel.text.slice(0, 40));
      }),
    ]);
  }

  showAnnotation(a: Annotation, rect: DOMRect | null) {
    this.hideSelection();
    this.selKind = "annotation";
    const r = rect ?? new DOMRect(innerWidth / 2 - 10, innerHeight / 2, 20, 20);
    const dots = (Object.keys(HIGHLIGHT_COLORS) as HighlightColor[]).map((c) =>
      h("button", { class: `dot${a.color === c ? " on" : ""}`, style: `background:${HIGHLIGHT_COLORS[c]}`, on: { click: () => {
        this.api.updateAnnotation(a.id, { color: c, style: a.style === "underline" ? "underline" : "highlight" });
        this.hideSelection();
      } } }),
    );
    this.selMenu = this.floatMenu(r, [
      ...dots,
      h("span", { class: "sep" }),
      this.act(a.note ? "编辑笔记" : "写笔记", () => {
        this.hideSelection();
        this.noteDialog(a.text ?? "", a.note ?? "", (note) => this.api.updateAnnotation(a.id, { note }));
      }),
      this.act("复制", () => {
        this.copy(a.text ?? "");
        this.hideSelection();
      }),
      this.act("删除", () => {
        this.hideSelection();
        this.confirm("删除这条划线？", a.note ? "笔记内容会一起删除。" : "删除后不能恢复。", "删除", () => this.api.deleteAnnotation(a.id));
      }),
    ]);
  }

  private act(label: string, fn: () => void) {
    return h("button", { class: "act", on: { click: (e) => { e.stopPropagation(); fn(); } } }, label);
  }

  private floatMenu(rect: DOMRect, kids: HTMLElement[]) {
    const m = h("div", { class: "selmenu" }, ...kids);
    m.addEventListener("pointerdown", (e) => e.stopPropagation());
    this.root.append(m);
    const mw = m.offsetWidth;
    const mh = m.offsetHeight;
    let x = rect.left + rect.width / 2 - mw / 2;
    x = clamp(x, 8, innerWidth - mw - 8);
    let y = rect.top - mh - 10;
    if (y < 8) y = rect.bottom + 10;
    if (y + mh > innerHeight - 8) y = innerHeight / 2 - mh / 2;
    m.style.left = `${x}px`;
    m.style.top = `${y}px`;
    return m;
  }

  hideSelection(clear = false) {
    this.selMenu?.remove();
    this.selMenu = null;
    this.selKind = null;
    if (clear) this.api.clearSelection();
  }

  /** The text selection went away: close its menu (not an open highlight menu). */
  selectionCleared() {
    if (this.selKind === "selection") this.hideSelection();
  }

  private copy(t: string) {
    navigator.clipboard?.writeText(t).then(
      () => this.toast("已复制"),
      () => this.toast("未能复制", "浏览器没有允许访问剪贴板", true),
    );
  }

  private noteDialog(quote: string, initial: string, save: (note: string) => void) {
    const ta = h("textarea", { placeholder: "写下你的想法", value: initial });
    ta.addEventListener("keydown", (e) => e.stopPropagation());
    this.openDialog(
      h("h3", null, initial ? "编辑笔记" : "写笔记"),
      quote ? h("div", { class: "quote" }, quote) : "",
      ta,
      h(
        "div",
        { class: "actions" },
        h("button", { class: "btn", on: { click: () => this.closeDialog() } }, "取消"),
        h("button", { class: "btn primary", on: { click: () => { save(ta.value.trim()); this.closeDialog(); } } }, "保存"),
      ),
    );
    setTimeout(() => ta.focus(), 50);
  }

  confirm(title: string, body: string, okLabel: string, ok: () => void) {
    this.openDialog(
      h("h3", null, title),
      h("p", null, body),
      h(
        "div",
        { class: "actions" },
        h("button", { class: "btn", on: { click: () => this.closeDialog() } }, "取消"),
        h("button", { class: "btn primary danger", style: "background:#e5484d;color:#fff", on: { click: () => { this.closeDialog(); ok(); } } }, okLabel),
      ),
    );
  }

  private openDialog(...kids: (HTMLElement | string)[]) {
    this.closeDialog();
    const backdrop = h("div", { class: "backdrop show", style: "z-index:49", on: { click: () => this.closeDialog() } });
    const el = h("div", { class: "dialog", role: "dialog" }, ...kids);
    this.root.append(backdrop, el);
    this.dialog = { el, backdrop };
  }

  closeDialog() {
    this.dialog?.el.remove();
    this.dialog?.backdrop.remove();
    this.dialog = null;
  }

  // ---------- prompt / toast ----------
  prompt(message: string, actions: { label: string; primary?: boolean; run: () => void }[], timeoutMs = 12000) {
    this.promptEl?.remove();
    const el = h(
      "div",
      { class: "prompt", role: "alertdialog" },
      h("div", { class: "msg" }, message),
      ...actions.map((a) => h("button", { class: `btn${a.primary ? " primary" : ""}`, on: { click: () => { close(); a.run(); } } }, a.label)),
    );
    const close = () => {
      el.classList.remove("show");
      setTimeout(() => el.remove(), 340);
      if (this.promptEl === el) this.promptEl = null;
    };
    this.root.append(el);
    this.promptEl = el;
    requestAnimationFrame(() => el.classList.add("show"));
    if (timeoutMs) setTimeout(close, timeoutMs);
  }

  toast(title: string, body?: string, error = false) {
    this.toastEl.className = `toast${error ? " err" : ""}`;
    this.toastEl.replaceChildren(title, body ? h("small", null, body) : "");
    requestAnimationFrame(() => this.toastEl.classList.add("show"));
    clearTimeout(this.toastTimer);
    this.toastTimer = setTimeout(() => this.toastEl.classList.remove("show"), error ? 5000 : 2400);
  }

  destroy() {
    clearInterval(this.clockTimer);
  }

  get themeColors() {
    return this.colors;
  }
}


function sameHref(a: string, b: string) {
  const strip = (x: string) => x.split("#")[0];
  return a === b || (strip(a) === strip(b) && !b.includes("#"));
}
