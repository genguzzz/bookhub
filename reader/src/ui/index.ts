// Reader chrome (docs/READER.md §1): top bar (back, title, bookmark, more), bottom bar (chapter −/+, progress
// slider with chapter preview, 目录 / 笔记 / 搜索 / 设置), sheets, selection menu, prompts, toasts, loading/error.
import type { Annotation, HighlightColor } from "@shared/api-types";
import type { Locator, ReaderSettings, TapAction, TocItem, TurnMode } from "@shared/reader-protocol";
import type { Relocation, SearchHit, SelectionInfo } from "../engine";
import { FONT_NAMES, fontInstalled, HIGHLIGHT_COLORS, THEME_ORDER, THEMES, type ThemeColors } from "../themes";
import { clamp, h, icon, pct } from "./dom";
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
  private sheet: { el: HTMLElement; backdrop: HTMLElement; onClose?: () => void } | null = null;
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
    this.bmBtn = h("button", { class: "ib", title: "书签", "aria-label": "书签", on: { click: () => this.api.toggleBookmark() } }, icon("bookmark"));
    this.top = h(
      "div",
      { class: "bar top" },
      h("button", { class: "ib", title: "返回", "aria-label": "返回", on: { click: () => this.api.close() } }, icon("back")),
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
      this.api.haptic("selection");
    });
    const tab = (name: string, label: string, fn: () => void) => h("button", { class: "tb", on: { click: fn } }, icon(name), label);
    this.bottom = h(
      "div",
      { class: "bar bottom" },
      h("div", { class: "prog" }, this.prevCh, progWrap, this.valEl, this.nextCh),
      h(
        "div",
        { class: "tabs" },
        tab("toc", "目录", () => this.openToc("toc")),
        tab("note", "笔记", () => this.openToc("notes")),
        tab("search", "搜索", () => this.openSearch()),
        tab("settings", "设置", () => this.openSettings()),
      ),
    );
    this.cover = h("div", { class: "cover" });
    this.toastEl = h("div", { class: "toast", role: "status" });
    this.root.append(stage, this.top, this.bottom, this.cover, this.toastEl);
    this.clockTimer = setInterval(() => this.renderFooter(), 30_000);
  }

  // ---------- theme / layout ----------
  applyTheme(c: ThemeColors, s: ReaderSettings, platform: "web" | "ios") {
    this.colors = c;
    const st = document.documentElement.style;
    st.setProperty("--page-bg", c.bg);
    st.setProperty("--page-fg", c.fg);
    st.setProperty("--bh-page-bg", c.bg);
    st.setProperty("--ui-bar", c.ui.bar);
    st.setProperty("--ui-text", c.ui.text);
    st.setProperty("--ui-soft", c.ui.soft);
    st.setProperty("--ui-line", c.ui.line);
    st.setProperty("--ui-accent", c.ui.accent);
    st.setProperty("--ui-sheet", c.ui.sheet);
    st.setProperty("--ui-chip", c.ui.chip);
    st.setProperty("--mx", `${this.api.kind() === "comic" ? 12 : s.marginX}px`);
    document.documentElement.dataset.turn = s.turnMode;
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
    this.api.haptic("selection");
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

  // ---------- sheets ----------
  private openSheet(title: string, body: HTMLElement, extra: HTMLElement[] = [], onClose?: () => void) {
    this.closeSheet(true);
    const backdrop = h("div", { class: "backdrop", on: { click: () => this.closeSheet() } });
    const el = h(
      "div",
      { class: "sheet", role: "dialog", "aria-label": title },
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
    this.sheet = { el, backdrop, onClose };
    this.dragToClose(el);
    return el;
  }

  private dragToClose(el: HTMLElement) {
    const grip = el.querySelector(".grip") as HTMLElement;
    const head = el.querySelector(".sheet-head") as HTMLElement;
    let y0 = -1;
    let captured = false;
    const down = (e: PointerEvent) => {
      // buttons in the header (关闭) keep their click: the drag never starts on them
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
    const body = h("div", { class: "sheet-body" });
    const render = () => body.replaceChildren(...this.settingsRows());
    this.rerenderSettings = render;
    this.openSheet("阅读设置", body, [], () => (this.rerenderSettings = null));
    render();
  }

  private rerenderSettings: (() => void) | null = null;

  /** Called after settings change from outside (system theme, host). */
  refreshSettings() {
    this.rerenderSettings?.();
  }

  private settingsRows(): HTMLElement[] {
    const api = this.api;
    const s = api.settings();
    const set = (patch: Partial<ReaderSettings>) => {
      api.setSettings({ ...s, ...patch });
      api.haptic("selection");
      this.rerenderSettings?.();
    };
    const setComic = (patch: Partial<ReaderSettings["comic"]>, auto = false) => {
      api.setSettings({ ...s, comic: { ...s.comic, ...patch } }, auto);
      api.haptic("selection");
      this.rerenderSettings?.();
    };
    const chips = <T extends string>(opts: [T, string][], cur: T, fn: (v: T) => void) =>
      h("div", { class: "chips" }, ...opts.map(([v, label]) => h("button", { class: `chip${v === cur ? " on" : ""}`, on: { click: () => fn(v) } }, label)));
    const sw = (on: boolean, fn: (v: boolean) => void, label: string) =>
      h("button", { class: `switch${on ? " on" : ""}`, role: "switch", "aria-checked": String(on), "aria-label": label, on: { click: () => fn(!on) } });
    const stepper = (val: number, step: number, lo: number, hi: number, fmt: (v: number) => string, fn: (v: number) => void) =>
      h(
        "div",
        { class: "stepper" },
        h("button", { "aria-label": "减小", on: { click: () => fn(round(clamp(val - step, lo, hi))) } }, "−"),
        h("span", null, fmt(val)),
        h("button", { "aria-label": "增大", on: { click: () => fn(round(clamp(val + step, lo, hi))) } }, "+"),
      );
    const line = (name: string, ctl: HTMLElement) => h("div", { class: "line", style: "margin:6px 0" }, h("span", { class: "name" }, name), ctl);
    const sec = (label: string, ...kids: (HTMLElement | string)[]) => h("div", { class: "set" }, h("div", { class: "lbl" }, label), ...kids);
    const rows: HTMLElement[] = [];

    rows.push(h("div", { class: "set" }, line("仅对本书生效", sw(api.bookScope, (v) => { api.bookScope = v; this.toast(v ? "之后的修改只用于这本书" : "之后的修改用于所有书"); this.rerenderSettings?.(); }, "仅对本书生效"))));

    // theme
    const sws = THEME_ORDER.map((t) => {
      const c = THEMES[t];
      const active = s.followSystem ? false : s.theme === t;
      return h("button", { class: `swatch${active ? " on" : ""}`, style: `background:${c.bg};color:${c.fg};border-color:${active ? "" : c.ui.line}`, on: { click: () => set({ theme: t, followSystem: false }) } }, c.name);
    });
    rows.push(
      sec(
        "主题",
        h("div", { class: "chips", style: "gap:10px" }, ...sws),
        line("跟随系统深浅色", sw(s.followSystem, (v) => set({ followSystem: v }), "跟随系统")),
        s.followSystem
          ? h(
              "div",
              null,
              line("浅色时", chips([["day", "白天"], ["sepia", "护眼"]], s.dayTheme, (v) => set({ dayTheme: v }))),
              line("深色时", chips([["night", "夜间"], ["black", "纯黑"]], s.nightTheme, (v) => set({ nightTheme: v }))),
            )
          : "",
      ),
    );

    // brightness
    const bright = h("input", { type: "range", min: "5", max: "100", value: String(Math.round((s.brightness ?? 1) * 100)), "aria-label": "亮度" });
    bright.style.setProperty("--fill", `${(s.brightness ?? 1) * 100}%`);
    bright.disabled = s.brightness === null;
    bright.addEventListener("input", () => {
      const v = Number(bright.value) / 100;
      bright.style.setProperty("--fill", `${v * 100}%`);
      api.setSettings({ ...api.settings(), brightness: v });
    });
    rows.push(sec("亮度", h("div", { class: "line" }, icon("sun"), bright), line("跟随系统", sw(s.brightness === null, (v) => set({ brightness: v ? null : 0.8 }), "亮度跟随系统"))));

    if (api.kind() === "comic") {
      const c = s.comic;
      rows.push(
        sec(
          "漫画",
          line("模式", chips([["single", "单页"], ["double", "双页"], ["webtoon", "条漫"]], c.mode, (v) => setComic({ mode: v }, true))),
          line("方向", chips([["ltr", "从左到右"], ["rtl", "从右到左"]], c.direction, (v) => setComic({ direction: v }, true))),
          line("适应", chips([["screen", "整页"], ["width", "宽度"], ["height", "高度"], ["original", "原始"]], c.fit, (v) => setComic({ fit: v }))),
          line("翻页", chips([["curl", "仿真"], ["slide", "滑动"], ["none", "无动画"]], c.turnMode, (v) => setComic({ turnMode: v }))),
          line("双页时封面单独", sw(c.coverAlone, (v) => setComic({ coverAlone: v }), "封面单独")),
          line("预加载页数", stepper(c.preload, 1, 1, 10, (v) => `${v}`, (v) => setComic({ preload: v }))),
          line("条漫页间距", stepper(c.webtoonGap, 4, 0, 40, (v) => `${v}px`, (v) => setComic({ webtoonGap: v }))),
        ),
      );
    } else {
      rows.push(
        sec(
          "文字",
          h("div", { class: "chips", style: "margin-bottom:10px" }, ...(Object.keys(FONT_NAMES) as ReaderSettings["fontFamily"][]).map((f) =>
            h("button", { class: `chip${s.fontFamily === f ? " on" : ""}${fontInstalled(f) ? "" : " missing"}`, on: { click: () => set({ fontFamily: f }) } }, FONT_NAMES[f]),
          )),
          fontInstalled(s.fontFamily) ? "" : h("div", { class: "hint", style: "margin:-4px 0 10px" }, `这台设备没有安装${FONT_NAMES[s.fontFamily]}字体，正文用默认字体显示`),
          line("字号", stepper(s.fontSize, 1, 12, 40, (v) => `${v}`, (v) => set({ fontSize: v }))),
          line("行距", stepper(s.lineHeight, 0.1, 1.2, 2.6, (v) => v.toFixed(1), (v) => set({ lineHeight: v }))),
          line("段距", stepper(s.paragraphSpacing, 0.2, 0, 2, (v) => v.toFixed(1), (v) => set({ paragraphSpacing: v }))),
          line("字距", stepper(s.letterSpacing, 0.02, 0, 0.2, (v) => v.toFixed(2), (v) => set({ letterSpacing: v }))),
          line("左右边距", stepper(s.marginX, 4, 0, 64, (v) => `${v}`, (v) => set({ marginX: v }))),
          line("上下边距", stepper(s.marginY, 4, 0, 80, (v) => `${v}`, (v) => set({ marginY: v }))),
          line("对齐", chips([["justify", "两端对齐"], ["start", "左对齐"]], s.textAlign, (v) => set({ textAlign: v }))),
          line("首行缩进", sw(s.textIndent, (v) => set({ textIndent: v }), "首行缩进")),
          line("保留原书样式", sw(s.publisherStyles, (v) => set({ publisherStyles: v }), "保留原书样式")),
        ),
        sec("翻页方式", chips((Object.keys(TURN_NAMES) as TurnMode[]).map((m) => [m, TURN_NAMES[m]] as [TurnMode, string]), s.turnMode, (v) => set({ turnMode: v }))),
      );
    }

    // tap zones
    const zones = h(
      "div",
      { class: "zones" },
      ...s.tapZones.map((a, i) =>
        h("button", { "data-a": a, on: { click: () => {
          const z = [...s.tapZones];
          z[i] = ZONE_CYCLE[(ZONE_CYCLE.indexOf(a) + 1) % ZONE_CYCLE.length];
          set({ tapZones: z });
        } } }, ZONE_NAMES[a]),
      ),
    );
    rows.push(
      sec(
        "点击区域（点格子切换）",
        h("div", { class: "line", style: "align-items:flex-start" }, zones, h("div", { style: "flex:1;font-size:12px;color:var(--ui-soft);line-height:1.6;padding-left:8px" }, "把屏幕分成九格，每格可设为上一页、下一页、菜单或无。", h("br"), h("button", { class: "chip", style: "margin-top:8px", on: { click: () => set({ tapZones: ["prev", "menu", "next", "prev", "menu", "next", "prev", "menu", "next"] }) } }, "恢复默认"))),
      ),
    );
    rows.push(
      sec(
        "页脚",
        line("章节名", sw(s.footer.chapter, (v) => set({ footer: { ...s.footer, chapter: v } }), "章节名")),
        line("页码", sw(s.footer.page, (v) => set({ footer: { ...s.footer, page: v } }), "页码")),
        line("进度", sw(s.footer.progress, (v) => set({ footer: { ...s.footer, progress: v } }), "进度")),
        line("时间", sw(s.footer.clock, (v) => set({ footer: { ...s.footer, clock: v } }), "时间")),
      ),
    );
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

function round(v: number) {
  return Math.round(v * 100) / 100;
}

function sameHref(a: string, b: string) {
  const strip = (x: string) => x.split("#")[0];
  return a === b || (strip(a) === strip(b) && !b.includes("#"));
}
