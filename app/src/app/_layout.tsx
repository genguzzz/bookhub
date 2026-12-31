import { useEffect, useState } from "react";
import { ActivityIndicator, Appearance, Platform, Text, useColorScheme, View } from "react-native";
import { Stack, router, type Href } from "expo-router";
import { StatusBar } from "expo-status-bar";
import * as ScreenOrientation from "expo-screen-orientation";
import { GestureHandlerRootView } from "react-native-gesture-handler";
import { SafeAreaProvider } from "react-native-safe-area-context";
import { FullWindowOverlay } from "react-native-screens";
import { PillButton, ToastHost, toast } from "@/components/ui";
import { BookMenuHost } from "@/components/BookMenu";
import { FloatingOrb } from "@/components/ai/FloatingOrb";
import { loadSettings, useSettings, useSettingsLoaded } from "@/lib/settings";
import { applyTheme, colors, useReaderOpen, type Scheme } from "@/lib/theme";
import { startSessionTracking } from "@/lib/feedback";
import { logRunningUpdate, restartToApply, startForegroundChecks, useUpdates } from "@/lib/updates";
import { installGlobalHandlers, logger, pruneLogs } from "@/lib/log";
import { onServerEvent, startEvents, stopEvents } from "@/lib/events";
import { flushPending } from "@/lib/bookCache";
import { preinstallReader } from "@/lib/readerBundle";

installGlobalHandlers();
pruneLogs();
logRunningUpdate();
startForegroundChecks();
void loadSettings();
preinstallReader();
// progress read offline goes up as soon as the server is reachable again
onServerEvent((ev) => {
  if (ev.type === "hello") void flushPending();
});

