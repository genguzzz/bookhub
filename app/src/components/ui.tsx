// Shared UI primitives. Every tap: pressed animation (no haptic: haptics are kept for long-press menus and
// errors); results: toast()/toastError(); destructive actions: confirm(); loading: components/Skeletons.tsx.
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import {
  ActivityIndicator, Alert, Animated, Easing, Modal, PanResponder, Platform, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View,
  type RefreshControlProps, type StyleProp, type TextProps, type TextStyle, type ViewStyle,
} from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { useRouter } from "expo-router";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import * as Haptics from "expo-haptics";
import * as Clipboard from "expo-clipboard";
import { colors, fonts, radius, scheme, shadow } from "@/lib/theme";
import type { ErrorAction, TaskStep } from "@/lib/api";

const native = Platform.OS !== "web";
export const longPressHaptic = () => {
  if (native) void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium);
};
export type IconName = keyof typeof Ionicons.glyphMap;

// Space the system tab bar covers at the bottom of tab screens. On web (testing) expo-router draws the tab
// bar floating at the top instead, so tab headers move down by WEB_TAB_TOP.
export const TAB_BAR_SPACE = Platform.OS === "web" ? 24 : Platform.OS === "ios" ? 110 : 90;
const WEB_TAB_TOP = Platform.OS === "web" ? 72 : 0;

export function Screen({ children, style }: { children: ReactNode; style?: StyleProp<ViewStyle> }) {
  return <View style={[{ flex: 1, backgroundColor: colors.bg }, style]}>{children}</View>;
}

// Entrance animation. Content plays it once: when it first arrives after its skeleton. Cached content shown
// again (a tab switch, a re-focus, a screen opened a second time) appears at once, and a background refresh
// never replays it. `useEntrance(key, ready)` decides; FadeIn reads `animate` only when it mounts.
const entered = new Set<string>();

/** Whether the content for `key` should play its entrance: this mount waited for it (showed a skeleton), or
 * it was never shown before in this app session. */
export function useEntrance(key: string, ready: boolean) {
  const [s, setS] = useState(() => ({ key, waited: !ready }));
  if (s.key !== key) setS({ key, waited: !ready }); // adjusted during render
  else if (!ready && !s.waited) setS({ key, waited: true });
  useEffect(() => {
    if (ready) entered.add(key);
  }, [key, ready]);
  const waited = s.key === key ? s.waited : !ready;
  return ready && (waited || !entered.has(key));
}

// Fades + lifts its content in on mount when `animate` (see useEntrance); otherwise renders it as is.
export function FadeIn({ children, delay = 0, style, animate = true }: { children: ReactNode; delay?: number; style?: StyleProp<ViewStyle>; animate?: boolean }) {
  const [run] = useState(animate);
  const [a] = useState(() => new Animated.Value(run ? 0 : 1));
  useEffect(() => {
    if (run) Animated.timing(a, { toValue: 1, duration: 260, delay, easing: Easing.out(Easing.cubic), useNativeDriver: native }).start();
  }, [a, delay, run]);
  if (!run) return <View style={style}>{children}</View>;
  return <Animated.View style={[{ opacity: a, transform: [{ translateY: a.interpolate({ inputRange: [0, 1], outputRange: [10, 0] }) }] }, style]}>{children}</Animated.View>;
}

// Pressable that scales down a little while pressed (spring back). Layout styles (flex, width, margins) apply
// to the pressable itself.
const AnimatedPressable = Animated.createAnimatedComponent(Pressable);
export function Press({ children, onPress, onLongPress, style, disabled, scale = 0.97, label }: {
  children: ReactNode; onPress?: () => void; onLongPress?: () => void; style?: StyleProp<ViewStyle>; disabled?: boolean; scale?: number; label?: string;
}) {
  const [s] = useState(() => new Animated.Value(1));
  const to = (v: number) => Animated.spring(s, { toValue: v, useNativeDriver: native, speed: 40, bounciness: 6 }).start();
  return (
    <AnimatedPressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPressIn={() => to(scale)}
      onPressOut={() => to(1)}
      onPress={onPress}
      onLongPress={onLongPress ? () => { longPressHaptic(); onLongPress(); } : undefined}
      delayLongPress={350}
      style={[style, { transform: [{ scale: s }] }, disabled && { opacity: 0.45 }]}
    >
      {children}
    </AnimatedPressable>
  );
}

