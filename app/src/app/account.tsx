// Me → Account & server: server address (default from the build), connection check, sign in (name or email) /
// register with an invite code / sign out and the current account. The app never opens on a login screen; signed-out screens link here. On a fresh server the
// same form creates the first admin (POST /api/auth/setup). The address can only change while signed out,
// because a session token belongs to one server.
import { useEffect, useRef, useState } from "react";
import { ActivityIndicator, KeyboardAvoidingView, Platform, ScrollView, Text, TextInput, View } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Group, ListItem, PillButton, Screen, Segmented, TopBar, confirm, styles, toast, toastError } from "@/components/ui";
import { api, ApiError, deviceName } from "@/lib/api";
import { getSettings, setSettings, useSettings } from "@/lib/settings";
import { DEFAULT_SERVER } from "@/lib/instance";
import { clearAll } from "@/lib/query";
import { stopEvents, useStreamState } from "@/lib/events";
import { colors, radius } from "@/lib/theme";
import { logger } from "@/lib/log";

const log = logger("account");

type TInput = React.ComponentRef<typeof TextInput>;
type Check = { state: "idle" } | { state: "checking" } | { state: "ok"; version: string; setup: boolean } | { state: "error"; message: string };

function Field({ icon, value, onChange, placeholder, secure, onSubmit, onBlur, inputRef, keyboard, editable = true }: {
  icon: keyof typeof Ionicons.glyphMap; value: string; onChange: (v: string) => void; placeholder: string; secure?: boolean; onSubmit?: () => void; onBlur?: () => void;
  inputRef?: React.RefObject<TInput | null>; keyboard?: "url" | "email" | "default"; editable?: boolean;
}) {
  const [focus, setFocus] = useState(false);
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 10, height: 50, paddingHorizontal: 14, borderRadius: radius.md, backgroundColor: editable ? colors.card : colors.cardMuted, borderWidth: 1.5, borderColor: focus ? colors.primary : colors.border }}>
      <Ionicons name={icon} size={19} color={focus ? colors.primary : colors.textFaint} />
      <TextInput
        ref={inputRef}
        value={value}
        onChangeText={onChange}
        editable={editable}
        placeholder={placeholder}
        placeholderTextColor={colors.textFaint}
        secureTextEntry={secure}
        autoCapitalize="none"
        autoCorrect={false}
        keyboardType={keyboard === "url" ? "url" : keyboard === "email" ? "email-address" : "default"}
        returnKeyType={onSubmit ? "go" : "next"}
        onSubmitEditing={onSubmit}
        onFocus={() => setFocus(true)}
        onBlur={() => {
          setFocus(false);
          onBlur?.();
        }}
        style={{ flex: 1, fontSize: 16, color: editable ? colors.text : colors.textFaint, height: "100%" }}
        accessibilityLabel={placeholder}
      />
    </View>
  );
}

