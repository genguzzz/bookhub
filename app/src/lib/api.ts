// The shared typed client (shared/api-client.ts) bound to the configured server and token, plus helpers
// for authenticated image sources (covers, pages and source proxies all need the Bearer header).
import { Platform } from "react-native";
import * as Device from "expo-device";
import { createApi } from "@shared/api-client";
import type { CoverRef } from "@shared/api-types";
import { getSettings, setSettings } from "./settings";
import { logger } from "./log";

export { ApiError } from "@shared/api-client";
export type * from "@shared/api-types";

const log = logger("api");

let client: ReturnType<typeof createApi> | null = null;
let clientFor = "";

function current() {
  const s = getSettings();
  if (!client || clientFor !== s.server) {
    clientFor = s.server;
    client = createApi({
      baseUrl: s.server,
      getToken: () => getSettings().token || null,
      onUnauthorized: () => {
        if (!getSettings().token) return;
        log.warn("token rejected, logging out");
        setSettings({ token: "" });
      },
    });
  }
  return client;
}

// Always the client for the current server (a server change in Settings applies at once).
export const api = new Proxy({} as ReturnType<typeof createApi>, {
  get(_t, prop) {
    return current()[prop as keyof ReturnType<typeof createApi>];
  },
});

/** Shown in progress records and the session list: "iPhone 16 Pro · bookhub". */
export const deviceName = `${Platform.OS === "web" ? "网页测试" : Device.modelName ?? "iPhone"} · 书库`;

export function absUrl(path: string): string {
  return /^https?:|^data:|^file:/.test(path) ? path : getSettings().server + path;
}

export function authHeaders(): Record<string, string> {
  const t = getSettings().token;
  return t ? { authorization: `Bearer ${t}` } : {};
}

/** expo-image source for a server path (or an https URL from a source). */
export function imgSource(path: string | null | undefined): { uri: string; headers?: Record<string, string> } | undefined {
  if (!path) return undefined;
  const uri = absUrl(path);
  return uri.startsWith(getSettings().server) ? { uri, headers: authHeaders() } : { uri };
}

export function coverSource(c: CoverRef | null | undefined, w: 160 | 320 | 640 = 320) {
  if (!c) return undefined;
  return imgSource(c.url + (c.url.includes("?") ? "&" : "?") + `w=${w}`);
}