// Top bar for pushed screens: back chevron, centered title, optional right actions.
/** Height of TopBar: content under a transparent one starts this far down. */
export function useTopBarHeight() {
  return useSafeAreaInsets().top + TOP_BAR;
}
const TOP_BAR = 6 + 34 + 10; // padding above, the button row, padding below

/** Back button, title, actions. `transparent`: floats over the page (round back button), so a page's colour or
 * blurred cover runs behind it and the status bar; the page pads its content by useTopBarHeight(). */
export function TopBar({ title, right, transparent }: { title?: string; right?: ReactNode; transparent?: boolean }) {
  const router = useRouter();
  const insets = useSafeAreaInsets();
  return (
    <View style={[{ flexDirection: "row", alignItems: "center", paddingHorizontal: 16, paddingBottom: 10, paddingTop: insets.top + 6, minHeight: insets.top + TOP_BAR, backgroundColor: transparent ? "transparent" : colors.bg, zIndex: 5 },
      transparent ? { position: "absolute", top: 0, left: 0, right: 0 } : null]}>
      <Pressable hitSlop={12} accessibilityLabel="返回" onPress={() => { if (router.canGoBack()) router.back(); else router.replace("/"); }} style={({ pressed }) => ({ width: 72, opacity: pressed ? 0.6 : 1 })}>
        <View style={transparent ? { width: 34, height: 34, borderRadius: 17, backgroundColor: colors.backdrop, alignItems: "center", justifyContent: "center" } : undefined}>
          <Ionicons name="chevron-back" size={transparent ? 22 : 26} color={transparent ? "#fff" : colors.text} />
        </View>
      </Pressable>
      <Text style={{ flex: 1, textAlign: "center", fontSize: 17, fontWeight: "600", color: colors.text }} numberOfLines={1}>{title ?? ""}</Text>
      <View style={{ width: 72, flexDirection: "row", justifyContent: "flex-end", alignItems: "center", gap: 16 }}>{right}</View>
    </View>
  );
}

// Header for tab screens: large title, actions on the right.
export function TabHeader({ title, right, sub }: { title: string; right?: ReactNode; sub?: string }) {
  const insets = useSafeAreaInsets();
  return (
    <View style={{ paddingTop: insets.top + 8 + WEB_TAB_TOP, paddingHorizontal: 18, paddingBottom: 8 }}>
      <View style={{ flexDirection: "row", alignItems: "center", minHeight: 40, gap: 12 }}>
        <Text style={styles.h1}>{title}</Text>
        <View style={{ flex: 1 }} />
        <View style={{ flexDirection: "row", alignItems: "center", gap: 18 }}>{right}</View>
      </View>
      {sub ? <Text style={[styles.faint, { marginTop: 2 }]}>{sub}</Text> : null}
    </View>
  );
}

export function IconButton({ name, onPress, size = 22, color, label, disabled }: { name: IconName; onPress: () => void; size?: number; color?: string; label?: string; disabled?: boolean }) {
  return (
    <Pressable hitSlop={10} disabled={disabled} accessibilityRole="button" accessibilityLabel={label} onPress={() => { onPress(); }} style={({ pressed }) => ({ opacity: disabled ? 0.35 : pressed ? 0.55 : 1, transform: [{ scale: pressed ? 0.9 : 1 }] })}>
      <Ionicons name={name} size={size} color={color ?? colors.text} />
    </Pressable>
  );
}

export function Card({ children, style, onPress, onLongPress, muted }: { children: ReactNode; style?: StyleProp<ViewStyle>; onPress?: () => void; onLongPress?: () => void; muted?: boolean }) {
  const base: ViewStyle = { backgroundColor: muted ? colors.cardMuted : colors.card, borderRadius: radius.md, padding: 14 };
  if (!onPress && !onLongPress) return <View style={[base, style]}>{children}</View>;
  return <Press onPress={onPress} onLongPress={onLongPress} scale={0.98} style={[base, style]}>{children}</Press>;
}

export function SectionTitle({ title, right, style, onPress }: { title: string; right?: ReactNode; style?: StyleProp<ViewStyle>; onPress?: () => void }) {
  const t = <Text style={{ fontFamily: fonts.display, fontSize: 22, fontWeight: "700", color: colors.text }}>{title}</Text>;
  return (
    <View style={[{ flexDirection: "row", alignItems: "center", marginTop: 28, marginBottom: 12 }, style]}>
      {onPress ? (
        <Pressable onPress={() => { onPress(); }} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 2, opacity: pressed ? 0.6 : 1 })}>
          {t}
          <Ionicons name="chevron-forward" size={19} color={colors.textFaint} />
        </Pressable>
      ) : t}
      <View style={{ flex: 1 }} />
      {right}
    </View>
  );
}

