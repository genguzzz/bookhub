// App settings, one JSON blob in the keychain (the token is a secret); localStorage on web.
import { useSyncExternalStore } from "react";
import { Platform } from "react-native";
import * as SecureStore from "expo-secure-store";
import { DEFAULT_SERVER } from "./instance";
import { logger } from "./log";

const log = logger("settings");
const KEY = "bookhub.settings";

export interface Settings {
  server: string; // no trailing slash
  token: string; // session token from /api/auth/login
  userName: string;
  userRole: "admin" | "user" | "";
  theme: "system" | "light" | "dark";
  layout: "grid" | "list"; // book lists
  discoverLayout: "shelf" | "grid"; // Discover: cover shelves per list, or one list as a two-column feed
}

const store = Platform.OS === "web"
  ? { get: async (k: string) => globalThis.localStorage?.getItem(k) ?? null, set: async (k: string, v: string) => globalThis.localStorage?.setItem(k, v) }
  : { get: (k: string) => SecureStore.getItemAsync(k), set: (k: string, v: string) => SecureStore.setItemAsync(k, v) };

let state: Settings = { server: DEFAULT_SERVER, token: "", userName: "", userRole: "", theme: "system", layout: "grid", discoverLayout: "shelf" };
let loaded = false;
const listeners = new Set<() => void>();

export const getSettings = () => state;

export async function loadSettings() {
  try {
    const raw = await store.get(KEY);
    if (raw) state = { ...state, ...(JSON.parse(raw) as Partial<Settings>) };
  } catch (e) {
    log.warn("load failed", e);
  }
  loaded = true;
  listeners.forEach((l) => l());
}

export function setSettings(patch: Partial<Settings>) {
  state = { ...state, ...patch };
  if (patch.server !== undefined) state.server = state.server.trim().replace(/\/+$/, "");
  listeners.forEach((l) => l());
  void store.set(KEY, JSON.stringify(state)).catch((e) => log.warn("save failed", e));
}

const subscribe = (l: () => void) => { listeners.add(l); return () => listeners.delete(l); };
export const useSettings = <T,>(pick: (s: Settings) => T): T => useSyncExternalStore(subscribe, () => pick(state));
export const useSettingsLoaded = () => useSyncExternalStore(subscribe, () => loaded);
