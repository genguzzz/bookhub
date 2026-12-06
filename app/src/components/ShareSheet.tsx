// Share links in the app (docs/DESIGN.md §15 "Share links"): ShareSheet makes a link for a book, a series or a
// list — expiry, allow downloads, optional password — then hands it to the iOS share sheet (Messages, WeChat, Copy...).
// Same fields, labels and copy as the web dialog (web/src/sharing/ShareDialog.tsx); only the last step differs,
// because a phone has a system share sheet and the browser does not. shareState / openShare / copyShare and
// ShareRow are shared with the Share management screen (app/shares.tsx).
import { useState } from "react";
import { Platform, Share as RNShare, Switch, Text, TextInput, View, type StyleProp, type ViewStyle } from "react-native";
import * as Clipboard from "expo-clipboard";
import { Ionicons } from "@expo/vector-icons";
import { IconButton, PillButton, Press, Segmented, Sheet, confirm, styles, toast, toastError } from "@/components/ui"
import { api, type Share, type ShareKind } from "@/lib/api";
import { SHARE_KIND_WORD } from "@shared/api-client";
import { invalidate, useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";
import { Bone } from "./Skeletons";

type Expiry = "86400" | "604800" | "2592000" | "0";
const EXPIRY: { value: Expiry; label: string }[] = [
  { value: "86400", label: "1 天" },
  { value: "604800", label: "7 天" },
  { value: "2592000", label: "30 天" },
  { value: "0", label: "永久" },
];

/** The word for what is shared, as in the web dialog's title (a book has none: Share "<title>"). */
const KIND_ICON: Record<ShareKind, "book-outline" | "layers-outline" | "albums-outline"> = {
  book: "book-outline", series: "layers-outline", collection: "albums-outline",
};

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
  const what = s.kind === "book" ? `《${s.title}》` : `${SHARE_KIND_WORD[s.kind]}「${s.title}」`;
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

export function revokeShare(s: Share) {
  confirm("撤销这个分享？", "链接会立即失效，已经打开的人也无法继续访问。", "撤销", async () => {
    try {
      await api.deleteShare(s.id);
      invalidate("shares");
      toast("已撤销分享");
    } catch (e) {
      toastError("未能撤销", e);
    }
  }, true);
}

/** One existing link: what it allows, and Copy / Share / Revoke. showTitle (Share management) names its target instead. */
export function ShareRow({ s, showTitle, onOpen }: { s: Share; showTitle?: boolean; onOpen?: () => void }) {
  return (
    <View style={{ backgroundColor: colors.card, borderRadius: radius.md, paddingLeft: 12, paddingRight: 2, paddingVertical: 8, flexDirection: "row", alignItems: "center", gap: 2 }}>
      <Press onPress={onOpen ?? (() => void copyShare(s))} label={s.title} style={{ flex: 1, minWidth: 0, flexDirection: "row", alignItems: "center", gap: 10 }}>
        <Ionicons name={KIND_ICON[s.kind]} size={20} color={s.expired ? colors.textFaint : colors.primary} />
        <View style={{ flex: 1, minWidth: 0 }}>
          <Text style={{ color: colors.text, fontSize: 15, fontWeight: "600" }} numberOfLines={1}>
            {showTitle ? `${SHARE_KIND_WORD[s.kind] ? `${SHARE_KIND_WORD[s.kind]} · ` : ""}${s.title}` : s.url.replace(/^https?:\/\//, "")}
          </Text>
          <Text style={[styles.faint, s.expired ? { color: colors.danger } : null]} numberOfLines={1}>{shareState(s)}</Text>
        </View>
      </Press>
      {!s.expired ? <IconButton name="copy-outline" size={19} label="复制" onPress={() => void copyShare(s)} /> : null}
      {!s.expired ? <IconButton name="share-outline" size={19} label="分享" onPress={() => void openShare(s).catch((e) => toastError("未能打开分享", e))} /> : null}
      <IconButton name="trash-outline" size={19} color={colors.danger} label="撤销" onPress={() => revokeShare(s)} />
    </View>
  );
}

/** A labelled form row, like the web dialog's Field. */
function Field({ label, help, children, style }: { label: string; help?: string; children: React.ReactNode; style?: StyleProp<ViewStyle> }) {
  return (
    <View style={[{ marginTop: 18 }, style]}>
      <Text style={{ fontSize: 14, fontWeight: "600", color: colors.text, marginBottom: 7 }}>{label}</Text>
      {children}
      {help ? <Text style={[styles.faint, { marginTop: 6 }]}>{help}</Text> : null}
    </View>
  );
}

export function ShareSheet({ kind, targetId, title, visible, onClose }: { kind: ShareKind; targetId: number; title: string; visible: boolean; onClose: () => void }) {
  const [expiry, setExpiry] = useState<Expiry>("604800");
  const [allow, setAllow] = useState(true);
  const [pw, setPw] = useState("");
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState<Share | null>(null);
  const list = useQuery(visible ? `shares:${kind}:${targetId}` : null, () => api.shares({ kind, targetId }));
  const create = async () => {
    setBusy(true);
    try {
      const password = pw.trim() || undefined;
      const s = await api.createShare({ kind, targetId, expiresIn: Number(expiry), allowDownload: allow, password });
      setMade(s);
      invalidate("shares");
      await openShare(s, password);
    } catch (e) {
      toastError("未能生成链接", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet visible={visible} onClose={onClose} title={`分享${SHARE_KIND_WORD[kind]}「${title}」`} scroll
      footer={<PillButton label={made ? "再生成一个" : "生成链接并分享"} icon="share-outline" loading={busy} onPress={() => void create()} />}>
      <Field label="有效期" style={{ marginTop: 2 }}>
        <Segmented<Expiry> value={expiry} onChange={setExpiry} options={EXPIRY} />
      </Field>
      <Field label="允许下载文件" help="关闭后打开链接的人只能在线阅读">
        <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
          <Switch value={allow} onValueChange={setAllow} trackColor={{ true: colors.primary }} accessibilityLabel="允许下载文件" />
          <Text style={{ color: colors.textSoft, fontSize: 14 }}>{allow ? "可下载原文件" : "仅在线阅读"}</Text>
        </View>
      </Field>
      <Field label="访问密码" help="可选，留空则知道链接的人都能打开">
        <TextInput value={pw} onChangeText={setPw} placeholder="不设密码" placeholderTextColor={colors.textFaint} autoCapitalize="none" autoCorrect={false}
          style={{ height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
      </Field>
      <Text style={[styles.faint, { marginTop: 22, marginBottom: 8 }]}>已有的链接</Text>
      {!list.data && !list.error ? <Bone width="100%" height={52} /> : null}
      {list.data && !list.data.length ? <Text style={styles.faint}>还没有分享过</Text> : null}
      {list.data?.length ? <View style={{ gap: 8 }}>{list.data.map((s) => <ShareRow key={s.id} s={s} />)}</View> : null}
      <View style={{ height: 4 }} />
    </Sheet>
  );
}