export function PillButton({ label, icon, onPress, variant = "primary", loading, disabled, style, small }: {
  label: string; icon?: IconName; onPress: () => void; variant?: "primary" | "ghost" | "danger" | "soft"; loading?: boolean; disabled?: boolean; style?: StyleProp<ViewStyle>; small?: boolean;
}) {
  const bg = { primary: colors.primary, danger: colors.danger, ghost: "transparent", soft: colors.cardMuted }[variant];
  const fg = variant === "primary" || variant === "danger" ? colors.onPrimary : colors.text;
  return (
    <Press
      disabled={disabled || loading}
      onPress={onPress}
      label={label}
      style={[
        { height: small ? 36 : 48, borderRadius: radius.pill, flexDirection: "row", alignItems: "center", justifyContent: "center", gap: 7, paddingHorizontal: small ? 14 : 22, backgroundColor: bg },
        variant === "ghost" && { borderWidth: StyleSheet.hairlineWidth, borderColor: colors.border },
        style,
      ]}
    >
      {loading ? <ActivityIndicator color={fg} size="small" /> : icon ? <Ionicons name={icon} size={small ? 15 : 18} color={fg} /> : null}
      <Text style={{ fontSize: small ? 14 : 16, fontWeight: "600", color: fg }} numberOfLines={1}>{label}</Text>
    </Press>
  );
}

export function Chip({ label, active, onPress, count, icon }: { label: string; active?: boolean; onPress?: () => void; count?: number; icon?: IconName }) {
  return (
    <Pressable
      disabled={!onPress}
      onPress={() => { onPress?.(); }}
      style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 5, paddingHorizontal: 14, height: 32, borderRadius: 16, backgroundColor: active ? colors.text : colors.card, opacity: pressed ? 0.75 : 1 })}
    >
      {icon ? <Ionicons name={icon} size={13} color={active ? colors.bg : colors.textSoft} /> : null}
      <Text style={{ fontSize: 14, fontWeight: active ? "600" : "500", color: active ? colors.bg : colors.text }} numberOfLines={1}>{label}</Text>
      {count !== undefined ? <Text style={{ fontSize: 12, color: active ? colors.bg : colors.textFaint }}>{count}</Text> : null}
    </Pressable>
  );
}

export function ChipRow({ children, style }: { children: ReactNode; style?: StyleProp<ViewStyle> }) {
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} style={[{ flexGrow: 0, flexShrink: 0 }, style]} contentContainerStyle={{ gap: 8, paddingHorizontal: 16 }}>
      {children}
    </ScrollView>
  );
}

// Segmented control with a sliding thumb.
export function Segmented<T extends string>({ value, options, onChange, style }: { value: T; options: { value: T; label: string }[]; onChange: (v: T) => void; style?: StyleProp<ViewStyle> }) {
  const [w, setW] = useState(0);
  const idx = Math.max(0, options.findIndex((o) => o.value === value));
  const [x] = useState(() => new Animated.Value(idx));
  useEffect(() => {
    Animated.spring(x, { toValue: idx, useNativeDriver: native, speed: 24, bounciness: 4 }).start();
  }, [idx, x]);
  const seg = w ? (w - 6) / options.length : 0;
  return (
    <View onLayout={(e) => setW(e.nativeEvent.layout.width)} style={[{ flexDirection: "row", backgroundColor: colors.card, borderRadius: 10, padding: 3 }, style]}>
      {seg ? <Animated.View style={{ position: "absolute", top: 3, left: 3, width: seg, height: 30, borderRadius: 8, backgroundColor: scheme === "dark" ? "#636366" : "#FFFFFF", ...shadow(), transform: [{ translateX: Animated.multiply(x, seg) }] }} /> : null}
      {options.map((o) => (
        <Pressable key={o.value} accessibilityRole="tab" accessibilityState={{ selected: value === o.value }} onPress={() => { if (o.value !== value) { onChange(o.value); } }} style={{ flex: 1, height: 30, alignItems: "center", justifyContent: "center" }}>
          <Text style={{ fontSize: 13, fontWeight: value === o.value ? "600" : "500", color: colors.text }}>{o.label}</Text>
        </Pressable>
      ))}
    </View>
  );
}

