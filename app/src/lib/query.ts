// Tiny data cache (pattern from mediahub-oss lib/query.ts): one entry per key, shared by every screen
// that asks for it, so going back to a list shows the last data at once while it refreshes. Nothing polls:
// server events (lib/events.ts) call `invalidate(prefix)`, which refetches the keys a mounted screen
// shows and marks the rest stale for their next focus.
import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { Platform } from "react-native";
import { useFocusEffect } from "expo-router";
import { File, Paths } from "expo-file-system";
import { ApiError, type ErrorAction, type Paged } from "./api";
import { logger } from "./log";

const log = logger("query");

interface Entry<T> {
  data?: T;
  error?: string;
  errorCode?: string;
  errorAction?: ErrorAction;
  loading: boolean;
  at: number;
  seq: number;
}

const entries = new Map<string, Entry<unknown>>();
const listeners = new Map<string, Set<() => void>>();
const fetchers = new Map<string, () => Promise<unknown>>(); // latest fetcher of each mounted key
const EMPTY: Entry<unknown> = { loading: false, at: 0, seq: 0 };

// Entries with data are mirrored to one JSON file so a cold start without network still shows the last
// lists. Memory only on web (expo-file-system has no web implementation).
// SCHEMA is the shape of the cached API data: bump it whenever an API type gains or changes a field the screens
// read, so a file written by an older build is dropped instead of rendered (a book cached before `rating` existed
// had it undefined, and the book page threw). Files without a version are version 0.
const SCHEMA = 2;
const STORE_MAX = 4_000_000;
const store = Platform.OS === "web" ? null : new File(Paths.document, "query-cache.json");
let saveTimer: ReturnType<typeof setTimeout> | null = null;

try {
  if (store?.exists) {
    const file = JSON.parse(store.textSync()) as { v?: number; entries?: Record<string, { data: unknown; at: number }> };
    if (file.v === SCHEMA && file.entries) {
      for (const [k, v] of Object.entries(file.entries)) if (v && v.data !== undefined) entries.set(k, { data: v.data, loading: false, at: v.at || 0, seq: 0 });
    } else log.info("cache file from an older schema, starting empty", { found: file.v ?? 0, want: SCHEMA });
  }
} catch (e) {
  log.warn("cache file unreadable, starting empty", e);
}

function save() {
  saveTimer = null;
  if (!store) return;
  try {
    const live = [...entries.entries()].filter(([k, e]) => e.data !== undefined && !k.endsWith("#more")).sort((a, b) => b[1].at - a[1].at);
    const out: Record<string, { data: unknown; at: number }> = {};
    let size = 0;
    for (const [k, e] of live) {
      const j = JSON.stringify(e.data);
      if (size + j.length > STORE_MAX) continue;
      size += j.length;
      out[k] = { data: e.data, at: e.at };
    }
    if (!store.exists) store.create({ intermediates: true });
    store.writeSync(JSON.stringify({ v: SCHEMA, entries: out }));
  } catch (e) {
    log.warn("cache save failed", e);
  }
}

function emit(key: string) {
  listeners.get(key)?.forEach((l) => l());
}

function set(key: string, patch: Partial<Entry<unknown>>) {
  entries.set(key, { ...(entries.get(key) ?? EMPTY), ...patch });
  // the mirror serialises up to STORE_MAX on the JS thread: run it when idle, not in the middle of a transition
  if ("data" in patch && !saveTimer) saveTimer = setTimeout(() => (typeof requestIdleCallback === "function" ? requestIdleCallback(save, { timeout: 5000 }) : save()), 3000);
  emit(key);
}

const inflight = new Map<string, Promise<unknown>>();

/** Fetch a key. A load already running for the key is shared (two screens, a quick re-focus). A failure is
 * remembered like an answer (`at`), so focus does not refetch it at once: the error shows with Retry until then. */
export function load<T>(key: string, fn: () => Promise<T>): Promise<T | undefined> {
  const running = inflight.get(key) as Promise<T | undefined> | undefined;
  if (running) return running;
  const p = run(key, fn).finally(() => inflight.delete(key));
  inflight.set(key, p);
  return p;
}

async function run<T>(key: string, fn: () => Promise<T>): Promise<T | undefined> {
  const seq = (entries.get(key)?.seq ?? 0) + 1;
  set(key, { loading: true, seq });
  try {
    const data = await fn();
    if (entries.get(key)?.seq === seq) set(key, { data, error: undefined, errorCode: undefined, errorAction: undefined, loading: false, at: Date.now() });
    return data;
  } catch (e) {
    const err = e instanceof ApiError ? e : null;
    log.warn(`load ${key} failed`, e);
    if (entries.get(key)?.seq === seq) set(key, { error: e instanceof Error ? e.message : String(e), errorCode: err?.code, errorAction: err?.action, loading: false, at: Date.now() });
    return undefined;
  }
}

export function getCached<T>(key: string): T | undefined {
  return entries.get(key)?.data as T | undefined;
}

// Change cached data in place (optimistic updates after an action).
export function mutate<T>(key: string, fn: (d: T | undefined) => T | undefined) {
  const cur = entries.get(key) as Entry<T> | undefined;
  set(key, { data: fn(cur?.data) });
}

/** Mark every key starting with `prefix` stale; keys a mounted screen shows are refetched now. */
export function invalidate(prefix: string) {
  for (const k of [...entries.keys()]) {
    if (!k.startsWith(prefix)) continue;
    set(k, { at: 0 });
    const f = fetchers.get(k);
    if (f && (listeners.get(k)?.size ?? 0) > 0 && !entries.get(k)?.loading) void load(k, f);
  }
}

