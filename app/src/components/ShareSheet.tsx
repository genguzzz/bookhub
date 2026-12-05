// Share links in the app (docs/DESIGN.md §15 "Share links"): ShareSheet makes a link for a book or a list — expiry,
// 允许下载, optional password — and hands it to the iOS share sheet (Messages, WeChat, 拷贝…). shareText/
// shareState/openShare are shared with the 分享管理 screen (app/shares.tsx).
import { useState } from "react";
import { Platform, Share as RNShare, Switch, Text, TextInput, View } from "react-native";
import * as Clipboard from "expo-clipboard";
import { Group, PillButton, Segmented, Sheet, styles, toast, toastError } from "@/components/ui";
import { api, type Share } from "@/lib/api";
import { invalidate } from "@/lib/query";
import { colors, radius } from "@/lib/theme";

type Expiry = "86400" | "604800" | "2592000" | "0";
const EXPIRY: { value: Expiry; label: string }[] = [
  { value: "86400", label: "1 天" },
  { value: "604800", label: "7 天" },
  { value: "2592000", label: "30 天" },
  { value: "0", label: "永久" },
];

const day = (t: string) => new Date(t).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });

export function shareState(s: Share): string {
  if (s.expired) return "已过期";
  const parts = [s.expiresAt ? `${day(s.expiresAt)} 到期` : "永久有效", s.allowDownload ? "可下载" : "仅在线阅读"];
  if (s.hasPassword) parts.push("有密码");
  parts.push(`${s.views} 次打开`);
  return parts.join(" · ");
}

/** Hands a link to the system share sheet (web: copies it). */
export async function openShare(s: Share, password?: string) {
  const what = s.kind === "collection" ? `书单「${s.title}」` : `《${s.title}》`;
  const message = `${what}${password ? `（密码 ${password}）` : ""}`;
  if (Platform.OS === "web") {
    await Clipboard.setStringAsync(`${message} ${s.url}`);
    toast("已复制链接", s.url);
    return;
  }
  // iOS shows url and message together; Android only takes message, so the link goes in it.
  await RNShare.share(Platform.OS === "ios" ? { url: s.url, message } : { message: `${message} ${s.url}` }, { subject: what });
}

export async function copyShare(s: Share) {
  await Clipboard.setStringAsync(s.url);
  toast("已复制链接", s.url);
}

export function ShareSheet({ kind, targetId, title, visible, onClose }: { kind: "book" | "collection"; targetId: number; title: string; visible: boolean; onClose: () => void }) {
  const [expiry, setExpiry] = useState<Expiry>("604800");
  const [allow, setAllow] = useState(true);
  const [pw, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const create = async () => {
    setBusy(true);
    try {
      const password = pw.trim() || undefined;
      const s = await api.createShare({ kind, targetId, expiresIn: Number(expiry), allowDownload: allow, password });
      invalidate("shares");
      onClose();
      setTimeout(() => void openShare(s, password).catch((e) => toastError("未能打开分享", e)), 350);
    } catch (e) {
      toastError("未能生成链接", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet visible={visible} onClose={onClose} title={kind === "collection" ? "分享书单" : "分享这本书"}>
      <Text style={[styles.faint, { marginBottom: 14 }]} numberOfLines={2}>{title} · 打开链接不需要登录，可在「我的 → 分享管理」随时撤销</Text>
      <Text style={[styles.faint, { marginBottom: 8 }]}>有效期</Text>
      <Segmented<Expiry> value={expiry} onChange={setExpiry} options={EXPIRY} />
      <Group style={{ marginTop: 18 }}>
        <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 16, paddingVertical: 12 }}>
          <View style={{ flex: 1 }}>
            <Text style={{ color: colors.text, fontSize: 16 }}>允许下载文件</Text>
            <Text style={styles.faint}>关闭后只能在线阅读</Text>
          </View>
          <Switch value={allow} onValueChange={setAllow} trackColor={{ true: colors.primary }} />
        </View>
      </Group>
      <Text style={[styles.faint, { marginTop: 18, marginBottom: 8 }]}>访问密码（可选）</Text>
      <TextInput value={pw} onChangeText={setPw} placeholder="不设密码" placeholderTextColor={colors.textFaint} autoCapitalize="none" autoCorrect={false}
        style={{ height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
      <PillButton label="生成链接并分享" icon="share-outline" loading={busy} onPress={() => void create()} style={{ marginTop: 20 }} />
    </Sheet>
  );
}