export function Tag({ text, color, solid }: { text: string; color?: string; solid?: boolean }) {
  const c = color ?? colors.primary;
  return (
    <View style={{ borderRadius: 5, paddingHorizontal: 6, paddingVertical: 2, alignSelf: "flex-start", backgroundColor: solid ? c : c + "22" }}>
      <Text style={{ fontSize: 11, fontWeight: "700", color: solid ? colors.onPrimary : c }}>{text}</Text>
    </View>
  );
}

// value 0..1
export function ProgressBar({ value, color, height = 4, style }: { value: number | null | undefined; color?: string; height?: number; style?: StyleProp<ViewStyle> }) {
  const v = Math.max(0, Math.min(1, value ?? 0));
  const [a] = useState(() => new Animated.Value(v));
  useEffect(() => {
    Animated.timing(a, { toValue: v, duration: 300, easing: Easing.out(Easing.quad), useNativeDriver: false }).start();
  }, [a, v]);
  return (
    <View style={[{ height, borderRadius: height, backgroundColor: colors.cardMuted, overflow: "hidden" }, style]}>
      <Animated.View style={{ width: a.interpolate({ inputRange: [0, 1], outputRange: ["0%", "100%"] }), height, borderRadius: height, backgroundColor: color ?? colors.primary }} />
    </View>
  );
}

const STEP_COLOR = { done: () => colors.textSoft, active: () => colors.primary, pending: () => colors.border, error: () => colors.danger, skipped: () => colors.border };

// Pipeline steps (download → verify → import → metadata → index): dots joined by lines, labels under each.
export function Steps({ steps, compact }: { steps: TaskStep[]; compact?: boolean }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "flex-start" }}>
      {steps.map((s, i) => (
        <View key={s.key} style={{ flex: 1, alignItems: "center" }}>
          <View style={{ flexDirection: "row", alignItems: "center", width: "100%" }}>
            <View style={{ flex: 1, height: 2, backgroundColor: i === 0 ? "transparent" : STEP_COLOR[steps[i - 1].state === "done" ? "done" : "pending"]() }} />
            <View style={{ width: compact ? 10 : 14, height: compact ? 10 : 14, borderRadius: 7, backgroundColor: STEP_COLOR[s.state](), borderWidth: s.state === "active" ? 3 : 0, borderColor: colors.primarySoft }} />
            <View style={{ flex: 1, height: 2, backgroundColor: i === steps.length - 1 ? "transparent" : STEP_COLOR[s.state === "done" ? "done" : "pending"]() }} />
          </View>
          {compact ? null : (
            <Text style={{ fontSize: 11, marginTop: 4, color: s.state === "error" ? colors.danger : s.state === "active" ? colors.primary : colors.textFaint, fontWeight: s.state === "active" ? "700" : "400" }} numberOfLines={1}>{s.label}</Text>
          )}
        </View>
      ))}
    </View>
  );
}

export function EmptyState({ icon = "file-tray-outline", text, action }: { icon?: IconName; text: string; action?: ReactNode }) {
  return (
    <View style={{ alignItems: "center", justifyContent: "center", paddingVertical: 60, paddingHorizontal: 32, gap: 12 }}>
      <Ionicons name={icon} size={40} color={colors.textFaint} />
      <Text style={[styles.body, { textAlign: "center" }]}>{text}</Text>
      {action}
    </View>
  );
}

// ---------- errors ----------
// ErrorState fills a screen that has nothing else to show; ErrorBox sits inside a page (a shelf, a list that already
// has a header). Both name what happened (rate limit, network, login, not found) from the error code or, failing
// that, the server's Chinese message, and offer the action the server named (API.md errors: Retry / Re-verify / Log in /
// Open settings / Open task). A message that says how long to wait ("try again in 60 seconds") counts down on the button.

type ErrKind = "rate" | "network" | "login" | "notFound" | "generic";

const ERR_LOOK: Record<ErrKind, { icon: IconName; title: string; tint: () => string }> = {
  rate: { icon: "hourglass-outline", title: "请求太频繁", tint: () => colors.warning },
  network: { icon: "cloud-offline-outline", title: "连接失败", tint: () => colors.textSoft },
  login: { icon: "lock-closed-outline", title: "需要登录", tint: () => colors.primary },
  notFound: { icon: "search-outline", title: "没有找到", tint: () => colors.textSoft },
  generic: { icon: "alert-circle-outline", title: "出了点问题", tint: () => colors.danger },
};

