// Pieces shared by 发现, the source page and the item page: a source item row, a source status line, and
// running the action an error names (API.md errors: verify / login / settings / retry / reauth / open_task).
import { Text, View } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "./Cover";
import { Press, Tag, toast, toastError } from "./ui";
import { api, type ErrorAction, type SourceInfo, type SourceItem, type SourceStatus } from "@/lib/api";
import { invalidate } from "@/lib/query";
import { setSettings } from "@/lib/settings";
import { size } from "@/lib/format";
import { colors, radius } from "@/lib/theme";

export const sourceHref = (sourceId: string) => `/source/${encodeURIComponent(sourceId)}` as const;
export const itemHref = (sourceId: string, itemId: string) => `/item/${encodeURIComponent(sourceId)}/${itemId}` as const;

export async function runErrorAction(a: ErrorAction, ctx: { sourceId?: string; retry?: () => unknown }) {
  switch (a.kind) {
    case "retry":
      await ctx.retry?.();
      return;
    case "verify":
      if (!ctx.sourceId) return;
      toast("正在重新验证", "大约需要半分钟");
      try {
        const st = await api.sourceAction(ctx.sourceId, "verify");
        invalidate("sources");
        if (st.state === "ok") {
          toast("已通过验证");
          await ctx.retry?.();
        } else toast("未能通过验证", st.message ?? undefined, { label: "打开来源", onPress: () => router.push(sourceHref(ctx.sourceId!)) }, true);
      } catch (e) {
        toastError("未能重新验证", e);
      }
      return;
    case "login":
    case "settings":
      if (ctx.sourceId) router.push(sourceHref(ctx.sourceId));
      else router.push("/me");
      return;
    case "reauth":
      setSettings({ token: "" });
      router.push("/account");
      return;
    case "open_task":
      router.push("/tasks");
      return;
  }
}

const STATE_COLOR: Record<SourceStatus["state"], () => string> = {
  ok: () => colors.success, needs_setup: () => colors.warning, needs_verification: () => colors.warning, needs_login: () => colors.warning,
  error: () => colors.danger, disabled: () => colors.textFaint,
};
const STATE_LABEL: Record<SourceStatus["state"], string> = { ok: "可用", needs_setup: "需要设置", needs_verification: "需要验证", needs_login: "需要登录", error: "出错", disabled: "已停用" };

export function StatusDot({ status }: { status: SourceStatus }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 5 }}>
      <View style={{ width: 8, height: 8, borderRadius: 4, backgroundColor: STATE_COLOR[status.state]() }} />
      <Text style={{ fontSize: 12, color: colors.textSoft }} numberOfLines={1}>{status.message ?? STATE_LABEL[status.state]}</Text>
    </View>
  );
}

/** onOpen: runs before the source page opens (the 来源 sheet closes itself). */
export function SourceCard({ s, onOpen }: { s: SourceInfo; onOpen?: () => void }) {
  return (
    <Press onPress={() => { onOpen?.(); router.push(sourceHref(s.id)); }} label={s.name} scale={0.98} style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 14, borderRadius: radius.md, backgroundColor: colors.card, opacity: s.enabled ? 1 : 0.6 }}>
      <View style={{ width: 40, height: 40, borderRadius: 12, backgroundColor: colors.primarySoft, alignItems: "center", justifyContent: "center" }}>
        <Ionicons name={s.kind === "comic" ? "albums-outline" : "book-outline"} size={20} color={colors.primary} />
      </View>
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "700", color: colors.text }} numberOfLines={1}>{s.name}</Text>
        <StatusDot status={s.enabled ? s.status : { ...s.status, state: "disabled", message: null }} />
      </View>
      <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
    </Press>
  );
}

export function SourceItemRow({ item }: { item: SourceItem }) {
  const meta = [item.authors.join("、"), item.year, item.language, item.publisher].filter(Boolean).join(" · ");
  return (
    <Press onPress={() => router.push(itemHref(item.sourceId, item.id))} label={item.title} scale={0.98} style={{ flexDirection: "row", gap: 12, paddingVertical: 9 }}>
      <Cover url={item.coverUrl} title={item.title} width={56} radius={6} />
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }} numberOfLines={2}>{item.title}</Text>
        {meta ? <Text style={{ fontSize: 12, color: colors.textSoft }} numberOfLines={1}>{meta}</Text> : null}
        <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 5, alignItems: "center" }}>
          {item.inLibrary ? <Tag solid color={colors.success} text="已在书库" /> : null}
          {item.formats.slice(0, 3).map((f) => <Tag key={f} text={f.toUpperCase()} color={colors.textSoft} />)}
          {item.size ? <Text style={{ fontSize: 12, color: colors.textFaint }}>{size(item.size)}</Text> : null}
          {item.latestChapter ? <Text style={{ fontSize: 12, color: colors.textFaint }} numberOfLines={1}>更新到 {item.latestChapter}</Text> : null}
        </View>
      </View>
    </Press>
  );
}
