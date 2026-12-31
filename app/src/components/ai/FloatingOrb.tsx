// The assistant orb, styled and moving like mediahub's: centred above the tab bar on the tab screens, a little
// smaller in the bottom-right corner elsewhere, springing between the two; hidden in the reader and the sheet
// itself, and while signed out. Tap opens the assistant sheet (app/ai.tsx) with the page as context (a book /
// series / person / source item / library / collection); press and hold talks — a capsule with a live waveform shows
// above it, slide up to cancel, slide left for a new conversation, let go to send. The ring
// spins faster and a dot circles it while an answer is being written; a dot shows when one finished unseen.
// Builds without speech recognition (before runtime 5): press and hold starts a new conversation instead.
import { useEffect, useState } from "react";
import { Animated, Easing, Platform, Pressable, Text, View } from "react-native";
import { router, usePathname, type Href } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Orb } from "@/components/ai/Orb";
import { orbExit, useOrbMotion } from "@/components/ai/orbMotion";
import { ORB_LIME, tnum } from "@/components/ai/look";
import { VoiceWave } from "@/components/ai/VoiceWave";
import { toast } from "@/components/ui";
import { initAi, newChat, sendSpoken, setContext, useAiSelect } from "@/lib/ai";
import { has, haptic } from "@/lib/device";
import { useHoldToTalk } from "@/lib/voice";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";

const SIZE = 54;
const NEW_DX = 96; // centre of the new-chat bubble, left of the orb's centre
const ON_DARK = "#c9ccd1"; // text on the capsule, which is dark in both themes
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

  // enter / exit / move: components/ai/orbMotion.ts (shared with mediahub and OKX Helper). On web the tab bar is at the top.
  const wrap = useOrbMotion({ hidden, docked: onTab && native, size: SIZE, bottom: insets.bottom + 18 });

  const talk = useHoldToTalk({
    newChat: true,
    onTap: () => open(false),
    onText: (text, fresh) => {
      open(!!fresh); // released on the new-chat bubble: a fresh conversation
      void sendSpoken(text);
    },
    onError: (msg) => toast("语音没有发出", msg, undefined, true),
  });
  const canTalk = has("speech");
  const rec = talk.phase === "rec";
  const busy = talk.phase === "busy";

  const open = (fresh: boolean) => {
    orbExit(); // shrink away while the sheet rises, instead of vanishing when the route changes
    if (fresh) newChat();
    const c = contextOf(pathname);
    if (c) setContext(c);
    router.push("/ai" as Href);
  };

  // press feedback: shrink while held, spring back with a little overshoot; follows the voice level while listening
  const [scale] = useState(() => new Animated.Value(1));
  const press = (to: number) => Animated.spring(scale, { toValue: to, useNativeDriver: native, damping: 9, stiffness: 260 }).start();
  const target = rec ? 1.22 + talk.level * 0.18 : talk.phase === "arming" ? 0.92 : 1;
  useEffect(() => {
    if (rec) Animated.timing(scale, { toValue: target, duration: 80, useNativeDriver: native }).start();
    else Animated.spring(scale, { toValue: target, useNativeDriver: native, damping: 9, stiffness: 260 }).start();
  }, [rec, target, scale]);

  const [ripple] = useState(() => new Animated.Value(0));
  useEffect(() => {
    if (!rec) return;
    ripple.setValue(0);
    const l = Animated.loop(Animated.timing(ripple, { toValue: 1, duration: 1600, easing: Easing.out(Easing.quad), useNativeDriver: native }));
    l.start();
    return () => l.stop();
  }, [rec, ripple]);

  const orb = (
    <>
      {rec
        ? [Animated.modulo(ripple, 1), Animated.modulo(Animated.add(ripple, 0.5), 1)].map((p, i) => (
            <Animated.View key={i} pointerEvents="none" style={{ position: "absolute", width: SIZE, height: SIZE, borderRadius: SIZE, borderWidth: 2, borderColor: talk.cancelZone ? "rgba(202,63,100,0.6)" : "rgba(188,255,47,0.55)",
              opacity: p.interpolate({ inputRange: [0, 1], outputRange: [0.9, 0] }),
              transform: [{ scale: p.interpolate({ inputRange: [0, 1], outputRange: [1, 2.1] }) }] }} />
          ))
        : null}
      <Animated.View style={{ transform: [{ scale }] }}>
        <Orb size={SIZE} ring={3} aura period={rec ? 1400 : running || busy ? 1800 : 6000} glow={rec ? 0.55 + talk.level * 0.45 : 0.4} danger={talk.cancelZone}>
          <Ionicons name={rec ? "mic" : "sparkles"} size={22} color="#f4ffe0" style={{ textShadowColor: "rgba(188,255,47,0.55)", textShadowRadius: 6, textShadowOffset: { width: 0, height: 0 } }} />
        </Orb>
      </Animated.View>
      {rec ? <NewChatBubble on={talk.newZone} /> : null}
      {running ? <Satellite /> : null}
      {unread && !running ? <View pointerEvents="none" style={{ position: "absolute", top: 2, right: 2, width: 11, height: 11, borderRadius: 6, backgroundColor: colors.danger, borderWidth: 2, borderColor: colors.bg }} /> : null}
    </>
  );
  const hit = { width: SIZE, height: SIZE, alignItems: "center", justifyContent: "center" } as const;

  return (
    <>
      {rec || busy ? <Capsule talk={talk} bottom={insets.bottom + 18 + (onTab ? 45 : 0) + SIZE + 40} /> : null}
      <Animated.View pointerEvents={hidden ? "none" : "box-none"} style={wrap}>
        {canTalk ? (
          <View {...talk.handlers} testID="ai-orb" accessible accessibilityRole="button" accessibilityLabel="书库助手：点按打开，长按说话" onAccessibilityTap={() => open(false)} style={hit}>{orb}</View>
        ) : (
          <Pressable
            testID="ai-orb"
            accessibilityRole="button"
            accessibilityLabel="书库助手：点按打开，长按开始新对话"
            delayLongPress={450}
            onPressIn={() => press(0.92)}
            onPressOut={() => press(1)}
            onLongPress={() => {
              haptic("medium");
              open(true);
            }}
            onPress={() => open(false)}
            style={hit}
          >
            {orb}
          </Pressable>
        )}
      </Animated.View>
    </>
  );
}

