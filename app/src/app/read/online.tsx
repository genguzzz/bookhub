// Online reading of a source chapter before it is downloaded (comic sources with `caps.pages`): the reader's
// comic engine gets the page URLs from GET /api/sources/{id}/items/{item}/chapters/{chapter}/pages.
// No progress is saved for books that are not in a library (docs/READER.md §6). On the phone the first pages are
// fetched before the reader opens and the rest of the chapter in the background (lib/bookCache.ts cachePages),
// so turning pages and reopening the chapter read from the phone.
import { useCallback } from "react";
import { useLocalSearchParams } from "expo-router";
import { DEFAULT_READER_SETTINGS, type ReaderSettings } from "@shared/reader-protocol";
import { ReaderHost, type Prepared } from "@/components/reader/ReaderHost";
import { absUrl, api } from "@/lib/api";
import { mutate } from "@/lib/query";
import { cachePages } from "@/lib/bookCache";
import { markChapter } from "@/lib/readMarks";

/** Short stable key for a chapter's page set (pages/<key>/). */
function chapterKey(...parts: string[]) {
  let h = 0x811c9dc5;
  for (const c of parts.join("\u0000")) h = Math.imul(h ^ c.charCodeAt(0), 0x01000193) >>> 0;
  return `s${h.toString(16)}`;
}

export default function ReadOnline() {
  const { sourceId, itemId, chapterId, title } = useLocalSearchParams<{ sourceId: string; itemId: string; chapterId: string; title?: string }>();
  const prepare = useCallback(async (): Promise<Prepared> => {
    markChapter(sourceId, itemId, chapterId); // "Continue reading" on the item page
    const [pages, rs] = await Promise.all([api.chapterPages(sourceId, itemId, chapterId), api.readerSettings()]);
    const global: ReaderSettings = { ...DEFAULT_READER_SETTINGS, ...(rs.global ?? {}) };
    mutate("readerSettings", () => global);
    if (!pages.pages.length) throw new Error("这一章没有页面");
    const list = await cachePages(chapterKey(sourceId, itemId, chapterId), pages.pages.map((p) => ({ index: p.index, url: absUrl(p.url) })));
    return {
      book: { bookId: null, fileId: null, title: title ?? "", format: "images", engine: "comic", url: null, pages: { pages: list }, direction: global.comic.direction, next: null },
      settings: global,
      globalSettings: global,
      override: null,
      annotations: [],
      local: false,
    };
  }, [sourceId, itemId, chapterId, title]);
  return <ReaderHost bookId={null} title={title ?? ""} prepare={prepare} />;
}
