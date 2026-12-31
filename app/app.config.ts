import type { ExpoConfig } from "expo/config";

import pkg from "./package.json";

// CI sets BUILD_NUMBER as the build number.
const build = process.env.BUILD_NUMBER || "0";

// Per-instance values come from the environment (never commit real ones): bundle id and server.
const bundleId = process.env.APP_BUNDLE_ID || "com.example.bookhub";
const server = (process.env.APP_SERVER || "https://books.example.com").replace(/\/+$/, "");

// OTA updates only reach binaries with the same runtime version. Bump this whenever native code
// changes (new/upgraded native module, plugin, permission, Expo SDK) and cut a new IPA.
// 1: first build — capability pack so the reader and later features ship by OTA: WebView (reader),
//    brightness, keep-awake, speech (TTS module only: the audio background mode is declared when read-aloud ships,
//    with a runtime bump, since App Review rejects it without audio playback), haptics, image, secure-store, file-system, document picker,
//    sharing, sqlite, notifications, blur/glass/gradient, symbols, screen orientation, network, crypto.
// 5: speech recognition (talking to the assistant).
export const RUNTIME_VERSION = "5";

const config: ExpoConfig = {
  name: "书库",
  slug: "bookhub",
  scheme: "bookhub",
  version: pkg.version,
  runtimeVersion: RUNTIME_VERSION,
  updates: {
    url: `${server}/updates/manifest`, // served by the bookhub server (server/internal/updates); publish with scripts/ota.sh
    checkAutomatically: "ON_LOAD",
    fallbackToCacheTimeout: 0,
  },
  orientation: "default", // the reader may rotate (double-page comics); app/_layout locks other screens to portrait on iPhone
  icon: "./assets/icon.png",
  userInterfaceStyle: "automatic",
  backgroundColor: "#0B0B0D",
  ios: {
    bundleIdentifier: bundleId,
    buildNumber: build,
    supportsTablet: true,
    infoPlist: {
      ITSAppUsesNonExemptEncryption: false,
      CFBundleDisplayName: "书库",
    },
  },
  android: { package: bundleId, versionCode: Number(build) || 1 },
  web: { favicon: "./assets/favicon.png" },
  extra: { server },
  plugins: [
    "expo-router",
    "expo-updates",
    "expo-secure-store",
    ["expo-notifications", { enableRemoteNotifications: false }],
    "expo-web-browser",
    "expo-screen-orientation",
    "expo-sqlite",
    "expo-document-picker",
    ["expo-speech-recognition", { speechRecognitionPermission: "书库用语音识别把你对助手说的话转成文字。", microphonePermission: "书库需要麦克风来听你对助手说的话。" }],
    // View Transitions (page-curl / slide page turns in the reader WebView) need iOS 18.
    ["expo-build-properties", { ios: { deploymentTarget: "18.0" } }],
  ],
  experiments: { typedRoutes: true },
};

export default config;
