// Host side of the reader protocol (docs/READER.md §2–3, shared/reader-protocol.ts). The reader bundle draws
// every reading screen (bars, TOC, settings, search, notes); the app stores what it reports (progress,
// settings, annotations, cover), plays haptics, and controls screen brightness, keep-awake and the status
// bar. The reader page is the copy bundled with the app (lib/readerBundle.ts, file://) and books open from this
// phone (lib/bookCache.ts); on web the server's page is used. Before the reader reports `loaded` the host shows the
// cover (with download progress while a book is fetched the first time); if the page or the book cannot open it
// shows the reason with Retry / Back. After `loaded`, `Prepared.sync` brings what changed on the server.
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Animated, BackHandler, Platform, Pressable, Text, View, useColorScheme, useWindowDimensions } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets, type EdgeInsets } from "react-native-safe-area-context";
import * as Haptics from "expo-haptics";
import * as Brightness from "expo-brightness";
import { activateKeepAwakeAsync, deactivateKeepAwake } from "expo-keep-awake";
import { setStatusBarHidden } from "expo-status-bar";
import * as WebBrowser from "expo-web-browser";
import { PROTOCOL_VERSION, type HostToReader, type Locator, type OpenBook, type ReaderSettings, type ReaderToHost } from "@shared/reader-protocol";
import { Cover } from "@/components/Cover";
import { PillButton } from "@/components/ui";
import { api, deviceName, type Annotation, type CoverRef, type Progress } from "@/lib/api";
import { onServerEvent } from "@/lib/events";
import { mutate } from "@/lib/query";
import { cacheRoot, cancelDownload, savePending, type Progress as DownloadProgress } from "@/lib/bookCache";
import { readerPageUri } from "@/lib/readerBundle";
import { getSettings, useSettings } from "@/lib/settings";
import { setReaderOpen } from "@/lib/theme";
import { size } from "@/lib/format";
import { logger } from "@/lib/log";
import { ReaderFrame } from "./ReaderFrame";
import type { ReaderFrameHandle } from "./types";

const log = logger("reader");
const native = Platform.OS !== "web";
const READY_TIMEOUT = 20_000;
const SAVE_DELAY = 2000;

// Reader page backgrounds (docs/READER.md §4 themes) so the host never flashes another colour.
const THEME_BG: Record<ReaderSettings["theme"], string> = { day: "#FFFFFF", sepia: "#F4ECD8", night: "#1C1C1E", black: "#000000" };
const THEME_FG: Record<ReaderSettings["theme"], string> = { day: "#1F1F1F", sepia: "#3B3127", night: "#C8C8C8", black: "#A8A8A8" };

export interface Prepared {
  book: OpenBook;
  locator?: Locator;
  settings: ReaderSettings; // global merged with the book's override
  globalSettings: ReaderSettings;
  override: Partial<ReaderSettings> | null; // the book's override as stored
  annotations: Annotation[];
  serverProgress?: Progress;
  cover?: CoverRef | null;
  coverUri?: string | null;
  local: boolean; // opened from this phone without asking the server first
  /** Called once the book is shown: what changed on the server since the data used to open it. */
  sync?: () => Promise<SyncResult>;
  /** Called once the book is shown (a book read from the server starts its download to the phone here). */
  afterOpen?: () => void;
}

export interface SyncResult {
  progress?: Progress; // newer progress from another device
  annotations?: Annotation[];
  global?: ReaderSettings;
  override?: Partial<ReaderSettings> | null;
}

export interface PrepareCtx {
  onProgress: (p: DownloadProgress) => void; // first download of the book file
  cancelled: () => boolean;
}

type Phase = { kind: "preparing" } | { kind: "loading" } | { kind: "open" } | { kind: "error"; message: string };

function effectiveTheme(s: ReaderSettings, dark: boolean): ReaderSettings["theme"] {
  return s.followSystem ? (dark ? s.nightTheme : s.dayTheme) : s.theme;
}

const HAPTIC: Record<string, () => void> = {
  light: () => void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light),
  medium: () => void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium),
  selection: () => void Haptics.selectionAsync(),
  success: () => void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Success),
  warning: () => void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Warning),
};

/** The safe area the reader lays out with: the largest seen per orientation (a device fact, kept for the app's
 * life). The status bar comes and goes with the reader's menu, and on some iPhones that changes the top inset;
 * following it would re-lay out the book (the text jumps) every time the menu opens. The bars draw over the page. */
