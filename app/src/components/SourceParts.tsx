// Pieces shared by Discover, the source page and the item page: a source item row, a source status line, and
// running the action an error names (API.md errors: verify / login / settings / retry / reauth / open_task).
import { useState } from "react";
import { Text, View } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "./Cover";
import { PillButton, Press, Tag, toast, toastError } from "./ui";
import { api, type ErrorAction, type SourceInfo, type SourceItem, type SourceStatus } from "@/lib/api";
import { invalidate } from "@/lib/query";
import { setSettings } from "@/lib/settings";
import { addToLibrary, openInLibrary, useMembership } from "@/lib/library";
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

export const stateColor = (state: SourceStatus["state"]) => STATE_COLOR[state]();

export function StatusDot({ status }: { status: SourceStatus }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 5 }}>
      <View style={{ width: 8, height: 8, borderRadius: 4, backgroundColor: STATE_COLOR[status.state]() }} />
      <Text style={{ fontSize: 12, color: colors.textSoft }} numberOfLines={1}>{status.message ?? STATE_LABEL[status.state]}</Text>
    </View>
  );
}

/** onOpen: runs before the source page opens (the Sources sheet closes itself). */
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

/** A source item as a cover card, for the two-column feeds on Discover and the source page. */
export function SourceItemCard({ item, width }: { item: SourceItem; width: number }) {
  const m = useMembership(item);
  const meta = [item.year, item.formats[0]?.toUpperCase(), item.size ? size(item.size) : null, torrentMeta(item)].filter(Boolean).join(" · ");
  return (
    <Press onPress={() => router.push(itemHref(item.sourceId, item.id))} label={item.title} scale={0.97} style={{ width }}>
      <View>
        <Cover url={item.coverUrl} title={item.title} width={width} radius={8} />
        {item.rank ? <RankBadge rank={item.rank} /> : null}
        {m.inLibrary || m.inStore ? (
          <View style={{ position: "absolute", left: item.rank ? 34 : 6, top: 6 }}><MembershipTag inLibrary={!!m.inLibrary} /></View>
        ) : null}
        {item.latestChapter ? (
          <View style={{ position: "absolute", left: 0, right: 0, bottom: 0, backgroundColor: "rgba(0,0,0,0.55)", borderBottomLeftRadius: 8, borderBottomRightRadius: 8, paddingHorizontal: 7, paddingVertical: 3 }}>
            <Text style={{ color: "#fff", fontSize: 11, fontWeight: "600" }} numberOfLines={1}>更新到 {item.latestChapter}</Text>
          </View>
        ) : null}
      </View>
      <Text style={{ fontSize: 14, fontWeight: "600", color: colors.text, marginTop: 7, lineHeight: 19 }} numberOfLines={2}>{item.title}</Text>
      {item.authors.length ? <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 2 }} numberOfLines={1}>{item.authors.join("、")}</Text> : null}
      {item.rating ? <RatingText rating={item.rating} /> : null}
      {meta ? <Text style={{ fontSize: 11, color: colors.textFaint, marginTop: 2 }} numberOfLines={1}>{meta}</Text> : null}
    </Press>
  );
}

/** The place in a ranking, on a cover's top-left corner (1–3 highlighted). */
export function RankBadge({ rank }: { rank: number }) {
  const top = rank <= 3;
  return (
    <View style={{ position: "absolute", left: 6, top: 6, minWidth: 24, height: 22, paddingHorizontal: 6, borderRadius: 11, alignItems: "center", justifyContent: "center", backgroundColor: top ? colors.warning : "rgba(0,0,0,0.55)" }}>
      <Text style={{ color: "#fff", fontSize: 12, fontWeight: "800" }}>{rank}</Text>
    </View>
  );
}

/** A site's rating as the server words it (e.g. "Douban ★ 8.9", "recommendation 93%"). */
export function RatingText({ rating, count, size = 12 }: { rating: NonNullable<SourceItem["rating"]>; count?: boolean; size?: number }) {
  return (
    <Text style={{ fontSize: size, color: colors.warning, fontWeight: "700", marginTop: 2 }} numberOfLines={1}>
      {rating.text}
      {count && rating.count ? <Text style={{ color: colors.textFaint, fontWeight: "400" }}> · {rating.count} 人评价</Text> : null}
    </Text>
  );
}

