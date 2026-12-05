// The assistant orb: floats in the bottom-right corner — above the tab bar on the tab screens, near the bottom
// elsewhere — on every screen but the reader and the sheet itself, while signed in. Tap opens the assistant sheet
// (app/ai.tsx); a book / series / person / source item / library / collection page becomes its context. It
// circles while an answer is being written and shows a dot when one finished unseen. Tap only: this build has no
// speech recognition.
import { useEffect, useState } from "react";
import { Animated, Easing, Platform, View } from "react-native";
import { router, usePathname, type Href } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { LinearGradient } from "expo-linear-gradient";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { initAi, setContext, useAiSelect } from "@/lib/ai";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";
import { Press, TAB_BAR_SPACE } from "@/components/ui";

const SIZE = 52;
const TAB_ROUTES = new Set(["/", "/library", "/discover", "/tasks", "/me"]);
const HIDDEN = [/^\/ai/, /^\/read/, /^\/account/, /^\/feedback/];

/** The page the orb was tapped on, as context the assistant can look up with its tools. */
export function contextOf(pathname: string): string | null {
  let m: RegExpExecArray | null;
  if ((m = /^\/book\/(\d+)/.exec(pathname))) return `书详情页（book ${m[1]}）`;
  if ((m = /^\/series\/(\d+)/.exec(pathname))) return `系列页（series ${m[1]}）`;
  if ((m = /^\/person\/(\d+)/.exec(pathname))) return `作者页（person ${m[1]}）`;
  if ((m = /^\/item\/([^/]+)\/([^/]+)/.exec(pathname))) return `在线条目页（source ${decodeURIComponent(m[1])}, item ${decodeURIComponent(m[2])}）`;
  if ((m = /^\/library\/(\d+)/.exec(pathname))) return `书库页（library ${m[1]}）`;
  if ((m = /^\/collection\/(\d+)/.exec(pathname))) return `书单页（collection ${m[1]}）`;
  if ((m = /^\/source\/([^/]+)/.exec(pathname))) return `在线来源页（source ${decodeURIComponent(m[1])}）`;
  return null;
}

export function FloatingOrb() {
  const token = useSettings((s) => s.token);
  useEffect(() => {
    if (token) void initAi();
  }, [token]);
  return token ? <Orbit /> : null;
}

function Orbit() {
  const pathname = usePathname();
  const insets = useSafeAreaInsets();
  const running = useAiSelect((a) => a.running);
  const unread = useAiSelect((a) => a.unread);
  const hidden = HIDDEN.some((r) => r.test(pathname));
  const onTab = TAB_ROUTES.has(pathname);
  // tab screens: above the system tab bar (on web the tab bar is at the top); other screens: near the bottom
  const bottom = onTab && Platform.OS !== "web" ? TAB_BAR_SPACE - 18 : insets.bottom + 18;

  const [show] = useState(() => new Animated.Value(hidden ? 0 : 1));
  useEffect(() => {
    Animated.timing(show, { toValue: hidden ? 0 : 1, duration: hidden ? 140 : 220, easing: Easing.out(Easing.cubic), useNativeDriver: Platform.OS !== "web" }).start();
  }, [hidden, show]);
  const [spin] = useState(() => new Animated.Value(0));
  useEffect(() => {
    if (!running) return;
    spin.setValue(0);
    const l = Animated.loop(Animated.timing(spin, { toValue: 1, duration: 1400, easing: Easing.linear, useNativeDriver: Platform.OS !== "web" }));
    l.start();
    return () => l.stop();
  }, [running, spin]);

  const open = () => {
    const c = contextOf(pathname);
    if (c) setContext(c);
    router.push("/ai" as Href);
  };

  return (
    <Animated.View
      pointerEvents={hidden ? "none" : "box-none"}
      style={{ position: "absolute", right: 16, bottom, zIndex: 40, opacity: show, transform: [{ scale: show.interpolate({ inputRange: [0, 1], outputRange: [0.6, 1] }) }] }}
    >
      <Press label="书库助手" onPress={open} scale={0.9} style={{ width: SIZE, height: SIZE }}>
        <View testID="ai-orb" style={{ width: SIZE, height: SIZE, borderRadius: SIZE / 2, shadowColor: colors.primary, shadowOpacity: 0.35, shadowRadius: 10, shadowOffset: { width: 0, height: 4 }, elevation: 6 }}>
          <LinearGradient colors={["#FFB347", colors.primary, "#E85D04"]} start={{ x: 0.15, y: 0.1 }} end={{ x: 0.9, y: 0.95 }} style={{ width: SIZE, height: SIZE, borderRadius: SIZE / 2, alignItems: "center", justifyContent: "center" }}>
            <Ionicons name="sparkles" size={22} color="#fff" />
          </LinearGradient>
        </View>
        {running ? (
          <Animated.View pointerEvents="none" style={{ position: "absolute", left: -5, top: -5, width: SIZE + 10, height: SIZE + 10, transform: [{ rotate: spin.interpolate({ inputRange: [0, 1], outputRange: ["0deg", "360deg"] }) }] }}>
            <View style={{ position: "absolute", top: 0, left: (SIZE + 10) / 2 - 4, width: 8, height: 8, borderRadius: 4, backgroundColor: colors.primary, borderWidth: 1.5, borderColor: colors.bg }} />
          </Animated.View>
        ) : null}
        {unread && !running ? <View pointerEvents="none" style={{ position: "absolute", top: 1, right: 1, width: 12, height: 12, borderRadius: 6, backgroundColor: colors.danger, borderWidth: 2, borderColor: colors.bg }} /> : null}
      </Press>
    </Animated.View>
  );
}
