// The chapter of an online comic last opened in this browser (source item → chapter id), for "Continue reading" on the item
// page; online chapters are not library books, so the server keeps no progress for them (docs/READER.md §6).
const KEY = "bookhub.readMarks";

type Marks = Record<string, { chapterId: string; at: string }>;
const read = (): Marks => {
  try {
    return JSON.parse(localStorage.getItem(KEY) ?? "{}") as Marks;
  } catch {
    return {};
  }
};
const keyOf = (sourceId: string, itemId: string) => `${sourceId}\u0000${itemId}`;

export function markChapter(sourceId: string, itemId: string, chapterId: string) {
  const m = read();
  m[keyOf(sourceId, itemId)] = { chapterId, at: new Date().toISOString() };
  try {
    localStorage.setItem(KEY, JSON.stringify(m));
  } catch {
    /* storage full or off: "Continue reading" falls back to "Start reading" */
  }
}

export function lastChapter(sourceId: string, itemId: string): string | null {
  return read()[keyOf(sourceId, itemId)]?.chapterId ?? null;
}
