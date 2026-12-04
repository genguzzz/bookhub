// Host side of the reader protocol (docs/READER.md §2–3, shared/reader-protocol.ts). The reader bundle draws
// every reading screen (bars, TOC, settings, search, notes); the app stores what it reports (progress,
// settings, annotations, cover), plays haptics, and controls screen brightness, keep-awake and the status
// bar. Before the reader reports `loaded` the host shows the cover; if the page or the book cannot open it
// shows the reason with 重试 / 打开本机副本 / 返回.
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Animated, BackHandler, Platform, Pressable, Text, View, useColorScheme } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets } from "react-native-safe-area-context";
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
import { offlineEntry, readerPage, savePending } from "@/lib/offline";
import { getSettings, useSettings } from "@/lib/settings";
import { setReaderOpen } from "@/lib/theme";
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
  offline: boolean; // opened from the copy on this phone
}

type Phase = { kind: "preparing" } | { kind: "loading" } | { kind: "open" } | { kind: "error"; message: string; offlineCopy: boolean };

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

export function ReaderHost({ bookId, title, prepare, initialOffline = false }: {
  bookId: number | null; title: string; prepare: (offline: boolean) => Promise<Prepared>; initialOffline?: boolean;
}) {
  const insets = useSafeAreaInsets();
  // the app's day/night (Settings: follow system or manual), which the reader treats as "system"
  const pref = useSettings((s) => s.theme);
  const sys = useColorScheme();
  const dark = pref === "dark" || (pref === "system" && sys === "dark");
  const frame = useRef<ReaderFrameHandle>(null);
  const [phase, setPhase] = useState<Phase>({ kind: "preparing" });
  const [offline, setOffline] = useState(initialOffline);
  const [prep, setPrep] = useState<Prepared | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [fade] = useState(() => new Animated.Value(1));
  const st = useRef({
    ready: false, sentOpen: false, relocate: null as Extract<ReaderToHost, { type: "relocate" }> | null, saveTimer: null as ReturnType<typeof setTimeout> | null,
    saveFailedShown: false, finished: false, coverSent: false, originalBrightness: null as number | null, closing: false, prep: null as Prepared | null, global: null as ReaderSettings | null, override: null as Partial<ReaderSettings> | null,
  });

  const post = useCallback((m: HostToReader) => frame.current?.post(m), []);
  const fail = useCallback((message: string) => {
    log.warn("reader failed", { bookId, message });
    setPhase({ kind: "error", message, offlineCopy: !!(bookId && offlineEntry(bookId) && readerPage?.exists) });
  }, [bookId]);

  // ---- prepare (book, settings, progress, annotations) ----
  useEffect(() => {
    let gone = false;
    st.current.ready = false;
    st.current.sentOpen = false;
    fade.setValue(1);
    prepare(offline)
      .then((p) => {
        if (gone) return;
        st.current.prep = p;
        st.current.global = p.globalSettings;
        st.current.override = p.override;
        setPrep(p);
        setPhase({ kind: "loading" });
        log.info("prepared", { bookId, engine: p.book.engine, format: p.book.format, offline: p.offline, hasLocator: !!p.locator });
      })
      .catch((e: unknown) => {
        if (!gone) fail(e instanceof Error ? e.message : String(e));
      });
    return () => {
      gone = true;
    };
  }, [prepare, offline, attempt, fade, fail, bookId]);

  const sendOpen = useCallback(() => {
    const p = st.current.prep;
    if (!p || !st.current.ready || st.current.sentOpen) return;
    st.current.sentOpen = true;
    const token = getSettings().token;
    post({
      v: PROTOCOL_VERSION,
      type: "open",
      book: p.book,
      auth: p.offline || !token ? undefined : { header: `Bearer ${token}` },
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
      if (!st.current.ready) fail("阅读器没有响应，可能是网络太慢或服务器上的阅读器还没有构建");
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
    if (p.offline) {
      savePending(bookId, body);
      return;
    }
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
      if (offlineEntry(bookId)) savePending(bookId, body);
      if (!s.saveFailedShown) {
        s.saveFailedShown = true;
        post({ v: PROTOCOL_VERSION, type: "toast", title: "未能保存阅读进度", body: offlineEntry(bookId) ? "已记在本机，联网后会自动同步" : e instanceof Error ? e.message : String(e), error: true });
      }
    }
  }, [bookId, post]);

  const leave = useCallback(async () => {
    if (st.current.closing) return;
    st.current.closing = true;
    await saveProgress();
    if (router.canGoBack()) router.back();
    else router.replace("/");
  }, [saveProgress]);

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
        Animated.timing(fade, { toValue: 0, duration: 320, useNativeDriver: native }).start(() => setPhase({ kind: "open" }));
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
      case "turnFallback":
        log.info("turn mode fallback", { from: m.from, to: m.to, reason: m.reason });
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
  }, [bookId, fade, fail, leave, phase.kind, post, saveProgress, sendOpen]);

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
  const pageUri = offline && readerPage ? readerPage.uri : `${getSettings().server}/reader/reader.html`;
  const localDir = offline && readerPage ? readerPage.uri.replace(/reader\/reader\.html$/, "") : undefined;

  return (
    <View style={{ flex: 1, backgroundColor: bg }}>
      {prep && phase.kind !== "error" ? (
        <ReaderFrame key={`${attempt}:${offline}`} ref={frame} uri={pageUri} localDir={localDir} background={bg} onMessage={(m) => void onMessage(m)} onLoadError={fail} />
      ) : null}
      {phase.kind !== "open" ? (
        <Animated.View pointerEvents={phase.kind === "error" ? "auto" : "box-none"} style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0, backgroundColor: bg, opacity: fade, alignItems: "center", justifyContent: "center", padding: 32, gap: 16 }}>
          <Cover cover={prep?.cover} url={prep?.coverUri} title={title} width={120} radius={8} />
          <Text style={{ color: fg, fontSize: 17, fontWeight: "700", textAlign: "center" }} numberOfLines={2}>{title}</Text>
          {phase.kind === "error" ? (
            <>
              <Text style={{ color: fg, opacity: 0.75, fontSize: 14, textAlign: "center", lineHeight: 20 }}>{phase.message}</Text>
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 10, justifyContent: "center" }}>
                <PillButton small icon="refresh" label="重试" onPress={() => { setPhase({ kind: "preparing" }); setOffline(false); setAttempt((a) => a + 1); }} />
                {phase.offlineCopy && !offline ? <PillButton small variant="soft" icon="phone-portrait-outline" label="打开本机副本" onPress={() => { setPhase({ kind: "preparing" }); setOffline(true); setAttempt((a) => a + 1); }} /> : null}
                <PillButton small variant="soft" label="返回" onPress={() => void leave()} />
              </View>
            </>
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