/** Mark keys stale without refetching now (they reload on their next focus). */
export function markStale(prefix: string) {
  for (const k of [...entries.keys()]) if (k.startsWith(prefix)) set(k, { at: 0 });
}

export function clearAll() {
  entries.clear();
  if (saveTimer) clearTimeout(saveTimer);
  saveTimer = null;
  try {
    if (store?.exists) store.delete();
  } catch (e) {
    log.warn("cache delete failed", e);
  }
  for (const k of listeners.keys()) emit(k);
}

function useEntry<T>(key: string | null): Entry<T> {
  const k = key ?? "";
  return useSyncExternalStore(
    (l) => {
      if (!listeners.has(k)) listeners.set(k, new Set());
      listeners.get(k)!.add(l);
      return () => listeners.get(k)?.delete(l);
    },
    () => (key ? (entries.get(k) as Entry<T> | undefined) ?? (EMPTY as Entry<T>) : (EMPTY as Entry<T>)),
  );
}

export function useQuery<T>(key: string | null, fn: () => Promise<T>, opts: { staleMs?: number } = {}) {
  const k = key ?? "";
  const entry = useEntry<T>(key);
  const fnRef = useRef(fn);
  useEffect(() => {
    fnRef.current = fn;
  });
  useEffect(() => {
    if (!key) return;
    const f = () => fnRef.current();
    fetchers.set(k, f);
    return () => {
      if (fetchers.get(k) === f) fetchers.delete(k);
    };
  }, [key, k]);
  const refresh = useCallback(async () => {
    if (key) await load(k, () => fnRef.current());
  }, [key, k]);
  const stale = opts.staleMs ?? 30_000;
  useFocusEffect(
    useCallback(() => {
      if (!key) return;
      const e = entries.get(k);
      if (!e || (!e.loading && Date.now() - e.at > stale)) void refresh();
    }, [key, k, refresh, stale]),
  );
  return { data: entry.data, error: entry.error, errorCode: entry.errorCode, errorAction: entry.errorAction, loading: entry.loading, refresh, at: entry.at };
}

interface Pages<T> {
  items: T[];
  total: number;
  done: boolean;
}

const byId = (x: unknown) => (x as { id: number }).id;

// Offset-paged list (API.md `Paged<T>`) that grows in place: `more()` fetches the next page and appends.
// A refresh refetches everything loaded so far in one request (limit = loaded count, ≤ 200). `idOf` names an
// item for de-duplication across pages (default: its `id`).
export function usePaged<T>(key: string | null, fetchPage: (offset: number, limit: number) => Promise<Paged<T>>, pageSize = 60, idOf: (x: T) => string | number = byId) {
  const fetchRef = useRef(fetchPage);
  const idOfRef = useRef(idOf);
  useEffect(() => {
    fetchRef.current = fetchPage;
    idOfRef.current = idOf;
  });
  const q = useQuery<Pages<T>>(key, async () => {
    const cur = key ? (entries.get(key)?.data as Pages<T> | undefined) : undefined;
    const limit = Math.min(200, Math.max(pageSize, cur?.items.length ?? 0));
    const r = await fetchRef.current(0, limit);
    return { items: r.items, total: r.total, done: r.items.length >= r.total || r.items.length < limit };
  });
  const moreKey = `${key}#more`;
  const moreEntry = useEntry<boolean>(key ? moreKey : null);
  const more = useCallback(async () => {
    if (!key) return;
    const cur = entries.get(key)?.data as Pages<T> | undefined;
    if (!cur || cur.done || entries.get(moreKey)?.loading || entries.get(moreKey)?.error) return;
    await load(moreKey, async () => {
      const r = await fetchRef.current(cur.items.length, pageSize);
      const now = (entries.get(key)?.data as Pages<T> | undefined) ?? cur;
      const seen = new Set(now.items.map(idOfRef.current));
      const items = [...now.items, ...r.items.filter((x) => !seen.has(idOfRef.current(x)))];
      set(key, { data: { items, total: r.total, done: r.items.length < pageSize || items.length >= r.total } });
      return true;
    });
  }, [key, moreKey, pageSize]);
  const retryMore = useCallback(() => {
    set(moreKey, { error: undefined });
    void more();
  }, [moreKey, more]);
  return {
    items: q.data?.items ?? [],
    total: q.data?.total,
    hasData: !!q.data,
    loading: q.loading,
    error: q.error,
    errorAction: q.errorAction,
    refresh: q.refresh,
    more,
    retryMore,
    moreError: moreEntry.error,
    loadingMore: moreEntry.loading,
    hasMore: !!q.data && !q.data.done,
  };
}

// ScrollView props for infinite scroll: calls `more` near the bottom, and when the content is shorter than
// the screen (no scroll events then).
export function useAutoMore(more: () => void, threshold = 800) {
  const box = useRef({ view: 0, content: 0, y: 0 });
  const moreRef = useRef(more);
  useEffect(() => {
    moreRef.current = more;
  });
  return useMemo(() => {
    const b = box.current;
    const check = () => {
      if (b.view && b.content && b.content - b.y - b.view < threshold) moreRef.current();
    };
    return {
      scrollEventThrottle: 100,
      onScroll: (e: { nativeEvent: { contentOffset: { y: number }; contentSize: { height: number }; layoutMeasurement: { height: number } } }) => {
        b.y = e.nativeEvent.contentOffset.y;
        b.content = e.nativeEvent.contentSize.height;
        b.view = e.nativeEvent.layoutMeasurement.height;
        check();
      },
      onLayout: (e: { nativeEvent: { layout: { height: number } } }) => {
        b.view = e.nativeEvent.layout.height;
        check();
      },
      onContentSizeChange: (_w: number, h: number) => {
        b.content = h;
        check();
      },
    };
  }, [threshold]);
}
