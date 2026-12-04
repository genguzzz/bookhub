// Host channel (docs/READER.md §2): app WebView (window.ReactNativeWebView) or parent window (web iframe).
import { isHostMessage, PROTOCOL_VERSION, type HostToReader, type ReaderToHost } from "@shared/reader-protocol";

type Outgoing = ReaderToHost extends infer M ? (M extends { v: number } ? Omit<M, "v"> : never) : never;

declare global {
  interface Window {
    ReactNativeWebView?: { postMessage(data: string): void };
  }
}

export const inApp = () => typeof window.ReactNativeWebView !== "undefined";

export function send(msg: Outgoing) {
  const full = { v: PROTOCOL_VERSION, ...msg } as ReaderToHost;
  if (window.ReactNativeWebView) window.ReactNativeWebView.postMessage(JSON.stringify(full));
  else if (window.parent !== window) window.parent.postMessage(full, location.origin);
  else console.info("[reader → host]", full);
}

export function onHostMessage(handler: (msg: HostToReader) => void) {
  const listener = (e: Event) => {
    const data = (e as MessageEvent).data;
    let msg: unknown = data;
    if (typeof data === "string") {
      try {
        msg = JSON.parse(data);
      } catch {
        return;
      }
    }
    if (!isHostMessage(msg)) return;
    handler(msg as HostToReader);
  };
  // react-native-webview dispatches on document (Android) or window (iOS); the web host on window.
  window.addEventListener("message", listener);
  document.addEventListener("message", listener as EventListener);
  return () => {
    window.removeEventListener("message", listener);
    document.removeEventListener("message", listener as EventListener);
  };
}