function errKind(code: string | undefined, text: string): ErrKind {
  if (code === "rate_limited" || /频繁|429/.test(text)) return "rate";
  if (code === "unauthorized" || code === "source_needs_login" || /登录/.test(text)) return "login";
  if (code === "not_found" || /找不到|未找到|不存在|没有这/.test(text)) return "notFound";
  if (/网络|连接|超时|timed? ?out|network|offline/i.test(text)) return "network";
  return "generic";
}

const waitLabel = (s: number) => (s > 120 ? `${Math.ceil(s / 60)} 分钟` : `${s} 秒`);

/** Seconds a message asks to wait ("try again in 60 seconds"), counting down. */
function useWait(text: string) {
  const secs = (t: string) => {
    const m = /(\d+)\s*(秒|分钟)/.exec(t);
    return m ? Number(m[1]) * (m[2] === "分钟" ? 60 : 1) : 0;
  };
  const [left, setLeft] = useState(() => secs(text));
  const [seen, setSeen] = useState(text);
  if (seen !== text) { // a new message restarts the count (adjusted during render)
    setSeen(text);
    setLeft(secs(text));
  }
  useEffect(() => {
    if (left <= 0) return;
    const t = setTimeout(() => setLeft((n) => n - 1), 1000);
    return () => clearTimeout(t);
  }, [left]);
  return left;
}

type ErrProps = { text: string; code?: string; onRetry?: () => void; action?: ErrorAction; onAction?: (a: ErrorAction) => void; style?: StyleProp<ViewStyle> };

function errButton({ onRetry, action, onAction }: ErrProps) {
  return action && onAction ? { label: action.label, run: () => onAction(action) } : onRetry ? { label: "重试", run: onRetry } : null;
}

/** A whole screen that failed: icon, what happened, the server's message, Retry (and Back on pushed screens). */
export function ErrorState(p: ErrProps & { back?: boolean }) {
  const router = useRouter();
  const kind = errKind(p.code, p.text);
  const look = ERR_LOOK[kind];
  const wait = useWait(p.text);
  // something that is not there will not be there on a retry either
  const btn = kind === "notFound" && p.back && router.canGoBack() ? null : errButton(p);
  const tint = look.tint();
  return (
    <FadeIn style={[{ alignItems: "center", paddingTop: 72, paddingBottom: 40, paddingHorizontal: 36, gap: 10 }, p.style]}>
      <View style={{ width: 76, height: 76, borderRadius: 38, alignItems: "center", justifyContent: "center", backgroundColor: tint + "1F", marginBottom: 6 }}>
        <Ionicons name={look.icon} size={36} color={tint} />
      </View>
      <Text style={{ fontFamily: fonts.display, fontSize: 21, fontWeight: "700", color: colors.text, textAlign: "center" }}>{look.title}</Text>
      <Text style={{ fontSize: 15, lineHeight: 22, color: colors.textSoft, textAlign: "center", maxWidth: 320 }} selectable>{p.text}</Text>
      <View style={{ flexDirection: "row", gap: 10, marginTop: 14 }}>
        {btn ? <PillButton icon={wait > 0 ? "time-outline" : "refresh"} label={wait > 0 ? `${waitLabel(wait)}后可重试` : btn.label} disabled={wait > 0} onPress={btn.run} style={{ minWidth: 132 }} /> : null}
        {p.back && router.canGoBack() ? <PillButton variant="soft" label="返回" onPress={() => router.back()} /> : null}
      </View>
    </FadeIn>
  );
}

/** A part of a page that failed (a shelf, a list under a header): a card with the same look, smaller. */
export function ErrorBox(p: ErrProps) {
  const kind = errKind(p.code, p.text);
  const look = ERR_LOOK[kind];
  const wait = useWait(p.text);
  const btn = errButton(p);
  const tint = look.tint();
  return (
    <View style={[{ margin: 16, padding: 14, borderRadius: radius.md, backgroundColor: colors.card, flexDirection: "row", alignItems: "center", gap: 12 }, p.style]}>
      <View style={{ width: 38, height: 38, borderRadius: 19, alignItems: "center", justifyContent: "center", backgroundColor: tint + "1F" }}>
        <Ionicons name={look.icon} size={19} color={tint} />
      </View>
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }}>{look.title}</Text>
        <Text style={{ fontSize: 13, lineHeight: 18, color: colors.textSoft }} numberOfLines={3}>{p.text}</Text>
      </View>
      {btn ? <PillButton small variant="soft" label={wait > 0 ? waitLabel(wait) : btn.label} disabled={wait > 0} onPress={btn.run} /> : null}
    </View>
  );
}

