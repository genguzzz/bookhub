import { useEffect, useState } from "react";
import { ActivityIndicator, Platform, useColorScheme, View } from "react-native";
import { Stack } from "expo-router";
import { StatusBar } from "expo-status-bar";
import * as ScreenOrientation from "expo-screen-orientation";
import { GestureHandlerRootView } from "react-native-gesture-handler";
import { SafeAreaProvider } from "react-native-safe-area-context";
import { FullWindowOverlay } from "react-native-screens";
import { ToastHost, toast } from "@/components/ui";
import { BookMenuHost } from "@/components/BookMenu";
import { loadSettings, useSettings, useSettingsLoaded } from "@/lib/settings";
import { applyTheme, colors, useReaderOpen, type Scheme } from "@/lib/theme";
import { logRunningUpdate, restartToApply, startForegroundChecks, useUpdates } from "@/lib/updates";
import { installGlobalHandlers, logger, pruneLogs } from "@/lib/log";
import { onServerEvent, startEvents, stopEvents } from "@/lib/events";
import { flushPending } from "@/lib/offline";

installGlobalHandlers();
pruneLogs();
logRunningUpdate();
startForegroundChecks();
void loadSettings();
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

  useEffect(() => {
    if (!loaded) return;
    if (token) startEvents();
    else stopEvents(true);
  }, [loaded, token]);

  const authed = !!token;
  return (
    <GestureHandlerRootView style={{ flex: 1 }}>
      <SafeAreaProvider key={treeScheme}>
        <StatusBar style={treeScheme === "dark" ? "light" : "dark"} />
        {loaded ? (
          <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: colors.bg }, animation: "slide_from_right" }}>
            <Stack.Protected guard={authed}>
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
              <Stack.Screen name="libraries" />
            </Stack.Protected>
            <Stack.Protected guard={!authed}>
              <Stack.Screen name="login" options={{ animation: "fade" }} />
            </Stack.Protected>
          </Stack>
        ) : (
          <View style={{ flex: 1, backgroundColor: colors.bg, alignItems: "center", justifyContent: "center" }}>
            <ActivityIndicator color={colors.primary} />
          </View>
        )}
        {loaded && authed ? <BookMenuHost /> : null}
        {loaded ? (Platform.OS === "ios" ? <FullWindowOverlay><ToastHost /></FullWindowOverlay> : <ToastHost />) : null}
      </SafeAreaProvider>
    </GestureHandlerRootView>
  );
}