const stableInsets = new Map<string, EdgeInsets>();
function useStableInsets(): EdgeInsets {
  const raw = useSafeAreaInsets();
  const { width, height } = useWindowDimensions();
  const key = width > height ? "landscape" : "portrait";
  const prev = stableInsets.get(key);
  if (!prev || raw.top > prev.top || raw.bottom > prev.bottom || raw.left > prev.left || raw.right > prev.right) {
    stableInsets.set(key, prev
      ? { top: Math.max(prev.top, raw.top), bottom: Math.max(prev.bottom, raw.bottom), left: Math.max(prev.left, raw.left), right: Math.max(prev.right, raw.right) }
      : raw);
  }
  return stableInsets.get(key)!;
}

export function ReaderHost({ bookId, title, prepare }: { bookId: number | null; title: string; prepare: (ctx: PrepareCtx) => Promise<Prepared> }) {
  const insets = useStableInsets();
  // the app's day/night (Settings: follow system or manual), which the reader treats as "system"
  const pref = useSettings((s) => s.theme);
  const sys = useColorScheme();
  const dark = pref === "dark" || (pref === "system" && sys === "dark");
  const frame = useRef<ReaderFrameHandle>(null);
  const [phase, setPhase] = useState<Phase>({ kind: "preparing" });
  const [prep, setPrep] = useState<Prepared | null>(null);
  const [pageUri, setPageUri] = useState<string | null>(null);
  const [dl, setDl] = useState<DownloadProgress | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [fade] = useState(() => new Animated.Value(1));
  const st = useRef({
    ready: false, sentOpen: false, relocate: null as Extract<ReaderToHost, { type: "relocate" }> | null, saveTimer: null as ReturnType<typeof setTimeout> | null,
    saveFailedShown: false, finished: false, coverSent: false, originalBrightness: null as number | null, closing: false, prep: null as Prepared | null, global: null as ReaderSettings | null, override: null as Partial<ReaderSettings> | null,
    t0: 0, synced: false,
  });

  const post = useCallback((m: HostToReader) => frame.current?.post(m), []);
  const fail = useCallback((message: string) => {
    log.warn("reader failed", { bookId, message });
    setPhase({ kind: "error", message });
  }, [bookId]);

  // ---- prepare (book, settings, progress, annotations) ----
  useEffect(() => {
    let gone = false;
    st.current.ready = false;
    st.current.sentOpen = false;
    st.current.synced = false;
    st.current.t0 = Date.now();
    fade.setValue(1);
    let lastDl = 0;
    const ctx: PrepareCtx = {
      // progress events arrive many times a second; a re-render every 150 ms is enough for the bar
      onProgress: (p) => {
        const now = Date.now();
        if (gone || (now - lastDl < 150 && p.done < p.total)) return;
        lastDl = now;
        setDl({ ...p });
      },
      cancelled: () => gone,
    };
    const page = native ? readerPageUri() : Promise.resolve(`${getSettings().server}/reader/reader.html`);
    Promise.all([prepare(ctx), page])
      .then(([p, uri]) => {
        if (gone) return;
        st.current.prep = p;
        st.current.global = p.globalSettings;
        st.current.override = p.override;
        setPageUri(uri);
        setPrep(p);
        setDl(null);
        setPhase({ kind: "loading" });
        log.info("prepared", { bookId, engine: p.book.engine, format: p.book.format, local: p.local, hasLocator: !!p.locator, ms: Date.now() - st.current.t0 });
      })
      .catch((e: unknown) => {
        if (!gone) fail(e instanceof Error ? e.message : String(e));
      });
    return () => {
      gone = true;
    };
  }, [prepare, attempt, fade, fail, bookId]);

  const sendOpen = useCallback(() => {
    const p = st.current.prep;
    if (!p || !st.current.ready || st.current.sentOpen) return;
    st.current.sentOpen = true;
    const token = getSettings().token;
    post({
      v: PROTOCOL_VERSION,
      type: "open",
      book: p.book,
      // for server URLs (comic pages not cached yet, web); file:// and cached files need none
      auth: token ? { header: `Bearer ${token}` } : undefined,
      locator: p.locator,
      settings: p.settings,
      override: p.override,
      annotations: p.annotations,
      serverProgress: p.serverProgress,
      device: { platform: native ? "ios" : "web", safeArea: insets, systemDark: dark },
    });
  }, [post, insets, dark]);

  useEffect(() => {
    if (prep) sendOpen();
  }, [prep, sendOpen]);

  // the reader must say `ready` soon after the page loads; otherwise say so instead of spinning forever
  useEffect(() => {
    if (phase.kind !== "loading") return;
    const t = setTimeout(() => {
      if (!st.current.ready) fail(native ? "阅读器没有响应，请重试" : "阅读器没有响应，可能是网络太慢或服务器上的阅读器还没有构建");
    }, READY_TIMEOUT);
    return () => clearTimeout(t);
  }, [phase.kind, fail]);

  // ---- progress ----
  const saveProgress = useCallback(async () => {
    const s = st.current;
    if (s.saveTimer) clearTimeout(s.saveTimer);
    s.saveTimer = null;
    const r = s.relocate;
    const p = s.prep;
    if (!r || !p || bookId === null || p.book.fileId === null) return;
    const body = { fileId: p.book.fileId, locator: r.locator, percentage: r.percentage, finished: s.finished || undefined, device: deviceName, updatedAt: new Date().toISOString() };
    mutate<Progress | null>(`book:${bookId}:progress`, () => ({ ...body, bookId, finished: !!s.finished })); // the next open from this phone starts here
    try {
      const res = await api.saveProgress(bookId, body);
      s.saveFailedShown = false;
      mutate(`book:${bookId}:progress`, () => res.progress);
      if (!res.accepted) {
        log.info("server has newer progress", { bookId, device: res.progress.device });
        post({ v: PROTOCOL_VERSION, type: "progressRemote", progress: res.progress });
      }
    } catch (e) {
      log.warn("progress save failed", { bookId, e });
      if (native) savePending(bookId, body);
      if (!s.saveFailedShown) {
        s.saveFailedShown = true;
        post({ v: PROTOCOL_VERSION, type: "toast", title: "未能保存阅读进度", body: native ? "已记在本机，联网后会自动同步" : e instanceof Error ? e.message : String(e), error: true });
      }
    }
  }, [bookId, post]);

  const leave = useCallback(async () => {
    if (st.current.closing) return;
    st.current.closing = true;
    if (!st.current.prep && bookId !== null) cancelDownload(bookId); // closed while the file was still downloading
    await saveProgress();
    if (router.canGoBack()) router.back();
    else router.replace("/");
  }, [saveProgress, bookId]);

  // what changed on the server since a copy on this phone was opened; offline this only logs
  const runSync = useCallback(async () => {
    const s = st.current;
    const p = s.prep;
    if (!p?.sync || s.synced) return;
    s.synced = true;
    try {
      const r = await p.sync();
      if (r.progress) post({ v: PROTOCOL_VERSION, type: "progressRemote", progress: r.progress });
      if (r.annotations && JSON.stringify(r.annotations) !== JSON.stringify(p.annotations)) post({ v: PROTOCOL_VERSION, type: "annotations", annotations: r.annotations });
      if (r.global) {
        const before = JSON.stringify({ ...(s.global ?? {}), ...(s.override ?? {}) });
        s.global = r.global;
        if (r.override !== undefined) s.override = r.override;
        const merged = { ...r.global, ...(s.override ?? {}) };
        if (JSON.stringify(merged) !== before) post({ v: PROTOCOL_VERSION, type: "settings", settings: merged });
      }
      log.info("synced after local open", { bookId, newerProgress: !!r.progress });
    } catch (e) {
      log.info("sync after local open skipped", { bookId, e: e instanceof Error ? e.message : String(e) });
    }
  }, [bookId, post]);

  // ---- messages from the reader ----
  const onMessage = useCallback(async (m: ReaderToHost) => {
    const s = st.current;
    switch (m.type) {
      case "ready":
        log.info("reader ready", { version: m.version });
        s.ready = true;
        sendOpen();
        return;
      case "loaded":
        log.info("opened", { bookId, local: s.prep?.local, ms: Date.now() - s.t0, timing: m.timing });
        Animated.timing(fade, { toValue: 0, duration: 220, useNativeDriver: native }).start(() => setPhase({ kind: "open" }));
        void runSync();
        s.prep?.afterOpen?.();
        return;
      case "relocate":
        s.relocate = m;
        if (!s.saveTimer) s.saveTimer = setTimeout(() => void saveProgress(), SAVE_DELAY);
        return;
      case "settingsChanged": {
        try {
          // `changed` merges into the global settings or into this book's override (docs/READER.md §4)
          if (m.scope === "global") {
            const g = { ...(s.global ?? m.settings), ...m.changed };
            await api.saveReaderSettings(g);
            s.global = g;
            mutate("readerSettings", () => g);
          } else if (bookId !== null) {
            const o = { ...(s.override ?? {}), ...m.changed };
            await api.saveBookReaderSettings(bookId, o);
            s.override = o;
          }
        } catch (e) {
          log.warn("settings save failed", e);
          post({ v: PROTOCOL_VERSION, type: "toast", title: "未能保存阅读设置", body: e instanceof Error ? e.message : String(e), error: true });
        }
        return;
      }
      case "annotationCreate":
        if (bookId === null) return;
        try {
          const a = await api.createAnnotation(bookId, m.annotation);
          post({ v: PROTOCOL_VERSION, type: "annotationSaved", replyTo: m.id, annotation: a });
          mutate<Annotation[]>(`book:${bookId}:notes`, (d) => [...(d ?? []), a]);
        } catch (e) {
          log.warn("annotation create failed", e);
          post({ v: PROTOCOL_VERSION, type: "toast", title: "未能保存笔记", body: e instanceof Error ? e.message : String(e), error: true });
        }
        return;
      case "annotationUpdate":
        try {
          const a = await api.updateAnnotation(m.annotationId, m.patch);
          post({ v: PROTOCOL_VERSION, type: "annotationSaved", replyTo: m.id, annotation: a });
        } catch (e) {
          log.warn("annotation update failed", e);
          post({ v: PROTOCOL_VERSION, type: "toast", title: "未能修改笔记", body: e instanceof Error ? e.message : String(e), error: true });
        }
        return;
      case "annotationDelete":
        try {
          await api.deleteAnnotation(m.annotationId);
          if (bookId !== null) mutate<Annotation[]>(`book:${bookId}:notes`, (d) => d?.filter((x) => x.id !== m.annotationId));
        } catch (e) {
          log.warn("annotation delete failed", e);
          post({ v: PROTOCOL_VERSION, type: "toast", title: "未能删除笔记", body: e instanceof Error ? e.message : String(e), error: true });
        }
        return;
      case "finished":
        // saved with this device's progress, so our own progress.updated is not taken for another device
        s.finished = true;
        await saveProgress();
        return;
      case "cover": {
        if (bookId === null || s.coverSent || s.prep?.cover) return;
        s.coverSent = true;
        try {
          const fd = new FormData();
          if (native) fd.append("file", { uri: m.dataUrl, name: "cover.png", type: "image/png" } as unknown as Blob);
          else fd.append("file", await (await fetch(m.dataUrl)).blob(), "cover.png");
          await api.uploadCover(bookId, fd, "client");
          log.info("client cover uploaded", { bookId });
        } catch (e) {
          log.warn("cover upload failed", e);
        }
        return;
      }
      case "haptic":
        if (native) HAPTIC[m.style]?.();
        return;
      case "brightness":
        if (!native) return;
        try {
          if (s.originalBrightness === null) s.originalBrightness = await Brightness.getBrightnessAsync();
          await Brightness.setBrightnessAsync(m.value ?? s.originalBrightness);
        } catch (e) {
          log.warn("brightness failed", e);
        }
        return;
      case "keepAwake":
        if (m.on) void activateKeepAwakeAsync("reader").catch((e: unknown) => log.warn("keep-awake failed", e));
        else void deactivateKeepAwake("reader");
        return;
      case "menu":
        if (native) setStatusBarHidden(!m.visible, "fade");
        return;
      case "link":
        void WebBrowser.openBrowserAsync(m.url).catch((e: unknown) => log.warn("open link failed", e));
        return;
      case "error":
        log.error("reader error", { code: m.code, message: m.message });
        if (!st.current.sentOpen || phase.kind !== "open") fail(m.message);
        return;
      case "openBook":
        // next book in the series from the reader's end page: save, then replace this reader
        await saveProgress();
        st.current.closing = true;
        router.replace(`/read/${m.bookId}`);
        return;
      case "closed":
        void leave();
        return;
    }
  }, [bookId, fade, fail, leave, phase.kind, post, runSync, saveProgress, sendOpen]);

  // ---- system: appearance, insets, other devices' progress, back button, cleanup ----
  useEffect(() => {
    if (st.current.sentOpen) post({ v: PROTOCOL_VERSION, type: "appearance", systemDark: dark, safeArea: insets });
  }, [dark, insets, post]);

  useEffect(() => {
    if (bookId === null) return;
    return onServerEvent(async (ev) => {
      if (ev.type !== "progress.updated" || ev.bookId !== bookId || ev.device === deviceName) return;
      try {
        const p = await api.progress(bookId);
        if (p) post({ v: PROTOCOL_VERSION, type: "progressRemote", progress: p });
      } catch (e) {
        log.warn("remote progress fetch failed", e);
      }
    });
  }, [bookId, post]);

  useEffect(() => {
    if (!native) return;
    const sub = BackHandler.addEventListener("hardwareBackPress", () => {
      if (!st.current.sentOpen) return false;
      post({ v: PROTOCOL_VERSION, type: "close" });
      // the reader answers `closed` after flushing; leave anyway if it does not (logged)
      setTimeout(() => {
        if (!st.current.closing) {
          log.warn("reader did not answer close");
          void leave();
        }
      }, 1500);
      return true;
    });
    return () => sub.remove();
  }, [leave, post]);

  useEffect(() => {
    const s = st.current;
    setReaderOpen(true);
    return () => {
      setReaderOpen(false);
      if (s.saveTimer) void saveProgress();
      if (native) {
        setStatusBarHidden(false, "fade");
        void deactivateKeepAwake("reader");
        if (s.originalBrightness !== null) void Brightness.setBrightnessAsync(s.originalBrightness).catch((e: unknown) => log.warn("brightness restore failed", e));
      }
    };
  }, [saveProgress]);

  const theme = prep ? effectiveTheme(prep.settings, dark) : dark ? "night" : "day";
  const bg = THEME_BG[theme];
  const fg = THEME_FG[theme];
  // the page and the books live under one root, so one read-access grant covers both
  const localDir = native && cacheRoot ? cacheRoot.uri : undefined;
  useEffect(() => { log.info("frame", { bookId, page: pageUri?.startsWith("file:") ? "local" : pageUri, localDir: !!localDir }); }, [pageUri, localDir]); // eslint-disable-line react-hooks/exhaustive-deps
  const pct = dl && dl.total > 0 ? Math.min(1, dl.done / dl.total) : 0;

  return (
    <View style={{ flex: 1, backgroundColor: bg }}>
      {prep && pageUri && phase.kind !== "error" ? (
        <ReaderFrame key={attempt} ref={frame} uri={pageUri} localDir={localDir} background={bg} onMessage={(m) => void onMessage(m)} onLoadError={fail} />
      ) : null}
      {phase.kind !== "open" ? (
        <Animated.View pointerEvents={phase.kind === "error" ? "auto" : "box-none"} style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0, backgroundColor: bg, opacity: fade, alignItems: "center", justifyContent: "center", padding: 32, gap: 16 }}>
          <Cover cover={prep?.cover} url={prep?.coverUri} title={title} width={120} radius={8} />
          <Text style={{ color: fg, fontSize: 17, fontWeight: "700", textAlign: "center" }} numberOfLines={2}>{title}</Text>
          {phase.kind === "error" ? (
            <>
              <Text style={{ color: fg, opacity: 0.75, fontSize: 14, textAlign: "center", lineHeight: 20 }}>{phase.message}</Text>
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 10, justifyContent: "center" }}>
                <PillButton small icon="refresh" label="重试" onPress={() => { setPhase({ kind: "preparing" }); setDl(null); setAttempt((a) => a + 1); }} />
                <PillButton small variant="soft" label="返回" onPress={() => void leave()} />
              </View>
            </>
          ) : dl ? (
            <View style={{ width: 220, gap: 8, alignItems: "center" }}>
              <View style={{ width: "100%", height: 4, borderRadius: 2, backgroundColor: fg + "22", overflow: "hidden" }}>
                <View style={{ width: `${Math.round(pct * 100)}%`, height: "100%", borderRadius: 2, backgroundColor: fg }} />
              </View>
              <Text style={{ color: fg, opacity: 0.7, fontVariant: ["tabular-nums"] }}>正在下载到本机 {Math.round(pct * 100)}% · {size(dl.done)} / {size(dl.total)}</Text>
            </View>
          ) : (
            <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
              <ActivityIndicator color={fg} />
              <Text style={{ color: fg, opacity: 0.7 }}>{phase.kind === "preparing" ? "正在准备…" : "正在打开…"}</Text>
            </View>
          )}
        </Animated.View>
      ) : null}
      {phase.kind !== "open" ? (
        <Pressable accessibilityLabel="返回" hitSlop={12} onPress={() => void leave()} style={{ position: "absolute", top: insets.top + 8, left: 16, width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", backgroundColor: "rgba(127,127,127,0.25)" }}>
          <Ionicons name="close" size={22} color={fg} />
        </Pressable>
      ) : null}
    </View>
  );
}