function normalize(server: string) {
  let s = server.trim().replace(/\/+$/, "");
  if (s && !/^https?:\/\//.test(s)) s = `https://${s}`;
  return s;
}

export default function Account() {
  const insets = useSafeAreaInsets();
  const s = useSettings((x) => x);
  const signedIn = !!s.token;
  const stream = useStreamState();
  const [server, setServer] = useState(s.server);
  const [user, setUser] = useState(s.userName);
  const [pass, setPass] = useState("");
  const [check, setCheck] = useState<Check>({ state: "idle" });
  const [busy, setBusy] = useState(false);
  const passRef = useRef<TInput>(null);
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [invite, setInvite] = useState("");
  const [regError, setRegError] = useState("");
  const regPassRef = useRef<TInput>(null);
  const inviteRef = useRef<TInput>(null);

  const probe = async () => {
    const addr = normalize(server);
    if (!addr) return null;
    setCheck({ state: "checking" });
    if (addr !== getSettings().server) {
      clearAll();
      setSettings({ server: addr });
      setServer(addr);
    }
    try {
      const [h, st] = await Promise.all([api.health(), api.authState()]);
      const c = { state: "ok" as const, version: h.version, setup: st.setupRequired };
      setCheck(c);
      return c;
    } catch (e) {
      log.warn("server check failed", { server: addr, e });
      setCheck({ state: "error", message: e instanceof ApiError ? e.message : "未能连接这个地址，请检查地址和网络" });
      return null;
    }
  };

  useEffect(() => {
    void Promise.resolve().then(probe);
    // only on mount: later checks run when the address field loses focus or on Check
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const signIn = async () => {
    if (!user.trim() || !pass) {
      toast(check.state === "ok" && check.setup ? "请填写用户名和密码" : "请填写用户名或邮箱和密码", undefined, undefined, true);
      return;
    }
    setBusy(true);
    try {
      const c = check.state === "ok" ? check : await probe();
      if (!c) return;
      const r = c.setup ? await api.setup(user.trim(), pass, deviceName) : await api.login(user.trim(), pass, deviceName);
      clearAll();
      setSettings({ token: r.token, userName: r.user.name, userRole: r.user.role });
      setPass("");
      log.info("logged in", { user: r.user.name, role: r.user.role, setup: c.setup });
      toast(c.setup ? "已创建管理员账号" : "已登录", r.user.name);
      if (router.canGoBack()) router.back();
    } catch (e) {
      log.warn("login failed", e);
      toastError("未能登录", e);
    } finally {
      setBusy(false);
    }
  };

  // registration needs an invite code from an admin (docs/MULTIUSER.md); the server's message is shown under the form
  const register = async () => {
    const e = email.trim();
    if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(e)) return setRegError("请填写正确的邮箱");
    if (pass.length < 8) return setRegError("密码至少 8 位");
    if (!invite.trim()) return setRegError("请填写邀请码");
    setRegError("");
    setBusy(true);
    try {
      const c = check.state === "ok" ? check : await probe();
      if (!c) return;
      const r = await api.register({ email: e, password: pass, inviteCode: invite.trim(), device: deviceName });
      clearAll();
      setSettings({ token: r.token, userName: r.user.name, userRole: r.user.role });
      setPass("");
      setInvite("");
      log.info("registered", { user: r.user.name });
      toast("已注册并登录", r.user.name);
      if (router.canGoBack()) router.back();
    } catch (err) {
      log.warn("register failed", err);
      setRegError(err instanceof ApiError ? err.message : "未能注册，请检查网络后重试");
    } finally {
      setBusy(false);
    }
  };

  const signOut = () =>
    confirm("退出登录", "这台设备上的登录会失效，下载到本机的书会保留。", "退出登录", async () => {
      try {
        await api.logout();
      } catch (e) {
        toastError("服务器没有确认退出", e);
      }
      stopEvents(true);
      clearAll();
      setSettings({ token: "", userRole: "" });
      log.info("logged out");
      toast("已退出登录");
    }, true);

  const setup = check.state === "ok" && check.setup;
  const status = (
    <View style={{ minHeight: 20, flexDirection: "row", alignItems: "center", gap: 6, paddingHorizontal: 4 }}>
      {check.state === "checking" ? <><ActivityIndicator size="small" color={colors.textFaint} /><Text style={styles.faint}>正在检查服务器…</Text></> : null}
      {check.state === "ok" ? <><Ionicons name="checkmark-circle" size={15} color={colors.success} /><Text style={styles.faint}>服务器可以连接 · 版本 {check.version}</Text></> : null}
      {check.state === "error" ? <><Ionicons name="alert-circle" size={15} color={colors.danger} /><Text style={[styles.faint, { color: colors.danger, flex: 1 }]}>{check.message}</Text></> : null}
      {check.state === "idle" && server ? <Text onPress={() => void probe()} style={[styles.faint, { color: colors.primary }]}>检查地址</Text> : null}
    </View>
  );

  return (
    <Screen>
      <TopBar title="账号与服务器" />
      <KeyboardAvoidingView behavior={Platform.OS === "ios" ? "padding" : undefined} style={{ flex: 1 }}>
        <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: insets.bottom + 32 }}>
          <Group title="服务器">
            <View style={{ padding: 12, gap: 8 }}>
              <Field
                icon="server-outline"
                value={server}
                editable={!signedIn}
                onChange={(v) => { setServer(v); setCheck({ state: "idle" }); }}
                onBlur={() => { if (normalize(server) !== getSettings().server) void probe(); }}
                placeholder="服务器地址，如 https://books.example.com"
                keyboard="url"
                onSubmit={() => void probe()}
              />
              {status}
              {signedIn ? <Text style={styles.faint}>退出登录后可以更换服务器。</Text> : null}
              {!signedIn && server !== DEFAULT_SERVER ? <Text onPress={() => { setServer(DEFAULT_SERVER); setCheck({ state: "idle" }); }} style={[styles.faint, { color: colors.primary }]}>恢复默认地址</Text> : null}
            </View>
          </Group>

          {signedIn ? (
            <Group title="账号">
              <ListItem icon="person-circle-outline" title={s.userName} detail={s.userRole === "admin" ? "管理员" : "成员"} />
              <ListItem icon="pulse-outline" title="实时连接" detail={stream === "open" ? "已连接" : stream === "connecting" ? "连接中" : "未连接"} />
              <ListItem icon="log-out-outline" title="退出登录" danger onPress={signOut} last />
            </Group>
          ) : (
            <>
            {!setup ? (
              <View style={{ marginTop: 24 }}>
                <Segmented<"login" | "register"> value={mode} onChange={(v) => { setMode(v); setRegError(""); }} options={[{ value: "login", label: "登录" }, { value: "register", label: "注册" }]} />
              </View>
            ) : null}
            {!setup && mode === "register" ? (
              <Group title="用邀请码注册" style={{ marginTop: 16 }}>
                <View style={{ padding: 12, gap: 10 }}>
                  <Field icon="mail-outline" value={email} onChange={setEmail} placeholder="邮箱" keyboard="email" onSubmit={() => regPassRef.current?.focus()} />
                  <Field icon="lock-closed-outline" value={pass} onChange={setPass} placeholder="设置密码（至少 8 位）" secure inputRef={regPassRef} onSubmit={() => inviteRef.current?.focus()} />
                  <Field icon="ticket-outline" value={invite} onChange={setInvite} placeholder="邀请码" inputRef={inviteRef} onSubmit={() => void register()} />
                  {regError ? (
                    <View style={{ flexDirection: "row", alignItems: "flex-start", gap: 6, paddingHorizontal: 4 }}>
                      <Ionicons name="alert-circle" size={15} color={colors.danger} style={{ marginTop: 1 }} />
                      <Text style={[styles.faint, { color: colors.danger, flex: 1 }]}>{regError}</Text>
                    </View>
                  ) : null}
                  <PillButton label="注册并登录" icon="person-add-outline" loading={busy} disabled={check.state === "checking"} onPress={() => void register()} style={{ marginTop: 4 }} />
                  <Text style={styles.faint}>邀请码由管理员提供。注册后用邮箱和密码登录。</Text>
                </View>
              </Group>
            ) : (
            <Group title={setup ? "创建管理员账号" : "登录"} style={setup ? undefined : { marginTop: 16 }}>
              <View style={{ padding: 12, gap: 10 }}>
                {setup ? <Text style={styles.body}>这是一台新的书库服务器，请创建管理员账号。</Text> : null}
                <Field icon="person-outline" value={user} onChange={setUser} placeholder={setup ? "用户名" : "用户名或邮箱"} onSubmit={() => passRef.current?.focus()} />
                <Field icon="lock-closed-outline" value={pass} onChange={setPass} placeholder={setup ? "设置密码" : "密码"} secure inputRef={passRef} onSubmit={() => void signIn()} />
                <PillButton label={setup ? "创建并登录" : "登录"} icon="log-in-outline" loading={busy} disabled={check.state === "checking"} onPress={() => void signIn()} style={{ marginTop: 4 }} />
              </View>
            </Group>
            )}
            </>
          )}
          <Text style={[styles.faint, { marginTop: 8, marginLeft: 6 }]}>登录状态保存在这台手机的钥匙串里。下载到本机的书不登录也能读。</Text>
        </ScrollView>
      </KeyboardAvoidingView>
    </Screen>
  );
}
