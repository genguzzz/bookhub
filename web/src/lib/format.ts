// Display formatting, Chinese.
export function bytes(n: number | null | undefined): string {
  if (n === null || n === undefined) return "";
  if (n < 1024) return `${n} B`;
  const u = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 1 : 0)} ${u[i]}`;
}

export function ago(t: string | null | undefined): string {
  if (!t) return "";
  const d = (Date.now() - new Date(t).getTime()) / 1000;
  if (d < 60) return "刚刚";
  if (d < 3600) return `${Math.floor(d / 60)} 分钟前`;
  if (d < 86400) return `${Math.floor(d / 3600)} 小时前`;
  if (d < 86400 * 30) return `${Math.floor(d / 86400)} 天前`;
  return new Date(t).toLocaleDateString("zh-CN");
}

export function date(t: string | null | undefined): string {
  return t ? new Date(t).toLocaleString("zh-CN", { hour12: false }) : "";
}

export function pct(f: number | null | undefined): string {
  if (f === null || f === undefined) return "";
  return `${Math.round(f * 100)}%`;
}

export function authors(list: { name: string }[] | undefined): string {
  return (list ?? []).map((a) => a.name).join("、");
}

export function seriesIndex(i: number | null | undefined): string {
  if (i === null || i === undefined) return "";
  return Number.isInteger(i) ? `第 ${i} 卷` : `第 ${i} 卷`;
}

/** A stable gradient for books without a cover. */
export function hue(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return h;
}
