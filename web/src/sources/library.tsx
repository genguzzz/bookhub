// "Already on the server" (docs/MULTIUSER.md §4): a source item or find result that matches the store but is not in
// my library offers "Add to library" instead of a download. A successful add is remembered for the page session by
// source item, so every card, row and item page that shows it switches to the in-library state at once, no reload.
import { useSyncExternalStore } from "react";
import { Link, useNavigate } from "react-router";
import type { InStore, SourceItem } from "@shared/api-types";
import { api } from "@/api";
import { Icon } from "@/ui/icons";
import { Button } from "@/ui/kit";
import { toast } from "@/ui/toast";

type InLibrary = SourceItem["inLibrary"];

const added = new Map<string, NonNullable<InLibrary>>();
const subs = new Set<() => void>();
let version = 0;
const subscribe = (l: () => void) => {
  subs.add(l);
  return () => {
    subs.delete(l);
  };
};
const keyOf = (sourceId: string, itemId: string) => `${sourceId}\u0000${itemId}`;

/** The item's library state with this session's adds applied. */
export function useMembership(sourceId: string, itemId: string, inLibrary: InLibrary, inStore: InStore | null) {
  useSyncExternalStore(subscribe, () => version);
  const mine = inLibrary ?? added.get(keyOf(sourceId, itemId)) ?? null;
  return { inLibrary: mine, inStore: mine ? null : inStore };
}

const changed = () => {
  version++;
  subs.forEach((l) => l());
};

/** Adds a store match to my library (a series as a whole), shows the result with an Open action and remembers it for
 * this item. */
export async function addToLibrary(sourceId: string, itemId: string, s: InStore, title: string | undefined, open: (href: string) => void) {
  await api.addToLibrary(s.seriesId ? { seriesId: s.seriesId } : { bookIds: [s.bookId!] });
  const l = { bookId: s.seriesId ? null : s.bookId ?? null, seriesId: s.seriesId ?? null };
  added.set(keyOf(sourceId, itemId), l);
  changed();
  toast("已加入书库", title ?? s.title, { label: "打开", onClick: () => open(libraryHref(l)) });
}

/** "Remove from library" (confirmed by the caller): only the membership goes, progress and notes stay. */
export async function removeFromLibrary(t: { bookId: number } | { seriesId: number }) {
  if ("bookId" in t) await api.removeFromLibrary(t.bookId);
  else await api.removeSeriesFromLibrary(t.seriesId);
  for (const [k, v] of added) if ("bookId" in t ? v.bookId === t.bookId : v.seriesId === t.seriesId) added.delete(k);
  changed();
}

export const libraryHref = (l: NonNullable<InLibrary>) => (l.seriesId ? `/series/${l.seriesId}` : `/books/${l.bookId}`);

/** The add button for a store match; after the add the caller renders the in-library state instead. */
export function AddToLibraryButton({ sourceId, itemId, inStore, title, size, primary = true }: {
  sourceId: string; itemId: string; inStore: InStore; title?: string; size?: "sm" | "lg"; primary?: boolean;
}) {
  const nav = useNavigate();
  return (
    <Button
      kind={primary ? "primary" : undefined}
      size={size}
      icon="plus"
      errorTitle="未能加入书库"
      onClick={(e) => {
        e.preventDefault(); // inside a card link: add, do not open the item
        e.stopPropagation();
        return addToLibrary(sourceId, itemId, inStore, title, nav);
      }}
    >
      加入书库
    </Button>
  );
}

/** One line above find results / editions: in my library (open it) or on the server (add it). */
export function LibraryNotice({ sourceId, itemId, inLibrary, inStore, title }: { sourceId: string; itemId: string; inLibrary: InLibrary; inStore: InStore | null; title?: string }) {
  const m = useMembership(sourceId, itemId, inLibrary, inStore);
  const nav = useNavigate();
  if (m.inLibrary)
    return (
      <div className="notice" style={{ background: "var(--success-soft)", marginBottom: 10 }}>
        <Icon name="check" size="sm" />
        <span style={{ flex: 1 }}>{m.inLibrary.seriesId && !m.inLibrary.bookId ? "这部作品已在书库" : "这本书已在书库"}</span>
        <Link className="btn sm" to={libraryHref(m.inLibrary)}>
          打开
        </Link>
      </div>
    );
  if (!m.inStore) return null;
  return (
    <div className="notice" style={{ background: "var(--primary-soft)", marginBottom: 10 }}>
      <Icon name="server" size="sm" />
      <span style={{ flex: 1 }}>服务器已有{m.inStore.title ? `《${m.inStore.title}》` : "这本书"}，加入书库就能阅读，不用下载</span>
      <Button
        size="sm"
        kind="primary"
        icon="plus"
        errorTitle="未能加入书库"
        onClick={() => addToLibrary(sourceId, itemId, m.inStore!, title, nav)}
      >
        加入书库
      </Button>
    </div>
  );
}
