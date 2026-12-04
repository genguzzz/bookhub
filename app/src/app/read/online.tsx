// Online reading of a source chapter before it is downloaded (comic sources with `caps.pages`): the reader's
// comic engine gets the page URLs from GET /api/sources/{id}/items/{item}/chapters/{chapter}/pages.
// No progress is saved for books that are not in a library (docs/READER.md §6).
import { useCallback } from "react";
import { useLocalSearchParams } from "expo-router";
import { DEFAULT_READER_SETTINGS, type ReaderSettings } from "@shared/reader-protocol";
import { ReaderHost, type Prepared } from "@/components/reader/ReaderHost";
import { absUrl, api } from "@/lib/api";
import { mutate } from "@/lib/query";

export default function ReadOnline() {
  const { sourceId, itemId, chapterId, title } = useLocalSearchParams<{ sourceId: string; itemId: string; chapterId: string; title?: string }>();
  const prepare = useCallback(async (): Promise<Prepared> => {
    const [pages, rs] = await Promise.all([api.chapterPages(sourceId, itemId, chapterId), api.readerSettings()]);
    const global: ReaderSettings = { ...DEFAULT_READER_SETTINGS, ...(rs.global ?? {}) };
    mutate("readerSettings", () => global);
    if (!pages.pages.length) throw new Error("这一章没有页面");
    return {
      book: { bookId: null, fileId: null, title: title ?? "", format: "images", engine: "comic", url: null, pages: { pages: pages.pages.map((p) => ({ index: p.index, url: absUrl(p.url) })) }, direction: global.comic.direction, next: null },
      settings: global,
      globalSettings: global,
      override: null,
      annotations: [],
      offline: false,
    };
  }, [sourceId, itemId, chapterId, title]);
  return <ReaderHost bookId={null} title={title ?? ""} prepare={prepare} />;
}