export default function RootLayout() {
  const loaded = useSettingsLoaded();
  const pref = useSettings((s) => s.theme);
  const token = useSettings((s) => s.token);
  const system = useColorScheme();
  const scheme: Scheme = pref === "light" || pref === "dark" ? pref : system === "dark" ? "dark" : "light";
  // Native views (tab bar, screen containers, alerts, keyboard) take the app's choice, not only the system's:
  // without the override a Night choice on a phone in light mode left native backgrounds white.
  useEffect(() => {
    if (Platform.OS !== "web") Appearance.setColorScheme(pref === "system" ? "auto" : pref);
  }, [pref]);
  // Applied before any child renders; the key below remounts the tree on change (navigation state is kept by
  // the container). Frozen while the reader is open, which follows the change itself.
  const readerOpen = useReaderOpen();
  const [treeScheme, setTreeScheme] = useState(scheme);
  if (!readerOpen && treeScheme !== scheme) setTreeScheme(scheme);
  applyTheme(treeScheme);

  // Only the reader rotates (double-page comics, landscape reading); every other screen is laid out for portrait.
  // iPad keeps free rotation everywhere. On web the call does nothing.
  useEffect(() => {
    if (Platform.OS !== "ios" || Platform.isPad) return;
    const p = readerOpen ? ScreenOrientation.unlockAsync() : ScreenOrientation.lockAsync(ScreenOrientation.OrientationLock.PORTRAIT_UP);
    p.catch((e) => logger("orientation").warn(readerOpen ? "unlock failed" : "portrait lock failed", e));
  }, [readerOpen]);

  const { isUpdatePending } = useUpdates();
  useEffect(() => {
    if (isUpdatePending) toast("新版本已就绪", "重启后生效", { label: "立即重启", onPress: () => void restartToApply() });
  }, [isUpdatePending]);

  // Previous run ended abnormally → its log was uploaded; tell the user the id to quote.
  useEffect(() => {
    if (!loaded) return;
    void startSessionTracking().then((r) => {
      if (r) toast("上次异常退出，已自动上传日志", `日志编号 ${r.logId}，反馈问题时会带上`, { label: "反馈问题", onPress: () => router.push(`/feedback?logId=${r.logId}` as Href) });
    });
  }, [loaded]);

  useEffect(() => {
    if (!loaded) return;
    if (token) startEvents();
    else stopEvents(true);
  }, [loaded, token]);

  // No login gate: the app opens on the tabs; signed-out screens point to Me → Account & server (/account).
  return (
    <GestureHandlerRootView style={{ flex: 1 }}>
      <SafeAreaProvider key={treeScheme}>
        <StatusBar style={treeScheme === "dark" ? "light" : "dark"} />
        {loaded ? (
          <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: colors.bg }, animation: "slide_from_right" }}>
            <Stack.Screen name="(tabs)" options={{ animation: "fade" }} />
            <Stack.Screen name="read/[bookId]" options={{ presentation: "fullScreenModal", animation: "fade", gestureEnabled: false, autoHideHomeIndicator: true }} />
            <Stack.Screen name="read/online" options={{ presentation: "fullScreenModal", animation: "fade", gestureEnabled: false, autoHideHomeIndicator: true }} />
            <Stack.Screen name="search" options={{ animation: "fade" }} />
            <Stack.Screen name="book/[id]" />
            <Stack.Screen name="series/[id]" />
            <Stack.Screen name="person/[id]" />
            <Stack.Screen name="library/[id]" />
            <Stack.Screen name="collection/[id]" />
            <Stack.Screen name="source/[sourceId]" />
            <Stack.Screen name="item/[sourceId]/[itemId]" />
            <Stack.Screen name="offline" />
            <Stack.Screen name="annotations" />
            <Stack.Screen name="trash" />
            <Stack.Screen name="shares" />
            <Stack.Screen name="libraries" />
            <Stack.Screen name="account" />
            <Stack.Screen name="storage" />
            <Stack.Screen name="ai" options={Platform.OS === "ios"
              ? { presentation: "formSheet", sheetAllowedDetents: [0.6, 1], sheetInitialDetentIndex: "last", sheetGrabberVisible: true, sheetCornerRadius: 22, sheetExpandsWhenScrolledToEdge: false }
              : { presentation: "modal", animation: "slide_from_bottom" }} />
          </Stack>
        ) : (
          <View style={{ flex: 1, backgroundColor: colors.bg, alignItems: "center", justifyContent: "center" }}>
            <ActivityIndicator color={colors.primary} />
          </View>
        )}
        {/* iOS: one window overlay above the screens. A native modal presented later covers it, which is fine here:
            the only modals (reader, assistant) hide the orb. Not re-created per page: that redrew the orb during
            every navigation transition. */}
        {loaded ? (Platform.OS === "ios" ? <FullWindowOverlay><FloatingOrb /></FullWindowOverlay> : <FloatingOrb />) : null}
        {loaded ? <BookMenuHost /> : null}
        {loaded ? (Platform.OS === "ios" ? <FullWindowOverlay><ToastHost /></FullWindowOverlay> : <ToastHost />) : null}
      </SafeAreaProvider>
    </GestureHandlerRootView>
  );
}

// A render error anywhere below shows this instead of killing the app (expo-router picks up the export).
// The error is logged (lib/log.ts), and "Report a problem" uploads the log with it.
export function ErrorBoundary({ error, retry }: { error: Error; retry: () => Promise<void> }) {
  useEffect(() => {
    logger("crash").error("render error", error);
  }, [error]);
  return (
    <View style={{ flex: 1, alignItems: "center", justifyContent: "center", padding: 32, gap: 14, backgroundColor: colors.bg }}>
      <Text style={{ fontSize: 18, fontWeight: "700", color: colors.text }}>页面出错了</Text>
      <Text style={{ fontSize: 13, color: colors.textSoft, textAlign: "center" }} selectable>{error.message}</Text>
      <View style={{ flexDirection: "row", gap: 10, marginTop: 8 }}>
        <PillButton label="重试" icon="refresh-outline" onPress={() => void retry()} />
        <PillButton variant="soft" label="反馈问题" icon="chatbubble-ellipses-outline" onPress={() => router.push("/feedback" as Href)} />
      </View>
    </View>
  );
}
