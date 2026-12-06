// Me: account card with the library quota, Settings (Account & server → /account, Storage & cache → /storage), appearance
// (day/night: system or manual), downloaded books, notes, trash and library management (admin), the web admin console
// (admin, in the in-app browser), KOReader sync, password, version and
// updates, logs. Works signed out: the card and the rows that need the server point to Account & server.
import { useState } from "react";
import { ScrollView, Text, TextInput, View } from "react-native";
import { useRouter, type Href } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import * as Application from "expo-application";
import * as WebBrowser from "expo-web-browser";
import { Group, ListItem, PillButton, Press, ProgressBar, Segmented, Sheet, TAB_BAR_SPACE, TabHeader, styles, toast, toastError } from "@/components/ui";
import { api, type Quota } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { setSettings, useSettings, type Settings } from "@/lib/settings";
import { cacheSupported, useCacheStats } from "@/lib/bookCache";
import { checkAndFetch, restartToApply, runningLabel, updatesEnabled } from "@/lib/updates";
import { useStreamState } from "@/lib/events";
import { size } from "@/lib/format";
import { colors, radius } from "@/lib/theme";
import { dockScroll } from "@/lib/dock";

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

/** The library quota ("used 37 / 200 works") with a bar; unlimited quotas (admins) have no bar. */
function QuotaLine({ quota }: { quota: Quota }) {
  const full = quota.limit !== null && quota.used >= quota.limit;
  return (
    <View style={{ marginTop: 12, paddingTop: 12, borderTopWidth: 1, borderTopColor: colors.border, gap: 7 }}>
      <View style={{ flexDirection: "row", alignItems: "center" }}>
        <Text style={{ flex: 1, fontSize: 14, color: colors.textSoft }}>书库</Text>
        <Text style={{ fontSize: 14, color: full ? colors.danger : colors.text, fontVariant: ["tabular-nums"] }}>
          {quota.limit === null ? `已用 ${quota.used} 部作品 · 不限` : `已用 ${quota.used} / ${quota.limit} 部作品`}
        </Text>
      </View>
      {quota.limit !== null ? <ProgressBar value={quota.limit ? quota.used / quota.limit : 1} color={full ? colors.danger : undefined} /> : null}
    </View>
  );
}