/** What the microphone hears, above the orb while it is held: time, waveform, what letting go will do. */
function Capsule({ talk, bottom }: { talk: ReturnType<typeof useHoldToTalk>; bottom: number }) {
  const edge = talk.cancelZone ? "rgba(202,63,100,0.55)" : talk.newZone ? "rgba(188,255,47,0.6)" : "rgba(188,255,47,0.25)";
  return (
    <View pointerEvents="none" style={{ position: "absolute", left: 0, right: 0, bottom, alignItems: "center", zIndex: 40 }}>
      <View style={{ minWidth: 240, paddingHorizontal: 22, paddingVertical: 12, borderRadius: 22, alignItems: "center", gap: 8, backgroundColor: "rgba(16,18,14,0.94)", borderWidth: 1, borderColor: edge, shadowColor: talk.cancelZone ? "#ca3f64" : ORB_LIME, shadowOpacity: 0.18, shadowRadius: 24, shadowOffset: { width: 0, height: 6 } }}>
        {talk.phase === "rec" ? (
          <>
            <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
              <View style={{ width: 7, height: 7, borderRadius: 4, backgroundColor: "#ff4d5e" }} />
              <Text style={[{ fontSize: 13, color: ON_DARK, minWidth: 30 }, tnum]}>{`${Math.floor(talk.secs / 60)}:${String(talk.secs % 60).padStart(2, "0")}`}</Text>
            </View>
            <VoiceWave level={talk.level} danger={talk.cancelZone} height={40} />
            <Text style={{ fontSize: 13, color: talk.cancelZone ? "#ff8aa5" : talk.newZone ? ORB_LIME : ON_DARK }}>
              {talk.cancelZone ? "松开取消" : talk.newZone ? "松开发送到新对话" : "松开发送 · 上滑取消 · 左滑新对话"}
            </Text>
          </>
        ) : (
          <Text style={{ fontSize: 13, color: ON_DARK }}>正在识别…</Text>
        )}
      </View>
    </View>
  );
}

/** The new-chat target left of the orb while listening (slide the finger onto it and let go): lit and grown when the
 *  finger is in its zone (from 70 px, lib/voice.ts). */
function NewChatBubble({ on }: { on: boolean }) {
  return (
    <View pointerEvents="none" style={{ position: "absolute", left: SIZE / 2 - NEW_DX - 30, top: SIZE / 2 - 30, width: 60, alignItems: "center", gap: 4 }}>
      <View style={{ width: 52, height: 52, borderRadius: 26, alignItems: "center", justifyContent: "center", borderWidth: 1.5, borderColor: on ? ORB_LIME : "rgba(255,255,255,0.18)", backgroundColor: on ? ORB_LIME : "rgba(16,18,14,0.92)", transform: [{ scale: on ? 1.15 : 1 }] }}>
        <Ionicons name="add" size={24} color={on ? "#000" : ON_DARK} />
      </View>
      <Text style={{ fontSize: 12, fontWeight: on ? "700" : "500", color: on ? colors.text : colors.textSoft }}>新对话</Text>
    </View>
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
