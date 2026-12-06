// The assistant orb, styled and moving like mediahub's: centred above the tab bar on the tab screens, a little
// smaller in the bottom-right corner elsewhere, springing between the two; hidden in the reader and the sheet
// itself, and while signed out. Tap opens the assistant sheet (app/ai.tsx) with the page as context (a book /
// series / person / source item / library / collection); press and hold starts a new conversation. The ring
// spins faster and a dot circles it while an answer is being written; a dot shows when one finished unseen.
// No hold-to-talk: this build has no speech recognition.
import { useEffect, useRef, useState } from "react";
import { Animated, Easing, Platform, Pressable, View } from "react-native";
import { router, usePathname, type Href } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import * as Haptics from "expo-haptics";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Orb } from "@/components/ai/Orb";
import { initAi, newChat, setContext, useAiSelect } from "@/lib/ai";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";

const SIZE = 54;
const TAB_ROUTES = new Set(["/", "/library", "/discover", "/tasks", "/me"]);
const HIDDEN = [/^\/ai/, /^\/read/, /^\/account/, /^\/feedback/];
const native = Platform.OS !== "web";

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

  // One absolute anchor near the bottom; the orb moves by translateY (spring) between "above the tab bar"
  // and "near the bottom" as the tab bar comes and goes. On web the tab bar is at the top.
  const base = insets.bottom + 18;
  const lift = onTab && native ? 49 - 4 : 0; // tab bar ≈ 49 pt
  const [y] = useState(() => new Animated.Value(-lift));
  const [show] = useState(() => new Animated.Value(hidden ? 0 : 1));
  useEffect(() => {
    Animated.spring(y, { toValue: -lift, useNativeDriver: native, damping: 18, stiffness: 180, mass: 0.9 }).start();
  }, [lift, y]);
  useEffect(() => {
    Animated.timing(show, { toValue: hidden ? 0 : 1, duration: hidden ? 160 : 240, easing: Easing.out(Easing.cubic), useNativeDriver: native }).start();
  }, [hidden, show]);

  // press feedback: shrink while held, spring back with a little overshoot
  const [scale] = useState(() => new Animated.Value(1));
  const press = (to: number) => Animated.spring(scale, { toValue: to, useNativeDriver: native, damping: 9, stiffness: 260 }).start();
  const held = useRef(false);

  const open = (fresh: boolean) => {
    if (fresh) newChat();
    const c = contextOf(pathname);
    if (c) setContext(c);
    router.push("/ai" as Href);
  };

  const showScale = show.interpolate({ inputRange: [0, 1], outputRange: [0.6, 1] });
  return (
    <Animated.View
      pointerEvents={hidden ? "none" : "box-none"}
      style={{ position: "absolute", left: 0, right: 0, bottom: base, alignItems: onTab ? "center" : "flex-end", paddingRight: onTab ? 0 : 14, zIndex: 41, opacity: show,
        transform: [{ translateY: y }, { scale: onTab ? showScale : Animated.multiply(showScale, 0.86) }] }}
    >
      <Pressable
        testID="ai-orb"
        accessibilityRole="button"
        accessibilityLabel="书库助手：点按打开，长按开始新对话"
        delayLongPress={450}
        onPressIn={() => {
          held.current = false;
          press(0.92);
        }}
        onPressOut={() => press(1)}
        onLongPress={() => {
          held.current = true;
          if (native) void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium);
          open(true);
        }}
        onPress={() => {
          if (!held.current) open(false);
        }}
        style={{ width: SIZE, height: SIZE, alignItems: "center", justifyContent: "center" }}
      >
        <Animated.View style={{ transform: [{ scale }] }}>
          <Orb size={SIZE} ring={3} aura period={running ? 1800 : 6000} glow={0.4}>
            <Ionicons name="sparkles" size={22} color="#f4ffe0" style={{ textShadowColor: "rgba(188,255,47,0.55)", textShadowRadius: 6, textShadowOffset: { width: 0, height: 0 } }} />
          </Orb>
        </Animated.View>
        {running ? <Satellite /> : null}
        {unread && !running ? <View pointerEvents="none" style={{ position: "absolute", top: 2, right: 2, width: 11, height: 11, borderRadius: 6, backgroundColor: colors.danger, borderWidth: 2, borderColor: colors.bg }} /> : null}
      </Pressable>
    </Animated.View>
  );
}

/** A dot circling the orb while an answer is being written. */
function Satellite() {
  const [spin] = useState(() => new Animated.Value(0));
  useEffect(() => {
    const l = Animated.loop(Animated.timing(spin, { toValue: 1, duration: 1600, easing: Easing.linear, useNativeDriver: native }));
    l.start();
    return () => l.stop();
  }, [spin]);
  const rotate = spin.interpolate({ inputRange: [0, 1], outputRange: ["0deg", "360deg"] });
  return (
    <Animated.View pointerEvents="none" style={{ position: "absolute", width: SIZE + 10, height: SIZE + 10, transform: [{ rotate }] }}>
      <View style={{ position: "absolute", top: -1, left: (SIZE + 10) / 2 - 4, width: 8, height: 8, borderRadius: 4, backgroundColor: colors.primary, shadowColor: colors.primary, shadowOpacity: 0.9, shadowRadius: 6, shadowOffset: { width: 0, height: 0 } }} />
    </Animated.View>
  );
}