// Footer of an auto-loading list: a spinner while the next page loads, a retry button if it failed.
export function MoreFooter({ show, error, onRetry }: { show: boolean; error?: string; onRetry: () => void }) {
  if (!show) return null;
  if (error) return <PillButton small variant="soft" icon="refresh" label="未能加载更多，重试" onPress={onRetry} style={{ alignSelf: "center", marginTop: 14 }} />;
  return <View style={{ paddingVertical: 20, alignItems: "center" }}><ActivityIndicator color={colors.primary} /></View>;
}

export function Loading({ text }: { text?: string }) {
  return (
    <View style={{ paddingVertical: 40, alignItems: "center", gap: 10 }}>
      <ActivityIndicator color={colors.primary} />
      {text ? <Text style={styles.faint}>{text}</Text> : null}
    </View>
  );
}

// Text that copies itself on long press.
export function CopyText({ copy, label, children, ...rest }: TextProps & { copy?: string; label?: string; children?: ReactNode }) {
  const text = copy ?? (typeof children === "string" || typeof children === "number" ? String(children) : "");
  return (
    <Text {...rest} onLongPress={text ? () => { longPressHaptic(); void Clipboard.setStringAsync(text); toast(`已复制${label ?? ""}`, text.length > 80 ? `${text.slice(0, 80)}…` : text); } : undefined}>
      {children}
    </Text>
  );
}

export function Row({ label, value, onPress }: { label: string; value?: string | number | null; onPress?: () => void }) {
  const body = (
    <View style={{ flexDirection: "row", alignItems: "flex-start", paddingVertical: 9, gap: 12 }}>
      <Text style={{ width: 76, fontSize: 13, color: colors.textFaint }}>{label}</Text>
      <CopyText label={label} style={{ flex: 1, fontSize: 14, color: onPress ? colors.primary : colors.text }}>{value === null || value === undefined || value === "" ? "—" : String(value)}</CopyText>
      {onPress ? <Ionicons name="chevron-forward" size={16} color={colors.textFaint} /> : null}
    </View>
  );
  return onPress ? <Pressable onPress={() => { onPress(); }} style={({ pressed }) => ({ opacity: pressed ? 0.6 : 1 })}>{body}</Pressable> : body;
}

// Settings-style list row: icon, title, optional detail and chevron or right element.
export function ListItem({ icon, title, detail, onPress, right, danger, last }: { icon?: IconName; title: string; detail?: string | null; onPress?: () => void; right?: ReactNode; danger?: boolean; last?: boolean }) {
  const content = (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingLeft: 16 }}>
      {icon ? <Ionicons name={icon} size={20} color={danger ? colors.danger : colors.primary} /> : null}
      <View style={{ flex: 1, flexDirection: "row", alignItems: "center", gap: 10, minHeight: 46, paddingRight: 14, borderBottomWidth: last ? 0 : StyleSheet.hairlineWidth, borderBottomColor: colors.border }}>
        <Text style={{ flex: 1, fontSize: 16, color: danger ? colors.danger : colors.text }} numberOfLines={1}>{title}</Text>
        {detail ? <Text style={{ fontSize: 15, color: colors.textSoft, maxWidth: "55%" }} numberOfLines={1}>{detail}</Text> : null}
        {right ?? (onPress ? <Ionicons name="chevron-forward" size={16} color={colors.textFaint} /> : null)}
      </View>
    </View>
  );
  if (!onPress) return content;
  return <Pressable onPress={() => { onPress(); }} style={({ pressed }) => ({ backgroundColor: pressed ? colors.cardMuted : "transparent" })}>{content}</Pressable>;
}