/** Splits items into `cols` columns by running height, so the cards pack tight (a waterfall, not ragged rows). */
export function SourceItemGrid({ items, cols: n, tile, gap = 14 }: { items: SourceItem[]; cols: number; tile: number; gap?: number }) {
  const cols: SourceItem[][] = Array.from({ length: n }, () => []);
  const h: number[] = Array(n).fill(0);
  const perLine = Math.max(4, Math.floor(tile / 14)); // characters of a 14 pt title per line
  for (const it of items) {
    const c = h.indexOf(Math.min(...h));
    cols[c].push(it);
    // cover + title (1–2 lines) + author + meta, enough to balance the columns
    h[c] += tile * 1.5 + 7 + (it.title.length > perLine ? 38 : 19) + (it.authors.length ? 16 : 0) + (it.rating ? 16 : 0) + 15 + gap;
  }
  return (
    <View style={{ flexDirection: "row", gap, alignItems: "flex-start" }}>
      {cols.map((col, i) => (
        <View key={i} style={{ gap: 20 }}>{col.map((it) => <SourceItemCard key={it.id} item={it} width={tile} />)}</View>
      ))}
    </View>
  );
}

/** The "in library" or "on the server" badge (on the server: one tap on the item adds it). */
export function MembershipTag({ inLibrary }: { inLibrary: boolean }) {
  return inLibrary ? <Tag solid color={colors.success} text="已在书库" /> : <Tag solid color={colors.primary} text="服务器已有" />;
}

/** The row's own action: "add to library" for a book on the server, then "open". */
function RowAction({ item }: { item: SourceItem }) {
  const m = useMembership(item);
  const [busy, setBusy] = useState(false);
  if (m.inStore) {
    const store = m.inStore;
    return <PillButton small icon="add" label="加入书库" loading={busy} onPress={() => { setBusy(true); void addToLibrary(item, store).finally(() => setBusy(false)); }} />;
  }
  if (m.inLibrary && !item.inLibrary) {
    const l = m.inLibrary;
    return <PillButton small variant="soft" label="打开" onPress={() => openInLibrary(l)} />;
  }
  return null;
}

export function SourceItemRow({ item }: { item: SourceItem }) {
  const m = useMembership(item);
  const meta = [item.authors.join("、"), item.year, item.language, item.publisher].filter(Boolean).join(" · ");
  return (
    <Press onPress={() => router.push(itemHref(item.sourceId, item.id))} label={item.title} scale={0.98} style={{ flexDirection: "row", gap: 12, paddingVertical: 9 }}>
      <Cover url={item.coverUrl} title={item.title} width={56} radius={6} />
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }} numberOfLines={2}>{item.title}</Text>
        {meta ? <Text style={{ fontSize: 12, color: colors.textSoft }} numberOfLines={1}>{meta}</Text> : null}
        {item.rating ? <RatingText rating={item.rating} /> : null}
        <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 5, alignItems: "center" }}>
          {m.inLibrary || m.inStore ? <MembershipTag inLibrary={!!m.inLibrary} /> : null}
          {item.formats.slice(0, 3).map((f) => <Tag key={f} text={f.toUpperCase()} color={colors.textSoft} />)}
          {item.size ? <Text style={{ fontSize: 12, color: colors.textFaint }}>{size(item.size)}</Text> : null}
          {item.latestChapter ? <Text style={{ fontSize: 12, color: colors.textFaint }} numberOfLines={1}>更新到 {item.latestChapter}</Text> : null}
          {item.torrent ? <Text style={{ fontSize: 12, color: item.torrent.seeders > 0 ? colors.success : colors.textFaint }} numberOfLines={1}>{torrentMeta(item)}</Text> : null}
        </View>
      </View>
      <View style={{ justifyContent: "center" }}><RowAction item={item} /></View>
    </Press>
  );
}

/** Seeders N · indexer, for BitTorrent results (they have no cover, so lists show them as rows). */
export function torrentMeta(item: SourceItem): string | null {
  return item.torrent ? `做种 ${item.torrent.seeders} · ${item.torrent.indexer}` : null;
}
