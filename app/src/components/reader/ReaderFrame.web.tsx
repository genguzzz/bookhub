// Web build (automated testing): the reader bundle in an iframe, same origin through the dev proxy
// (metro.config.js). Host → reader with iframe.contentWindow.postMessage, reader → host with
// window.parent.postMessage (docs/READER.md §2, web column).
import { forwardRef, useEffect, useImperativeHandle, useRef } from "react";
import type { HostToReader, ReaderToHost } from "@shared/reader-protocol";
import { isReaderMessage } from "@shared/reader-protocol";
import { logger } from "@/lib/log";
import type { ReaderFrameHandle, ReaderFrameProps } from "./types";

const log = logger("reader-frame");

export const ReaderFrame = forwardRef<ReaderFrameHandle, ReaderFrameProps>(function ReaderFrame({ uri, background, onMessage, onLoadError }, ref) {
  const frame = useRef<HTMLIFrameElement>(null);
  const origin = new URL(uri, location.href).origin;
  const cb = useRef({ onMessage, onLoadError });
  useEffect(() => {
    cb.current = { onMessage, onLoadError };
  });
  useImperativeHandle(ref, () => ({
    post: (msg: HostToReader) => frame.current?.contentWindow?.postMessage(msg, origin),
    reload: () => frame.current?.contentWindow?.location.reload(),
  }), [origin]);
  useEffect(() => {
    const on = (e: MessageEvent) => {
      if (e.source !== frame.current?.contentWindow) return;
      let data: unknown = e.data;
      if (typeof data === "string") {
        try {
          data = JSON.parse(data);
        } catch {
          log.warn("non-JSON message from reader");
          return;
        }
      }
      if (isReaderMessage(data)) cb.current.onMessage(data as ReaderToHost);
      else log.warn("unknown message from reader", data);
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, []);
  useEffect(() => {
    // An iframe has no load-error event for HTTP errors; check the page answers before showing it.
    let gone = false;
    fetch(uri, { method: "HEAD", credentials: "include" })
      .then((r) => {
        if (!gone && !r.ok) cb.current.onLoadError(`阅读器页面返回 ${r.status}`);
      })
      .catch((e: unknown) => {
        if (!gone) cb.current.onLoadError(e instanceof Error ? e.message : "未能打开阅读器");
      });
    return () => {
      gone = true;
    };
  }, [uri]);
  return (
    <iframe
      ref={frame}
      src={uri}
      title="阅读器"
      allow="fullscreen; screen-wake-lock; clipboard-write"
      style={{ border: 0, width: "100%", height: "100%", flex: 1, background, display: "block" }}
    />
  );
});
