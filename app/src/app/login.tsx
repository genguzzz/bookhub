// Server address + login. Checks the address first (GET /api/health + /api/auth/state); on a fresh server
// the same form creates the first admin (POST /api/auth/setup).
import { useEffect, useRef, useState } from "react";
import { ActivityIndicator, Animated, KeyboardAvoidingView, Platform, ScrollView, Text, TextInput, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { PillButton, Screen, styles, toast, toastError } from "@/components/ui";
import { api, ApiError, deviceName } from "@/lib/api";
import { getSettings, setSettings } from "@/lib/settings";
import { clearAll } from "@/lib/query";
import { colors, radius } from "@/lib/theme";
import { logger } from "@/lib/log";

const log = logger("login");

type TInput = React.ComponentRef<typeof TextInput>;
type Check = { state: "idle" } | { state: "checking" } | { state: "ok"; version: string; setup: boolean } | { state: "error"; message: string };

function Field({ icon, value, onChange, placeholder, secure, onSubmit, inputRef, keyboard, autoFocus }: {
  icon: keyof typeof Ionicons.glyphMap; value: string; onChange: (v: string) => void; placeholder: string; secure?: boolean; onSubmit?: () => void;
  inputRef?: React.RefObject<TInput | null>; keyboard?: "url" | "default"; autoFocus?: boolean;
}) {
  const [focus, setFocus] = useState(false);
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 10, height: 52, paddingHorizontal: 14, borderRadius: radius.md, backgroundColor: colors.card, borderWidth: 1.5, borderColor: focus ? colors.primary : colors.border }}>
      <Ionicons name={icon} size={19} color={focus ? colors.primary : colors.textFaint} />
      <TextInput
        ref={inputRef}
        value={value}
        onChangeText={onChange}
        placeholder={placeholder}
        placeholderTextColor={colors.textFaint}
        secureTextEntry={secure}
        autoCapitalize="none"
        autoCorrect={false}
        autoFocus={autoFocus}
        keyboardType={keyboard === "url" ? "url" : "default"}
        returnKeyType={onSubmit ? "go" : "next"}
        onSubmitEditing={onSubmit}
        onFocus={() => setFocus(true)}
        onBlur={() => setFocus(false)}
        style={{ flex: 1, fontSize: 16, color: colors.text, height: "100%" }}
        accessibilityLabel={placeholder}
      />
    </View>
  );
}

export default function Login() {
  const insets = useSafeAreaInsets();
  const [server, setServer] = useState(getSettings().server);
  const [user, setUser] = useState(getSettings().userName);
  const [pass, setPass] = useState("");
  const [check, setCheck] = useState<Check>({ state: "idle" });
  const [busy, setBusy] = useState(false);
  const passRef = useRef<TInput>(null);
  const [fade] = useState(() => new Animated.Value(0));
  useEffect(() => {
    Animated.timing(fade, { toValue: 1, duration: 450, useNativeDriver: Platform.OS !== "web" }).start();
  }, [fade]);

  const normalized = () => {
    let s = server.trim().replace(/\/+$/, "");
    if (s && !/^https?:\/\//.test(s)) s = `https://${s}`;
    return s;
  };

  const probe = async () => {
    const s = normalized();
    if (!s) return null;
    setCheck({ state: "checking" });
    if (s !== getSettings().server) {
      clearAll();
      setSettings({ server: s });
      setServer(s);
    }
    try {
      const [h, st] = await Promise.all([api.health(), api.authState()]);
      const c = { state: "ok" as const, version: h.version, setup: st.setupRequired };
      setCheck(c);
      return c;
    } catch (e) {
      log.warn("server check failed", { server: s, e });
      setCheck({ state: "error", message: e instanceof ApiError ? e.message : "未能连接这个地址，请检查地址和网络" });
      return null;
    }
  };

  useEffect(() => {
    void Promise.resolve().then(probe);
    // only on mount: later checks run when the address field loses focus or on submit
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const submit = async () => {
    if (!user.trim() || !pass) {
      toast("请填写用户名和密码", undefined, undefined, true);
      return;
    }
    setBusy(true);
    try {
      const c = check.state === "ok" ? check : await probe();
      if (!c) return;
      const r = c.setup ? await api.setup(user.trim(), pass, deviceName) : await api.login(user.trim(), pass, deviceName);
      clearAll();
      setSettings({ token: r.token, userName: r.user.name, userRole: r.user.role });
      log.info("logged in", { user: r.user.name, role: r.user.role, setup: c.setup });
      toast(c.setup ? "已创建管理员账号" : "已登录", r.user.name);
    } catch (e) {
      log.warn("login failed", e);
      toastError("未能登录", e);
    } finally {
      setBusy(false);
    }
  };

  const setup = check.state === "ok" && check.setup;
  return (
    <Screen>
      <KeyboardAvoidingView behavior={Platform.OS === "ios" ? "padding" : undefined} style={{ flex: 1 }}>
        <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ flexGrow: 1, justifyContent: "center", padding: 24, paddingTop: insets.top + 40, paddingBottom: insets.bottom + 24 }}>
          <Animated.View style={{ opacity: fade, transform: [{ translateY: fade.interpolate({ inputRange: [0, 1], outputRange: [16, 0] }) }], gap: 14, maxWidth: 440, width: "100%", alignSelf: "center" }}>
            <View style={{ alignItems: "center", marginBottom: 18, gap: 10 }}>
              <View style={{ width: 76, height: 76, borderRadius: 22, backgroundColor: colors.primary, alignItems: "center", justifyContent: "center" }}>
                <Ionicons name="library" size={40} color={colors.onPrimary} />
              </View>
              <Text style={styles.h1}>书库</Text>
              <Text style={styles.body}>{setup ? "这是一台新的书库服务器，请创建管理员账号" : "连接你的书库服务器"}</Text>
            </View>

            <Field icon="server-outline" value={server} onChange={(v) => { setServer(v); setCheck({ state: "idle" }); }} placeholder="服务器地址，如 https://books.example.com" keyboard="url" onSubmit={() => void probe()} />
            <View style={{ minHeight: 20, flexDirection: "row", alignItems: "center", gap: 6, paddingHorizontal: 4 }}>
              {check.state === "checking" ? <><ActivityIndicator size="small" color={colors.textFaint} /><Text style={styles.faint}>正在检查服务器…</Text></> : null}
              {check.state === "ok" ? <><Ionicons name="checkmark-circle" size={15} color={colors.success} /><Text style={styles.faint}>已连接 · 版本 {check.version}</Text></> : null}
              {check.state === "error" ? <><Ionicons name="alert-circle" size={15} color={colors.danger} /><Text style={[styles.faint, { color: colors.danger, flex: 1 }]}>{check.message}</Text></> : null}
              {check.state === "idle" && server ? <Text onPress={() => void probe()} style={[styles.faint, { color: colors.primary }]}>检查地址</Text> : null}
            </View>
            <Field icon="person-outline" value={user} onChange={setUser} placeholder="用户名" onSubmit={() => passRef.current?.focus()} />
            <Field icon="lock-closed-outline" value={pass} onChange={setPass} placeholder={setup ? "设置密码" : "密码"} secure inputRef={passRef} onSubmit={() => void submit()} />
            <PillButton label={setup ? "创建并登录" : "登录"} icon="log-in-outline" loading={busy} disabled={check.state === "checking"} onPress={() => void submit()} style={{ marginTop: 8 }} />
          </Animated.View>
        </ScrollView>
      </KeyboardAvoidingView>
    </Screen>
  );
}
