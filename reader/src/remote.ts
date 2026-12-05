// Book files read in byte ranges (docs/READER.md §1 "Loading"): the first chunk tells the size; a small file is
// then fetched whole, a large one stays on the server and the parsers read only what they need (an EPUB's central
// directory, the chapter on screen, its images). zip.js, foliate's EPUB/MOBI/CBZ readers only call `size`,
// `name`, `type` and `slice(a, b).arrayBuffer()`, which RemoteFile provides.
import { authHeaders, ReaderError } from "./engine";

const CHUNK = 256 * 1024;
/** Up to this size the rest is fetched in one request right away: fewer round trips than reading on demand. */
const WHOLE = 3 * 1024 * 1024;

export interface FileLike {
  readonly name: string;
  readonly type: string;
  readonly size: number;
  slice(start?: number, end?: number): { arrayBuffer(): Promise<ArrayBuffer>; size: number };
}

export class RemoteFile implements FileLike {
  private chunks = new Map<number, Promise<ArrayBuffer>>();
  requests = 0;
  bytes = 0;

  constructor(
    private url: string,
    private auth: { header: string } | undefined,
    readonly size: number,
    readonly name: string,
    readonly type: string,
    first: ArrayBuffer,
  ) {
    this.chunks.set(0, Promise.resolve(first));
  }

  /** The whole file (FB2 and a few parsers read it at once). */
  arrayBuffer() {
    return this.read(0, this.size);
  }

  async text() {
    return new TextDecoder().decode(await this.arrayBuffer());
  }

  slice(start = 0, end = this.size) {
    const a = Math.max(0, start < 0 ? this.size + start : start);
    const b = Math.min(this.size, end < 0 ? this.size + end : end);
    return { size: Math.max(0, b - a), arrayBuffer: () => this.read(a, b) };
  }

  /** Bytes [a, b): the chunks that cover them, the missing ones fetched in one request. */
  private async read(a: number, b: number): Promise<ArrayBuffer> {
    if (b <= a) return new ArrayBuffer(0);
    const c0 = Math.floor(a / CHUNK);
    const c1 = Math.floor((b - 1) / CHUNK);
    let missing: number[] = [];
    const runs: number[][] = [];
    for (let c = c0; c <= c1; c++) {
      if (this.chunks.has(c)) {
        if (missing.length) runs.push(missing);
        missing = [];
      } else missing.push(c);
    }
    if (missing.length) runs.push(missing);
    for (const run of runs) this.fetchRun(run[0], run[run.length - 1]);
    const parts = await Promise.all(Array.from({ length: c1 - c0 + 1 }, (_, i) => this.chunks.get(c0 + i)!));
    const out = new Uint8Array(b - a);
    let pos = 0;
    for (let i = 0; i < parts.length; i++) {
      const base = (c0 + i) * CHUNK;
      const from = Math.max(a, base) - base;
      const to = Math.min(b, base + parts[i].byteLength) - base;
      out.set(new Uint8Array(parts[i], from, to - from), pos);
      pos += to - from;
    }
    return out.buffer;
  }

  private fetchRun(c0: number, c1: number) {
    const start = c0 * CHUNK;
    const end = Math.min(this.size, (c1 + 1) * CHUNK) - 1;
    const all = fetchRange(this.url, this.auth, start, end).then((r) => {
      this.requests++;
      this.bytes += r.buf.byteLength;
      return r.buf;
    });
    for (let c = c0; c <= c1; c++) {
      const off = (c - c0) * CHUNK;
      const p = all.then((buf) => buf.slice(off, off + CHUNK));
      p.catch(() => this.chunks.delete(c)); // a failed read is tried again by the next read, not remembered
      this.chunks.set(c, p);
    }
  }
}

async function fetchRange(url: string, auth: { header: string } | undefined, start: number, end: number) {
  let res: Response;
  try {
    res = await fetch(url, { headers: { ...authHeaders(auth), Range: `bytes=${start}-${end}` }, credentials: "same-origin" });
  } catch (e) {
    throw new ReaderError("network", `未能读取书籍文件：${(e as Error).message}`);
  }
  if (res.status !== 206 && res.status !== 200) throw new ReaderError("download_failed", `未能读取书籍文件（HTTP ${res.status}）`);
  const total = Number(/\/(\d+)$/.exec(res.headers.get("content-range") ?? "")?.[1] ?? NaN);
  return { status: res.status, total, type: res.headers.get("content-type") ?? "", buf: await res.arrayBuffer() };
}

/**
 * Open a book file over HTTP: one range request for the first chunk; a file up to WHOLE (or a server that answers
 * the whole file) becomes a Blob, a larger one a RemoteFile read on demand.
 */
export async function openRemote(url: string, auth: { header: string } | undefined, name: string): Promise<Blob | RemoteFile> {
  const first = await fetchRange(url, auth, 0, CHUNK - 1);
  if (first.status === 200 || !Number.isFinite(first.total)) return new Blob([first.buf], { type: first.type });
  if (first.total <= CHUNK) return new Blob([first.buf], { type: first.type });
  if (first.total <= WHOLE) {
    const rest = await fetchRange(url, auth, CHUNK, first.total - 1);
    return new Blob([first.buf, rest.buf], { type: first.type });
  }
  return new RemoteFile(url, auth, first.total, name, first.type, first.buf);
}
