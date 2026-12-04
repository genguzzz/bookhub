// 我的: account, appearance (day/night: system or manual), offline books, notes, trash, library management
// (admin), KOReader sync, password, version and updates, logs, logout.
import { useState } from "react";
import { ScrollView, Text, TextInput, View } from "react-native";
import { useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import * as Application from "expo-application";
import * as Clipboard from "expo-clipboard";
import { Group, ListItem, PillButton, Segmented, Sheet, TAB_BAR_SPACE, TabHeader, confirm, styles, toast, toastError } from "@/components/ui";
import { api } from "@/lib/api";
import { clearAll, useQuery } from "@/lib/query";
import { setSettings, useSettings, type Settings } from "@/lib/settings";
import { offlineSupported, useOfflineList } from "@/lib/offline";
import { checkAndFetch, restartToApply, runningLabel, updatesEnabled } from "@/lib/updates";
import { collectLogs } from "@/lib/log";
import { stopEvents, useStreamState } from "@/lib/events";
import { size } from "@/lib/format";
import { colors, radius } from "@/lib/theme";

function Input({ label, value, onChange, secure }: { label: string; value: string; onChange: (s: string) => void; secure?: boolean }) {
  return (
    <View style={{ gap: 4, marginBottom: 10 }}>
      <Text style={styles.faint}>{label}</Text>
      <TextInput value={value} onChangeText={onChange} secureTextEntry={secure} autoCapitalize="none" autoCorrect={false} style={{ height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
    </View>
  );
}

function PasswordSheet({ onClose }: { onClose: () => void }) {
  const [old, setOld] = useState("");
  const [next, setNext] = useState("");
  const [busy, setBusy] = useState(false);
  const save = async () => {
    if (next.length < 6) return toast("新密码至少 6 位", undefined, undefined, true);
    setBusy(true);
    try {
      await api.changePassword(old, next);
      toast("已修改密码");
      onClose();
    } catch (e) {
      toastError("未能修改密码", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet visible onClose={onClose} title="修改密码" right={<PillButton small label="保存" loading={busy} onPress={() => void save()} />}>
      <Input label="当前密码" value={old} onChange={setOld} secure />
      <Input label="新密码" value={next} onChange={setNext} secure />
    </Sheet>
  );
}

function KosyncSheet({ onClose }: { onClose: () => void }) {
  const acc = useQuery("kosync", () => api.kosyncAccount());
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [busy, setBusy] = useState(false);
  const server = useSettings((s) => s.server);
  const save = async () => {
    setBusy(true);
    try {
      await api.setKosyncAccount(user.trim(), pass);
      await acc.refresh();
      toast("已设置 KOReader 同步账号", user.trim());
      onClose();
    } catch (e) {
      toastError("未能设置", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet visible onClose={onClose} title="KOReader 进度同步" scroll right={<PillButton small label="保存" loading={busy} disabled={!user.trim() || !pass} onPress={() => void save()} />}>
      <Text style={[styles.body, { marginBottom: 12 }]}>
        在 KOReader 的「进度同步」里把服务器设为 {server}/kosync，并用下面的账号登录，阅读进度会和书库互相同步。{acc.data?.username ? `当前账号：${acc.data.username}` : "还没有设置账号。"}
      </Text>
      <Input label="用户名" value={user} onChange={setUser} />
      <Input label="密码" value={pass} onChange={setPass} secure />
    </Sheet>
  );
}

export default function Me() {
  const router = useRouter();
  const s = useSettings((x) => x);
  const admin = s.userRole === "admin";
  const offline = useOfflineList();
  const stream = useStreamState();
  const health = useQuery("health", () => api.health(), { staleMs: 10 * 60_000 });
  const [sheet, setSheet] = useState<"password" | "kosync" | null>(null);
  const [checking, setChecking] = useState(false);

  const logout = () =>
    confirm("退出登录", "这台设备上的登录会失效，下载到本机的书会保留。", "退出登录", async () => {
      try {
        await api.logout();
      } catch (e) {
        toastError("服务器没有确认退出", e);
      }
      stopEvents(true);
      clearAll();
      setSettings({ token: "", userRole: "" });
    }, true);

  const checkUpdate = async () => {
    setChecking(true);
    const got = await checkAndFetch("manual");
    setChecking(false);
    if (got) toast("新版本已就绪", "重启后生效", { label: "立即重启", onPress: () => void restartToApply() });
    else toast("已是最新版本", runningLabel());
  };

  const copyLogs = async () => {
    const text = await collectLogs(2, 400_000);
    await Clipboard.setStringAsync(text);
    toast("已复制日志", `${Math.round(text.length / 1024)} KB，可以粘贴给管理员`);
  };

  const host = s.server.replace(/^https?:\/\//, "");
  return (
    <ScrollView style={{ flex: 1 }} contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}>
      <TabHeader title="我的" />
      <View style={{ paddingHorizontal: 18 }}>
        <View style={{ flexDirection: "row", alignItems: "center", gap: 14, padding: 16, borderRadius: radius.lg, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border }}>
          <View style={{ width: 52, height: 52, borderRadius: 26, backgroundColor: colors.primary, alignItems: "center", justifyContent: "center" }}>
            <Text style={{ color: colors.onPrimary, fontSize: 22, fontWeight: "800" }}>{s.userName.slice(0, 1).toUpperCase() || "书"}</Text>
          </View>
          <View style={{ flex: 1, gap: 2 }}>
            <Text style={{ fontSize: 18, fontWeight: "700", color: colors.text }}>{s.userName}</Text>
            <Text style={styles.faint} numberOfLines={1}>{admin ? "管理员" : "成员"} · {host}</Text>
          </View>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
            <View style={{ width: 8, height: 8, borderRadius: 4, backgroundColor: stream === "open" ? colors.success : stream === "connecting" ? colors.warning : colors.danger }} />
            <Text style={styles.faint}>{stream === "open" ? "已连接" : stream === "connecting" ? "连接中" : "未连接"}</Text>
          </View>
        </View>

        <Group title="外观">
          <View style={{ padding: 12, gap: 12 }}>
            <Segmented<Settings["theme"]> value={s.theme} onChange={(theme) => setSettings({ theme })} options={[{ value: "system", label: "跟随系统" }, { value: "light", label: "白天" }, { value: "dark", label: "夜间" }]} />
            <Segmented<Settings["layout"]> value={s.layout} onChange={(layout) => setSettings({ layout })} options={[{ value: "grid", label: "封面网格" }, { value: "list", label: "列表" }]} />
          </View>
        </Group>
        <Text style={[styles.faint, { marginTop: 6, marginLeft: 6 }]}>阅读时的主题、字体和翻页方式在阅读器里设置，各设备同步。</Text>

        <Group title="阅读">
          {offlineSupported ? <ListItem icon="phone-portrait-outline" title="离线阅读" detail={offline.items.length ? `${offline.items.length} 本 · ${size(offline.total)}` : "无"} onPress={() => router.push("/offline")} /> : null}
          <ListItem icon="create-outline" title="我的笔记" onPress={() => router.push("/annotations")} />
          <ListItem icon="sync-outline" title="KOReader 进度同步" onPress={() => setSheet("kosync")} />
          <ListItem icon="trash-outline" title="回收站" onPress={() => router.push("/trash")} last />
        </Group>

        {admin ? (
          <Group title="管理">
            <ListItem icon="library-outline" title="书库管理" detail="添加、扫描、监听" onPress={() => router.push("/libraries")} last />
          </Group>
        ) : null}

        <Group title="账户">
          <ListItem icon="key-outline" title="修改密码" onPress={() => setSheet("password")} />
          <ListItem icon="server-outline" title="服务器" detail={host} />
          <ListItem icon="log-out-outline" title="退出登录" danger onPress={logout} last />
        </Group>

        <Group title="关于">
          <ListItem icon="information-circle-outline" title="版本" detail={`${Application.nativeApplicationVersion ?? "web"} · ${runningLabel()}`} />
          <ListItem icon="cloud-outline" title="服务器版本" detail={health.data?.version ?? (health.error ? "未能连接" : "…")} />
          {updatesEnabled ? <ListItem icon="refresh-circle-outline" title={checking ? "正在检查更新…" : "检查更新"} onPress={checking ? undefined : () => void checkUpdate()} /> : null}
          <ListItem icon="document-text-outline" title="复制最近日志" onPress={() => void copyLogs()} last />
        </Group>
        <View style={{ alignItems: "center", marginTop: 24, gap: 4 }}>
          <Ionicons name="library" size={20} color={colors.textFaint} />
          <Text style={styles.faint}>书库</Text>
        </View>
      </View>
      {sheet === "password" ? <PasswordSheet onClose={() => setSheet(null)} /> : null}
      {sheet === "kosync" ? <KosyncSheet onClose={() => setSheet(null)} /> : null}
    </ScrollView>
  );
}
