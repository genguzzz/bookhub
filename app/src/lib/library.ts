// The personal library (docs/MULTIUSER.md): adding a book or series that is already on the server ("add to library")
// and removing one ("remove from library"). Source lists are cached per query, so an add is remembered here by
// source item and every card, row and item page showing that item switches to "in library" at once, without a refetch.
import { useSyncExternalStore } from "react";
import { router } from "expo-router";
import { api, type InStore, type Quota, type SourceItem } from "./api";
import { invalidate, mutate } from "./query";
import { toast, toastError } from "@/components/ui";
import { logger } from "./log";

const log = logger("library");

type InLibrary = NonNullable<SourceItem["inLibrary"]>;

const added = new Map<string, InLibrary>(); // "sourceId/itemId" → where it is in my library now
const listeners = new Set<() => void>();
let version = 0;
const changed = () => {
  version++;
  listeners.forEach((l) => l());
};
const keyOf = (sourceId: string, itemId: string) => `${sourceId}/${itemId}`;

/** The item's library state, with adds made in this session applied. */
export function useMembership(item: { sourceId: string; id: string; inLibrary: SourceItem["inLibrary"]; inStore: InStore | null } | null | undefined) {
  useSyncExternalStore((l) => { listeners.add(l); return () => listeners.delete(l); }, () => version);
  if (!item) return { inLibrary: null, inStore: null };
  const local = added.get(keyOf(item.sourceId, item.id));
  if (local) return { inLibrary: local, inStore: null };
  return { inLibrary: item.inLibrary, inStore: item.inLibrary ? null : item.inStore };
}

function refreshLists(quota: Quota) {
  mutate<{ quota: Quota }>("me", (m) => (m ? { ...m, quota } : m));
  for (const k of ["home", "books", "works", "series", "library", "search"]) invalidate(k);
}

/** "Add to library" for a book or series already on the server. Returns false when it did not happen (toast shown). */
export async function addToLibrary(item: { sourceId: string; id: string; title: string }, store: InStore): Promise<boolean> {
  try {
    const r = await api.addToLibrary(store.seriesId ? { seriesId: store.seriesId } : { bookIds: [store.bookId!] });
    added.set(keyOf(item.sourceId, item.id), { bookId: store.seriesId ? null : store.bookId ?? null, seriesId: store.seriesId ?? null });
    changed();
    refreshLists(r.quota);
    log.info("added to library", { item: keyOf(item.sourceId, item.id), bookId: store.bookId, seriesId: store.seriesId });
    toast("已加入书库", store.title ?? item.title, { label: "打开", onPress: () => openInLibrary(added.get(keyOf(item.sourceId, item.id))!) });
    return true;
  } catch (e) {
    log.warn("add to library failed", e);
    toastError("未能加入书库", e);
    return false;
  }
}

export function openInLibrary(l: InLibrary) {
  if (l.bookId) router.push(`/book/${l.bookId}`);
  else if (l.seriesId) router.push(`/series/${l.seriesId}`);
}

/** "Remove from library" (confirmed by the caller): only the membership goes; progress and notes stay. */
export async function removeFromLibrary(target: { bookId: number } | { seriesId: number }) {
  const r = "bookId" in target ? await api.removeFromLibrary(target.bookId) : await api.removeSeriesFromLibrary(target.seriesId);
  for (const [k, v] of added) {
    if (("bookId" in target && v.bookId === target.bookId) || ("seriesId" in target && v.seriesId === target.seriesId)) added.delete(k);
  }
  changed();
  refreshLists(r.quota);
  for (const k of ["srcitem", "srcfind", "srcsearch", "srcexplore"]) invalidate(k);
  log.info("removed from library", target);
}

export const removeMessage = (title: string) => `从书库移除《${title}》？阅读进度和笔记会保留，之后可以重新加入。`;
