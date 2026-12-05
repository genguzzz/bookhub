// Page-numbered source lists (search / explore, API.md §7): page 1 on key change, `more()` appends the next page.
import { useCallback, useEffect, useState } from "react";
import { ApiError, type ErrorAction, type SourcePage } from "@/lib/api";
import { logger } from "@/lib/log";

const log = logger("source");

export function usePages(key: string | null, fetchPage: (page: number) => Promise<SourcePage>) {
  const [state, setState] = useState<{ key: string | null; items: SourcePage["items"]; page: number; hasMore: boolean; total: number | null; loading: boolean; error: string | null; action?: ErrorAction }>({ key: null, items: [], page: 0, hasMore: false, total: null, loading: false, error: null });
  const load = useCallback(async (page: number, k: string) => {
    setState((s) => ({ ...s, key: k, loading: true, error: null, ...(page === 1 ? { items: [], page: 0 } : {}) }));
    try {
      const r = await fetchPage(page);
      setState((s) => (s.key !== k ? s : { ...s, items: page === 1 ? r.items : [...s.items, ...r.items.filter((x) => !s.items.some((y) => y.id === x.id))], page, hasMore: r.hasMore, total: r.total, loading: false }));
    } catch (e) {
      log.warn("page load failed", { key: k, page, e });
      setState((s) => (s.key !== k ? s : { ...s, loading: false, error: e instanceof Error ? e.message : String(e), action: e instanceof ApiError ? e.action : undefined }));
    }
  }, [fetchPage]);
  useEffect(() => {
    if (key) void load(1, key);
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- fetchPage follows key
  return {
    ...state,
    refresh: () => (key ? load(1, key) : Promise.resolve()),
    more: () => {
      if (key && state.hasMore && !state.loading && !state.error) void load(state.page + 1, key);
    },
    retryMore: () => key && void load(state.page + 1, key),
  };
}