export function Group({ title, children, style }: { title?: string; children: ReactNode; style?: StyleProp<ViewStyle> }) {
  return (
    <View style={[{ marginTop: 24 }, style]}>
      {title ? <Text style={{ fontSize: 13, color: colors.textSoft, marginLeft: 16, marginBottom: 7 }}>{title}</Text> : null}
      <View style={{ backgroundColor: colors.card, borderRadius: radius.md, overflow: "hidden" }}>{children}</View>
    </View>
  );
}

// ---------- bottom sheet ----------

function sheetPan(dy: Animated.Value, box: { current: { atTop: boolean; close: () => void } }, handle: boolean) {
  const down = (g: { dx: number; dy: number }) => g.dy > (handle ? 4 : 8) && Math.abs(g.dy) > Math.abs(g.dx) * 1.2 && (handle || box.current.atTop);
  return PanResponder.create({
    onStartShouldSetPanResponder: () => handle,
    onMoveShouldSetPanResponderCapture: (_e, g) => !handle && down(g),
    onMoveShouldSetPanResponder: (_e, g) => down(g),
    onPanResponderMove: (_e, g) => dy.setValue(Math.max(0, g.dy)),
    onPanResponderRelease: (_e, g) => {
      if (g.dy > 100 || g.vy > 0.8) {
        Animated.timing(dy, { toValue: 900, duration: 180, useNativeDriver: native }).start(() => box.current.close());
      } else {
        Animated.spring(dy, { toValue: 0, useNativeDriver: native, damping: 20, stiffness: 260 }).start();
      }
    },
    onPanResponderTerminate: () => Animated.spring(dy, { toValue: 0, useNativeDriver: native }).start(),
  });
}

// Bottom sheet. Drag it down to close: from the grabber / title anywhere, and from the content once its
// list is scrolled to the top.
export function Sheet({ visible, onClose, title, children, scroll, footer, right }: { visible: boolean; onClose: () => void; title?: string; children?: ReactNode; scroll?: boolean; footer?: ReactNode; right?: ReactNode }) {
  const insets = useSafeAreaInsets();
  const [dy] = useState(() => new Animated.Value(0));
  const box = useRef({ atTop: true, close: onClose });
  useEffect(() => { box.current.close = onClose; });
  useEffect(() => {
    if (visible) {
      dy.setValue(0);
      box.current.atTop = true;
    }
  }, [visible, dy]);
  // eslint-disable-next-line react-hooks/refs -- the ref is only read inside the PanResponder callbacks
  const [pan] = useState(() => sheetPan(dy, box, false));
  // eslint-disable-next-line react-hooks/refs -- same
  const [grab] = useState(() => sheetPan(dy, box, true));
  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onClose} statusBarTranslucent>
      <Pressable style={{ flex: 1, backgroundColor: colors.backdrop }} onPress={onClose} accessibilityLabel="关闭" />
      <Animated.View {...pan.panHandlers} style={{ maxHeight: "86%", backgroundColor: colors.sheet, borderTopLeftRadius: 24, borderTopRightRadius: 24, paddingHorizontal: 18, paddingTop: 10, paddingBottom: insets.bottom + 14, transform: [{ translateY: dy }] }}>
        <View {...grab.panHandlers} style={{ marginHorizontal: -18, paddingHorizontal: 18, paddingBottom: 2 }}>
          <View style={{ alignSelf: "center", width: 40, height: 5, borderRadius: 3, backgroundColor: colors.border, marginBottom: 12 }} />
          {title || right ? (
            <View style={{ flexDirection: "row", alignItems: "center", marginBottom: 8 }}>
              <Text style={{ flex: 1, fontSize: 18, fontWeight: "700", color: colors.text }} numberOfLines={1}>{title}</Text>
              {right}
            </View>
          ) : null}
        </View>
        {scroll ? (
          <ScrollView showsVerticalScrollIndicator={false} keyboardShouldPersistTaps="handled" scrollEventThrottle={16} onScroll={(e) => { box.current.atTop = e.nativeEvent.contentOffset.y <= 0; }}>
            {children}
          </ScrollView>
        ) : children}
        {footer ? <View style={{ paddingTop: 10 }}>{footer}</View> : null}
      </Animated.View>
    </Modal>
  );
}

export function confirm(title: string, message: string, ok: string, onOk: () => void, destructive = false) {
  if (!native) {
    if (globalThis.confirm?.(`${title}\n${message}`)) onOk();
    return;
  }
  Alert.alert(title, message, [{ text: "取消", style: "cancel" }, { text: ok, style: destructive ? "destructive" : "default", onPress: onOk }]);
}

