// Data hooks: load once, reload on demand or when an SSE event names what is shown (no polling). The last result of
// each call site and arguments is kept for the session, so going back to a page shows it at once and refreshes it
// quietly instead of starting over with a skeleton. `fresh` says the data on screen came from the network after a
// skeleton (no kept copy when these arguments became current): only then do lists play their entrance animation
// (the `enter` class, styles.css), so coming back to a page shows it as it was, without animating it again.
import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import type { ServerEvent } from "@shared/api-types";
import { onEvent } from "@/api/events";

export interface Loaded<T> {
  data: T | undefined;
  error: unknown;
  loading: boolean;
  /** Shown after a skeleton, not from the kept copy: put the `enter` class on the content. */
  fresh: boolean;
  reload: () => Promise<void>;
  set: (fn: (d: T | undefined) => T | undefined) => void;
}

const kept = new Map<string, unknown>();
/** Cache key of a hook call: the loader's source (the call site) and its arguments. */
const keyOf = (fn: unknown, deps: unknown[]) => {
  try {
    return String(fn) + "\u0000" + JSON.stringify(deps);
  } catch {
    return null;
  }
};

export function useLoad<T>(fn: () => Promise<T>, deps: unknown[]): Loaded<T> {
  const key = keyOf(fn, deps);
  // data and error are tagged with the arguments they belong to: in the render right after the arguments change
  // (another source, another id) the previous call's result must not show — a page would act on it (e.g. ask the new
  // source for the old source's section)
  const [st, setSt] = useState<{ key: string | null; data: T | undefined; error: unknown }>(() => ({
    key, data: key ? (kept.get(key) as T | undefined) : undefined, error: null,
  }));
  const [loading, setLoading] = useState(() => !(key && kept.has(key)));
  const [cold, setCold] = useState(() => ({ key, v: !(key && kept.has(key)) }));
  const seq = useRef(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const keyRef = useRef(key);
  keyRef.current = key;
  const reload = useCallback(async () => {
    const my = ++seq.current;
    const k = keyRef.current;
    if (!(k && kept.has(k))) setLoading(true); // with kept data the page stays as it is while it refreshes
    try {
      const d = await fnRef.current();
      if (my !== seq.current) return;
      if (k) kept.set(k, d);
      setSt({ key: k, data: d, error: null });
    } catch (e) {
      if (my !== seq.current) return;
      console.warn("[web] load failed", e);
      setSt((cur) => ({ key: k, data: cur.key === k ? cur.data : undefined, error: e }));
    } finally {
      if (my === seq.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    setSt({ key, data: key ? (kept.get(key) as T | undefined) : undefined, error: null });
    setCold((c) => (c.key === key ? c : { key, v: !(key && kept.has(key)) }));
    reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  const current = st.key === key;
  return {
    data: current ? st.data : key ? (kept.get(key) as T | undefined) : undefined,
    error: current ? st.error : null,
    loading: current ? loading : !(key && kept.has(key)),
    fresh: cold.key === key ? cold.v : !(key && kept.has(key)),
    reload,
    set: (f) => setSt((cur) => {
      const n = f(cur.key === keyRef.current ? cur.data : undefined);
      if (keyRef.current) kept.set(keyRef.current, n);
      return { key: keyRef.current, data: n, error: cur.error };
    }),
  };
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
  const key = keyOf(fetch, deps);
  const start = key ? (kept.get(key) as { items: T[]; total: number } | undefined) : undefined;
  const [items, setItems] = useState<T[] | undefined>(start?.items);
  const [total, setTotal] = useState(start?.total ?? 0);
  const keyRef = useRef(key);
  keyRef.current = key;
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [appending, setAppending] = useState(false);
  const [fresh, setFresh] = useState(!start);
  const seq = useRef(0);
  const ref = useRef(fetch);
  ref.current = fetch;
  const load = useCallback(async (offset: number, count: number, replace: boolean) => {
    const my = ++seq.current;
    setBusy(true);
    setAppending(!replace);
    try {
      const r = await ref.current(offset, count);
      if (my !== seq.current) return;
      setItems((old) => {
        const next = replace || !old ? r.items : [...old, ...r.items];
        if (keyRef.current) kept.set(keyRef.current, { items: next, total: r.total });
        return next;
      });
      setTotal(r.total);
      setError(null);
    } catch (e) {
      if (my !== seq.current) return;
      console.warn("[web] list failed", e);
      setError(e);
    } finally {
      if (my === seq.current) {
        setBusy(false);
        setAppending(false);
      }
    }
  }, []);
  useEffect(() => {
    const k = keyOf(ref.current, deps);
    const have = k ? (kept.get(k) as { items: T[]; total: number } | undefined) : undefined;
    setItems(have?.items);
    setTotal(have?.total ?? 0);
    setFresh(!have);
    // with kept items: refresh what was loaded (as many rows), quietly
    load(0, have ? Math.max(limit, Math.min(200, have.items.length)) : limit, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  const more = useCallback(() => {
    if (busy || !items || items.length >= total) return;
    load(items.length, limit, false);
  }, [busy, items, total, limit, load]);
  const reload = useCallback(() => load(0, Math.max(limit, Math.min(200, items?.length ?? limit)), true), [items, limit, load]);
  // `appending`: a next page is on its way (a quiet refresh of what is shown does not count)
  return { items, total, error, busy, appending, fresh, more, reload, hasMore: !!items && items.length < total };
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

/**
 * Back from a page: to the previous page when it belongs to this app (react-router gives the first entry of the
 * session the key "default"), else to `fallback` — a tab opened on a book, or arriving from another site, has no
 * app page behind it.
 */
export function useBack(fallback: string) {
  const nav = useNavigate();
  const loc = useLocation();
  return useCallback(() => {
    if (loc.key !== "default" && window.history.length > 1) nav(-1);
    else nav(fallback, { replace: true });
  }, [nav, loc.key, fallback]);
}
