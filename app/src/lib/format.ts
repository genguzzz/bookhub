// Display formatting (sizes, times, percentages, people) in plain Chinese.
import type { BookSummary, PersonRef, Task } from "./api";

export function size(n: number | null | undefined): string {
  if (n === null || n === undefined) return "—";
  if (n < 1024) return `${n} B`;
  const u = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(1)} ${u[i]}`;
}

export const speed = (n: number | null | undefined) => (n ? `${size(n)}/s` : "");

export function pct(p: number | null | undefined): string {
  if (p === null || p === undefined) return "";
  return `${Math.round(Math.max(0, Math.min(1, p)) * 100)}%`;
}

export function ago(iso: string | null | undefined): string {
  if (!iso) return "—";
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return iso;
  const s = Math.round((Date.now() - t) / 1000);
  if (s < 60) return "刚刚";
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`;
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`;
  if (s < 86400 * 30) return `${Math.floor(s / 86400)} 天前`;
  return date(iso);
}

/** Clock time of a message (ms); the day is added when it is not today (or when asked for). */
export function clockStamp(ts: number, withDate = false): string {
  const d = new Date(ts);
  const hm = `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  return withDate || d.toDateString() !== new Date().toDateString() ? `${d.getMonth() + 1}-${d.getDate()} ${hm}` : hm;
}

export function date(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

export const authors = (a: PersonRef[] | string[] | undefined) =>
  (a ?? []).map((x) => (typeof x === "string" ? x : x.name)).join("、");

export const ROLE_LABEL: Record<string, string> = { author: "作者", translator: "译者", illustrator: "绘者", editor: "编者" };

export function bookLine(b: BookSummary): string {
  const parts: string[] = [];
  if (b.authors.length) parts.push(authors(b.authors));
  if (b.series) parts.push(b.series.index !== null ? `${b.series.name} · 第 ${b.series.index} 卷` : b.series.name);
  return parts.join(" · ");
}

export function progressText(b: BookSummary): string | null {
  if (!b.progress) return null;
  if (b.progress.finished) return "已读完";
  return `已读 ${pct(b.progress.percentage)}`;
}

const UNIT: Record<string, string> = { pages: "页", files: "个文件", chapters: "章" };

export function taskProgress(t: Task): string {
  const p = t.progress;
  if (t.message) return t.message;
  if (!p) return "";
  if (p.unit === "bytes") return p.total ? `${size(p.done)} / ${size(p.total)}` : size(p.done);
  return p.total ? `${p.done} / ${p.total} ${UNIT[p.unit]}` : `${p.done} ${UNIT[p.unit]}`;
}

export const taskFraction = (t: Task) => (t.progress?.total ? t.progress.done / t.progress.total : null);

export const STATUS_LABEL: Record<Task["status"], string> = { queued: "排队中", running: "进行中", done: "已完成", failed: "失败", canceled: "已取消" };
export const KIND_LABEL: Record<Task["kind"], string> = { download: "下载", scan: "扫描", metadata: "元数据", import: "入库", update_check: "检查更新" };
