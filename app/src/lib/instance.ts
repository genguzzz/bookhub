// Per-instance default server baked in at build time (app.config.ts `extra.server`, from APP_SERVER).
// On web (automated testing) the Metro dev server proxies /api and /reader to the bookhub server
// (metro.config.js), so the page's own origin is the default.
import { Platform } from "react-native";
import Constants from "expo-constants";

const extra = (Constants.expoConfig?.extra ?? {}) as { server?: string };
const webOrigin = Platform.OS === "web" && typeof location !== "undefined" ? location.origin : "";
export const DEFAULT_SERVER: string = webOrigin || extra.server || "https://books.example.com";
