import { afterEach, describe, expect, it, vi } from "vitest";
import { openRemote, RemoteFile } from "../src/remote";

// a server answering Range requests over `data`, counting requests
function server(data: Uint8Array) {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    const range = (init.headers as Record<string, string>).Range;
    calls.push(range);
    const [a, b] = /bytes=(\d+)-(\d+)/.exec(range)!.slice(1).map(Number);
    const end = Math.min(b, data.length - 1);
    return new Response(data.slice(a, end + 1), { status: 206, headers: { "content-range": `bytes ${a}-${end}/${data.length}`, "content-type": "application/epub+zip" } });
  });
  return calls;
}

const bytes = (n: number) => Uint8Array.from({ length: n }, (_, i) => i % 251);

afterEach(() => vi.unstubAllGlobals());

describe("openRemote", () => {
  it("fetches a small file whole in two requests", async () => {
    const calls = server(bytes(1_000_000));
    const f = await openRemote("/f", undefined, "book.epub");
    expect(f).toBeInstanceOf(Blob);
    expect(f.size).toBe(1_000_000);
    expect(calls.length).toBe(2);
  });

  it("reads a large file in coalesced chunks and caches them", async () => {
    const data = bytes(10_000_000);
    const calls = server(data);
    const f = (await openRemote("/f", undefined, "book.epub")) as RemoteFile;
    expect(f).toBeInstanceOf(RemoteFile);
    expect(f.size).toBe(data.length);
    // the zip end record: one request for the last chunk
    const tail = new Uint8Array(await f.slice(-22).arrayBuffer());
    expect(Array.from(tail)).toEqual(Array.from(data.slice(-22)));
    // a span of three missing chunks: one request
    const n = calls.length;
    const mid = new Uint8Array(await f.slice(1_000_000, 1_700_000).arrayBuffer());
    expect(calls.length).toBe(n + 1);
    expect(mid[0]).toBe(data[1_000_000]);
    expect(mid[mid.length - 1]).toBe(data[1_699_999]);
    // read again: from the cache
    await f.slice(1_100_000, 1_200_000).arrayBuffer();
    await f.slice(0, 100).arrayBuffer();
    expect(calls.length).toBe(n + 1);
  });
});
