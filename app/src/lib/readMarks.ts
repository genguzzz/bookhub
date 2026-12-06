// The chapter of an online comic last opened on this phone (source item → chapter id), for "Continue reading" on the item page.
// Online chapters are not library books, so the server keeps no progress for them (docs/READER.md §6). One small
// JSON file next to the book cache; localStorage on web.
import { useSyncExternalStore } from "react";
import { Platform } from "react-native";
import { File, Paths } from "expo-file-system";
import { logger } from "./log";

const log = logger("read-marks");
const web = Platform.OS === "web";
const file = web ? null : new File(Paths.document, "bookhub-read-marks.json");
const KEY = "bookhub.readMarks";

let marks: Record<string, { chapterId: string; at: string }> = load();
const listeners = new Set<() => void>();

function load(): typeof marks {
  try {
    const raw = web ? globalThis.localStorage?.getItem(KEY) : file?.exists ? file.textSync() : null;
    return raw ? (JSON.parse(raw) as typeof marks) : {};
  } catch (e) {
    log.warn("read marks unreadable, starting empty", e);
    return {};
  }
}

const keyOf = (sourceId: string, itemId: string) => `${sourceId}\u0000${itemId}`;

export function markChapter(sourceId: string, itemId: string, chapterId: string) {
  marks = { ...marks, [keyOf(sourceId, itemId)]: { chapterId, at: new Date().toISOString() } };
  try {
    const s = JSON.stringify(marks);
    if (web) globalThis.localStorage?.setItem(KEY, s);
    else file?.write(s);
  } catch (e) {
    log.warn("read mark not saved", e);
  }
  listeners.forEach((l) => l());
}

/** The chapter id last opened for this item, or null. */
export function useLastChapter(sourceId: string, itemId: string): string | null {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => marks[keyOf(sourceId, itemId)]?.chapterId ?? null,
  );
}