export default function Me() {
  const router = useRouter();
  const s = useSettings((x) => x);
  const signedIn = !!s.token;
  const admin = signedIn && s.userRole === "admin";
  const cache = useCacheStats();
  const stream = useStreamState();
  const health = useQuery("health", () => api.health(), { staleMs: 10 * 60_000 });
  const me = useQuery(signedIn ? "me" : null, () => api.me());
  const needLogin = (run: () => void) => () => (signedIn ? run() : router.push("/account"));
  const [sheet, setSheet] = useState<"password" | "kosync" | null>(null);
  const [checking, setChecking] = useState(false);

  const checkUpdate = async () => {
    setChecking(true);
    const got = await checkAndFetch("manual");
    setChecking(false);
    if (got) toast("新版本已就绪", "重启后生效", { label: "立即重启", onPress: () => void restartToApply() });
    else toast("已是最新版本", runningLabel());
  };

  const host = s.server.replace(/^https?:\/\//, "");
  return (
    <ScrollView {...dockScroll} style={{ flex: 1 }} contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}>
      <TabHeader title="我的" />
      <View style={{ paddingHorizontal: 18 }}>
        <Press onPress={() => router.push("/account")} scale={0.98} label="账号与服务器" style={{ padding: 16, borderRadius: radius.lg, backgroundColor: colors.card }}>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 14 }}>
          <View style={{ width: 52, height: 52, borderRadius: 26, backgroundColor: signedIn ? colors.primary : colors.cardMuted, alignItems: "center", justifyContent: "center" }}>
            {signedIn ? <Text style={{ color: colors.onPrimary, fontSize: 22, fontWeight: "700" }}>{s.userName.slice(0, 1).toUpperCase() || "书"}</Text> : <Ionicons name="person" size={24} color={colors.textFaint} />}
          </View>
          <View style={{ flex: 1, gap: 2 }}>
            <Text style={{ fontSize: 18, fontWeight: "700", color: colors.text }}>{signedIn ? s.userName : "未登录"}</Text>
            <Text style={styles.faint} numberOfLines={1}>{signedIn ? `${admin ? "管理员" : "成员"} · ${host}` : "点这里设置服务器并登录"}</Text>
          </View>
          {signedIn ? (
            <View style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
              <View style={{ width: 8, height: 8, borderRadius: 4, backgroundColor: stream === "open" ? colors.success : stream === "connecting" ? colors.warning : colors.danger }} />
              <Text style={styles.faint}>{stream === "open" ? "已连接" : stream === "connecting" ? "连接中" : "未连接"}</Text>
            </View>
          ) : <Ionicons name="chevron-forward" size={18} color={colors.textFaint} />}
          </View>
          {signedIn && me.data ? <QuotaLine quota={me.data.quota} /> : null}
        </Press>

        <Group title="设置">
          <ListItem icon="server-outline" title="账号与服务器" detail={signedIn ? `${s.userName} · ${host}` : "未登录"} onPress={() => router.push("/account")} />
          <ListItem icon="folder-open-outline" title="存储与缓存" detail={cacheSupported ? size(cache.pinned.bytes + cache.cached.bytes + cache.pages.bytes) : undefined} onPress={() => router.push("/storage")} last />
        </Group>

        <Group title="外观">
          <View style={{ padding: 12, gap: 12 }}>
            <Segmented<Settings["theme"]> value={s.theme} onChange={(theme) => setSettings({ theme })} options={[{ value: "system", label: "跟随系统" }, { value: "light", label: "白天" }, { value: "dark", label: "夜间" }]} />
            <Segmented<Settings["layout"]> value={s.layout} onChange={(layout) => setSettings({ layout })} options={[{ value: "grid", label: "封面网格" }, { value: "list", label: "列表" }]} />
          </View>
        </Group>
        <Text style={[styles.faint, { marginTop: 6, marginLeft: 6 }]}>阅读时的主题、字体和翻页方式在阅读器里设置，各设备同步。</Text>

        <Group title="阅读">
          {cacheSupported ? <ListItem icon="phone-portrait-outline" title="下载到本机" detail={cache.pinned.count ? `${cache.pinned.count} 本 · ${size(cache.pinned.bytes)}` : "无"} onPress={() => router.push("/offline")} /> : null}
          <ListItem icon="create-outline" title="我的笔记" onPress={needLogin(() => router.push("/annotations"))} />
          <ListItem icon="sync-outline" title="KOReader 进度同步" onPress={needLogin(() => setSheet("kosync"))} />
          <ListItem icon="share-outline" title="分享管理" onPress={needLogin(() => router.push("/shares"))} last={!admin} />
          {admin ? <ListItem icon="trash-outline" title="回收站" onPress={() => router.push("/trash")} last /> : null}
        </Group>

        {admin ? (
          <Group title="管理">
            <ListItem icon="speedometer-outline" title="管理后台" detail="用户、邀请码、统计" onPress={() => void WebBrowser.openBrowserAsync(`${s.server}/admin`)} />
            <ListItem icon="library-outline" title="书库管理" detail="添加、扫描、监听" onPress={() => router.push("/libraries")} last />
          </Group>
        ) : null}

        {signedIn ? (
          <Group title="账户">
            <ListItem icon="key-outline" title="修改密码" onPress={() => setSheet("password")} last />
          </Group>
        ) : null}

        <Group title="帮助">
          <ListItem icon="chatbubble-ellipses-outline" title="反馈问题" detail="可附带日志" onPress={() => router.push("/feedback" as Href)} last />
        </Group>

        <Group title="关于">
          <ListItem icon="information-circle-outline" title="版本" detail={`${Application.nativeApplicationVersion ?? "web"} · ${runningLabel()}`} />
          <ListItem icon="cloud-outline" title="服务器版本" detail={health.data?.version ?? (health.error ? "未能连接" : "…")} />
          {updatesEnabled ? <ListItem icon="refresh-circle-outline" title={checking ? "正在检查更新…" : "检查更新"} onPress={checking ? undefined : () => void checkUpdate()} last /> : null}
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
