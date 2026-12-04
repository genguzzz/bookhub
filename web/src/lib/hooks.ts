// Data hooks: load once, reload on demand or when an SSE event names what is shown (no polling).
import { useCallback, useEffect, useRef, useState } from "react";
import type { ServerEvent } from "@shared/api-types";
import { onEvent } from "@/api/events";

export interface Loaded<T> {
  data: T | undefined;
  error: unknown;
  loading: boolean;
  reload: () => Promise<void>;
  set: (fn: (d: T | undefined) => T | undefined) => void;
}

export function useLoad<T>(fn: () => Promise<T>, deps: unknown[]): Loaded<T> {
  const [data, setData] = useState<T | undefined>(undefined);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const seq = useRef(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const reload = useCallback(async () => {
    const my = ++seq.current;
    setLoading(true);
    try {
      const d = await fnRef.current();
      if (my !== seq.current) return;
      setData(d);
      setError(null);
    } catch (e) {
      if (my !== seq.current) return;
      console.warn("[web] load failed", e);
      setError(e);
    } finally {
      if (my === seq.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    setData(undefined);
    reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  return { data, error, loading, reload, set: (f) => setData((d) => f(d)) };
}

/** Subscribe to server events while mounted. */
export function useServerEvent(handler: (ev: ServerEvent) => void) {
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => onEvent((ev) => ref.current(ev)), []);
}

/** Reload when a library event, or a resync, arrives. Debounced so a scan's burst of events reloads once. */
export function useReloadOn(reload: () => void, match: (ev: ServerEvent) => boolean) {
  const t = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useServerEvent((ev) => {
    if (ev.type !== "resync" && !match(ev)) return;
    clearTimeout(t.current);
    t.current = setTimeout(reload, 300);
  });
}

export function useMedia(q: string) {
  const [m, setM] = useState(() => matchMedia(q).matches);
  useEffect(() => {
    const mq = matchMedia(q);
    const f = () => setM(mq.matches);
    mq.addEventListener("change", f);
    return () => mq.removeEventListener("change", f);
  }, [q]);
  return m;
}

export function useLocalState<T>(key: string, initial: T): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => {
    try {
      const s = localStorage.getItem(`bookhub.${key}`);
      return s ? (JSON.parse(s) as T) : initial;
    } catch {
      return initial;
    }
  });
  return [
    v,
    (n: T) => {
      setV(n);
      localStorage.setItem(`bookhub.${key}`, JSON.stringify(n));
    },
  ];
}

/** Offset-paged list with infinite scroll. `reload` refetches the pages loaded so far in one request. */
export function usePaged<T>(fetch: (offset: number, limit: number) => Promise<{ items: T[]; total: number }>, deps: unknown[], limit = 60) {
  const [items, setItems] = useState<T[] | undefined>(undefined);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  const ref = useRef(fetch);
  ref.current = fetch;
  const load = useCallback(async (offset: number, count: number, replace: boolean) => {
    const my = ++seq.current;
    setBusy(true);
    try {
      const r = await ref.current(offset, count);
      if (my !== seq.current) return;
      setItems((old) => (replace || !old ? r.items : [...old, ...r.items]));
      setTotal(r.total);
      setError(null);
    } catch (e) {
      if (my !== seq.current) return;
      console.warn("[web] list failed", e);
      setError(e);
    } finally {
      if (my === seq.current) setBusy(false);
    }
  }, []);
  useEffect(() => {
    setItems(undefined);
    load(0, limit, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  const more = useCallback(() => {
    if (busy || !items || items.length >= total) return;
    load(items.length, limit, false);
  }, [busy, items, total, limit, load]);
  const reload = useCallback(() => load(0, Math.max(limit, Math.min(200, items?.length ?? limit)), true), [items, limit, load]);
  return { items, total, error, busy, more, reload, hasMore: !!items && items.length < total };
}

/** Calls `fn` when the sentinel element scrolls into view. */
export function useSentinel(fn: () => void) {
  const ref = useRef<HTMLDivElement | null>(null);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && fnRef.current(), { rootMargin: "600px 0px" });
    io.observe(el);
    return () => io.disconnect();
  });
  return ref;
}