// ---------- toast (rendered above sheets by the root layout) ----------

type ToastAction = { label: string; onPress: () => void };
type ToastMsg = { id: number; title: string; body?: string; actions: ToastAction[]; error: boolean };
let toastState: ToastMsg | null = null;
const toastListeners = new Set<() => void>();
let toastTimer: ReturnType<typeof setTimeout> | null = null;
const setToast = (t: ToastMsg | null) => { toastState = t; toastListeners.forEach((l) => l()); };

export function toast(title: string, body?: string, action?: ToastAction | ToastAction[], error = false) {
  const actions = action ? (Array.isArray(action) ? action : [action]) : [];
  setToast({ id: Date.now(), title, body, actions, error });
  if (native && error) void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Error);
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => setToast(null), actions.length || error ? 6000 : 3200);
}
export const toastError = (title: string, e: unknown, action?: ToastAction) => toast(title, e instanceof Error ? e.message : String(e), action, true);

export function ToastHost() {
  const insets = useSafeAreaInsets();
  const msg = useSyncExternalStore((l) => { toastListeners.add(l); return () => toastListeners.delete(l); }, () => toastState);
  const [anim] = useState(() => new Animated.Value(0));
  useEffect(() => { Animated.spring(anim, { toValue: msg ? 1 : 0, useNativeDriver: native, friction: 8 }).start(); }, [msg, anim]);
  if (!msg) return null;
  return (
    <Animated.View pointerEvents="box-none" accessibilityLiveRegion="polite" style={{ position: "absolute", left: 14, right: 14, bottom: insets.bottom + 70, zIndex: 300, opacity: anim, transform: [{ translateY: anim.interpolate({ inputRange: [0, 1], outputRange: [40, 0] }) }] }}>
      <View testID="toast" style={{ flexDirection: "row", alignItems: "flex-start", gap: 12, backgroundColor: colors.sheet, borderRadius: 16, padding: 14, ...shadow() }}>
        <Ionicons name={msg.error ? "alert-circle" : "checkmark-circle"} size={22} color={msg.error ? colors.danger : colors.success} />
        <View style={{ flex: 1 }}>
          <Text style={{ color: colors.text, fontWeight: "700", fontSize: 15 }} numberOfLines={2}>{msg.title}</Text>
          {msg.body ? <Text style={{ color: colors.textSoft, fontSize: 13, lineHeight: 19, marginTop: 2 }} numberOfLines={5}>{msg.body}</Text> : null}
          {msg.actions.length ? (
            <View style={{ flexDirection: "row", gap: 16, marginTop: 8 }}>
              {msg.actions.map((a) => (
                <Pressable key={a.label} hitSlop={8} onPress={() => { setToast(null); a.onPress(); }}>
                  <Text style={{ color: colors.primary, fontWeight: "700", fontSize: 14 }}>{a.label}</Text>
                </Pressable>
              ))}
            </View>
          ) : null}
        </View>
        <Pressable hitSlop={10} accessibilityLabel="关闭提示" onPress={() => setToast(null)}><Ionicons name="close" size={18} color={colors.textSoft} /></Pressable>
      </View>
    </Animated.View>
  );
}

// Theme-aware text styles (getters, so they always read the active palette).
export const styles = {
  get h1(): TextStyle { return { fontFamily: fonts.display, fontSize: 34, fontWeight: "700", color: colors.text }; },
  get h2(): TextStyle { return { fontFamily: fonts.display, fontSize: 24, fontWeight: "700", color: colors.text, lineHeight: 30 }; },
  get title(): TextStyle { return { fontSize: 15, fontWeight: "600", color: colors.text }; },
  get body(): TextStyle { return { fontSize: 15, lineHeight: 22, color: colors.textSoft }; },
  get faint(): TextStyle { return { fontSize: 13, color: colors.textSoft }; },
};

// Pull-to-refresh that only spins for the user's own pull.
export function Pull({ onRefresh, ...rest }: { onRefresh: () => unknown } & Omit<RefreshControlProps, "refreshing" | "onRefresh">) {
  const [on, setOn] = useState(false);
  return (
    <RefreshControl
      {...rest}
      refreshing={on}
      tintColor={colors.primary}
      onRefresh={() => {
        setOn(true);
        void Promise.resolve(onRefresh()).finally(() => setOn(false));
      }}
    />
  );
}
