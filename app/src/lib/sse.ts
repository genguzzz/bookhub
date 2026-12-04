// Server-Sent Events from GET /api/events: a fetch that streams the body (expo/fetch on device,
// the browser's on web) with the Bearer token, and a reader that turns `data: <json>` blocks into
// ServerEvent objects (`: ping` keeps it warm). Reconnect with Last-Event-ID is the caller's job.
import { Platform } from "react-native";
import type { ServerEvent } from "@shared/api-types";
import { getSettings } from "./settings";

export type Fetch = (url: string, init: RequestInit) => Promise<Response>;
const plainFetch: Fetch = (u, i) => fetch(u, i);
let streamFetchP: Promise<Fetch> | null = null;
export function streamFetch(): Promise<Fetch> {
  if (Platform.OS === "web") return Promise.resolve(plainFetch);
  streamFetchP ??= import("expo/fetch").then((m) => m.fetch as unknown as Fetch);
  return streamFetchP;
}

/** Open the event stream; resolves with the Response whose body `pump` reads. */
export async function openEvents(lastEventId?: string, signal?: AbortSignal): Promise<Response> {
  const { server, token } = getSettings();
  const f = await streamFetch();
  const headers: Record<string, string> = { authorization: `Bearer ${token}`, accept: "text/event-stream" };
  if (lastEventId) headers["last-event-id"] = lastEventId;
  return f(server + "/api/events", { headers, signal });
}

function decodeUtf8(bytes: Uint8Array): string {
  if (typeof TextDecoder !== "undefined") return new TextDecoder().decode(bytes);
  let s = "";
  for (let i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
  try {
    return decodeURIComponent(escape(s));
  } catch {
    return s;
  }
}

/** Read an SSE response body until it ends. Bytes are decoded up to the last newline only, so a multi-byte
 *  character split across chunks is never cut. */
export async function pump(r: Response, onEvent: (ev: ServerEvent, id: string | null) => void, onData: () => void) {
  const reader = r.body!.getReader();
  let buf = "";
  let pending = new Uint8Array(0);
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    onData();
    if (!value?.length) continue;
    const all = new Uint8Array(pending.length + value.length);
    all.set(pending);
    all.set(value, pending.length);
    const nl = all.lastIndexOf(10);
    if (nl < 0) {
      pending = all;
      continue;
    }
    buf += decodeUtf8(all.subarray(0, nl + 1));
    pending = all.slice(nl + 1);
    let i: number;
    while ((i = buf.indexOf("\n\n")) >= 0) {
      const block = buf.slice(0, i);
      buf = buf.slice(i + 2);
      let id: string | null = null;
      for (const line of block.split("\n")) {
        if (line.startsWith("id: ")) id = line.slice(4);
        if (!line.startsWith("data: ")) continue; // ": ping" keeps the connection warm
        let ev: ServerEvent;
        try {
          ev = JSON.parse(line.slice(6));
        } catch {
          continue;
        }
        onEvent(ev, id);
      }
    }
  }
}
