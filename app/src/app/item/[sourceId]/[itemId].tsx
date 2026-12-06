// A source item, the same interaction as the web page (docs/DESIGN.md §7 "Source item page"): reading comes first.
// Comics: Start reading / Continue reading (the chapter last opened on this phone), and a tap on a chapter reads it (its library
// copy once downloaded); downloading is the secondary Download button — a sheet for all not-yet-downloaded chapters or a chapter selection, the target
// library and direct import (skip review). Ebooks cannot be read before downloading: their versions list is the main part. A download is
// one POST /api/downloads; its task shows here live (SSE).
import { useMemo, useState } from "react";
import { FlatList, Pressable, StyleSheet, Switch, Text, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Image } from "expo-image";
import { LinearGradient } from "expo-linear-gradient";
import { Cover } from "@/components/Cover";
import { TaskCard } from "@/components/TaskCard";
import { RatingText, runErrorAction } from "@/components/SourceParts";
import { FindSection, LibraryBar } from "@/components/FindParts";
import { Chip, ChipRow, ErrorState, FadeIn, PillButton, Press, Screen, Sheet, TopBar, longPressHaptic, styles, toast, toastError, useTopBarHeight } from "@/components/ui"
import { api, imgSource, type Chapter, type ErrorAction, type FindResult, type SourceDetail, type Variant } from "@/lib/api";
import { size } from "@/lib/format";
import { useQuery } from "@/lib/query";
import { addToLibrary, openInLibrary, useMembership } from "@/lib/library";
import { useLastChapter } from "@/lib/readMarks";
import { isActive, upsertTask, useSourceTasks } from "@/lib/tasks";
import { colors, fonts, radius } from "@/lib/theme";
import { Bone } from "@/components/Skeletons";

type Target = { libraryId: number | null; autoImport: boolean };

function Hero({ d, sourceName, authors }: { d: SourceDetail; sourceName: string; authors?: FindResult["authors"] }) {
  const router = useRouter();
  const meta = [d.extra.find((x) => x.label === "状态")?.value, d.year, d.language?.toUpperCase(), sourceName].filter(Boolean).join(" · ");
  const swarm = d.torrent ? [`做种 ${d.torrent.seeders} · 下载 ${d.torrent.leechers}`, d.torrent.indexer, d.size ? size(d.size) : null].filter(Boolean).join(" · ") : null;
  const bg = imgSource(d.coverUrl);
  return (
    <View style={{ paddingHorizontal: 18, paddingTop: 8 }}>
      <View style={{ position: "absolute", top: -160, left: 0, right: 0, height: 160 + 240, overflow: "hidden" }}>
        {bg ? <Image source={bg} blurRadius={40} style={{ position: "absolute", width: "100%", height: "100%", opacity: 0.45 }} contentFit="cover" /> : null}
        <LinearGradient colors={["transparent", colors.bg]} style={{ position: "absolute", left: 0, right: 0, bottom: 0, height: "70%" }} />
      </View>
      <View style={{ flexDirection: "row", gap: 16, alignItems: "flex-end" }}>
        <Cover url={d.coverUrl} title={d.title} width={112} radius={6} />
        <View style={{ flex: 1, gap: 5, paddingBottom: 2 }}>
          <Text style={{ fontFamily: fonts.display, fontSize: 22, fontWeight: "700", color: colors.text, lineHeight: 28 }} numberOfLines={3} selectable>{d.title}</Text>
          {authors?.some((a) => a.personId) ? (
            <Text style={{ fontSize: 14, color: colors.textSoft }} numberOfLines={2}>
              {authors.map((a, i) => (
                <Text key={a.name}>
                  {i ? "、" : ""}
                  {a.personId ? <Text style={{ color: colors.primary }} onPress={() => router.push(`/person/${a.personId}`)}>{a.name}</Text> : a.name}
                </Text>
              ))}
            </Text>
          ) : d.authors.length ? <Text style={{ fontSize: 14, color: colors.textSoft }} numberOfLines={2}>{d.authors.join("、")}</Text> : null}
          {d.rating ? <RatingText rating={d.rating} count size={14} /> : null}
          {meta ? <Text style={{ fontSize: 12, color: colors.textFaint }} numberOfLines={1}>{meta}</Text> : null}
          {swarm ? <Text style={{ fontSize: 12, color: colors.textFaint }} numberOfLines={1}>{swarm}</Text> : null}
        </View>
      </View>
    </View>
  );
}

function About({ d }: { d: SourceDetail }) {
  const [open, setOpen] = useState(false);
  const tags = d.tags.slice(0, open ? 30 : 8);
  if (!d.description && !d.tags.length) return null;
  return (
    <View style={{ paddingHorizontal: 18, marginTop: 18, gap: 12 }}>
      {d.description ? (
        <Pressable onPress={() => setOpen(!open)} accessibilityLabel="简介">
          <Text style={[styles.body, { color: colors.text, lineHeight: 22 }]} numberOfLines={open ? undefined : 3}>{d.description}</Text>
          <Text style={{ color: colors.primary, fontSize: 13, marginTop: 4 }}>{open ? "收起" : "展开"}</Text>
        </Pressable>
      ) : null}
      {tags.length ? (
        <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>
          {tags.map((t) => <Text key={t} style={{ fontSize: 12, color: colors.textSoft, paddingHorizontal: 9, lineHeight: 24, borderRadius: 12, overflow: "hidden", backgroundColor: colors.card }}>{t}</Text>)}
        </View>
      ) : null}
    </View>
  );
}

/** Where downloads go: the library and direct import, chosen in the download sheet. */
function TargetRows({ kind, target, setTarget }: { kind: SourceDetail["kind"]; target: Target; setTarget: (t: Target) => void }) {
  const libs = useQuery("libraries", () => api.libraries());
  const mine = (libs.data ?? []).filter((l) => l.kind === kind);
  const cur = target.libraryId ?? mine[0]?.id ?? null;
  return (
    <View style={{ gap: 12 }}>
      {mine.length > 1 ? (
        <View style={{ gap: 8 }}>
          <Text style={styles.faint}>存到</Text>
          <ChipRow style={{ marginHorizontal: -18 }}>{mine.map((l) => <Chip key={l.id} label={l.name} active={cur === l.id} onPress={() => setTarget({ ...target, libraryId: l.id })} />)}</ChipRow>
        </View>
      ) : mine.length === 1 ? <Text style={styles.faint}>存到「{mine[0].name}」</Text> : libs.data ? <Text style={[styles.faint, { color: colors.warning }]}>还没有{kind === "comic" ? "漫画" : "电子书"}书库，下载后会留在待入库</Text> : null}
      <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
        <View style={{ flex: 1 }}>
          <Text style={{ fontSize: 15, color: colors.text }}>下载后直接入库</Text>
          <Text style={styles.faint}>{target.autoImport ? "下载完成即放进书库" : "先放进待入库，确认后再入库"}</Text>
        </View>
        <Switch value={target.autoImport} onValueChange={(v) => setTarget({ ...target, autoImport: v })} trackColor={{ true: colors.primary }} accessibilityLabel="下载后直接入库" />
      </View>
    </View>
  );
}

function ChapterRow({ c, last, selecting, selected, onPress, onLongPress }: { c: Chapter; last: boolean; selecting: boolean; selected: boolean; onPress: () => void; onLongPress: () => void }) {
  const sub = [c.group, c.pages ? `${c.pages} 页` : null, c.date?.slice(0, 10)].filter(Boolean).join(" · ");
  return (
    <Pressable
      onPress={onPress}
      onLongPress={onLongPress}
      delayLongPress={350}
      accessibilityLabel={c.title}
      style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 12, paddingLeft: 18, backgroundColor: pressed ? colors.card : selected ? colors.primarySoft : "transparent" })}
    >
      {selecting ? <Ionicons name={c.downloaded ? "checkmark-done" : selected ? "checkmark-circle" : "ellipse-outline"} size={22} color={c.downloaded ? colors.textFaint : selected ? colors.primary : colors.textFaint} /> : null}
      <View style={{ flex: 1, flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 12, paddingRight: 18, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.border }}>
        <View style={{ flex: 1, gap: 3 }}>
          <Text style={{ fontSize: 15, color: last ? colors.primary : colors.text, fontWeight: last ? "600" : "400" }} numberOfLines={1}>{c.title}</Text>
          {sub || last ? <Text style={styles.faint} numberOfLines={1}>{last ? `上次读到${sub ? " · " + sub : ""}` : sub}</Text> : null}
        </View>
        {c.downloaded ? <Ionicons name="checkmark-circle" size={18} color={colors.success} accessibilityLabel="已下载" /> : null}
      </View>
    </Pressable>
  );
}

function VariantRow({ v, onDownload, busy, inStore }: { v: Variant; onDownload: () => void; busy: boolean; inStore: boolean }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 12, borderRadius: radius.md, backgroundColor: colors.card }}>
      <View style={{ width: 44, height: 44, borderRadius: 10, backgroundColor: colors.primarySoft, alignItems: "center", justifyContent: "center" }}>
        <Text style={{ fontSize: 11, fontWeight: "700", color: colors.primary }}>{v.format.toUpperCase()}</Text>
      </View>
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={styles.title} numberOfLines={1}>{v.label}</Text>
        {v.note ? <Text style={styles.faint} numberOfLines={2}>{v.note}</Text> : null}
      </View>
      <PillButton small variant={inStore ? "primary" : "soft"} icon={inStore ? "add" : "arrow-down"} label={inStore ? "加入书库" : "下载"} loading={busy} onPress={onDownload} />
    </View>
  );
}

export default function ItemPage() {
  const params = useLocalSearchParams<{ sourceId: string; itemId: string }>();
  const sourceId = decodeURIComponent(params.sourceId);
  const itemId = params.itemId;
  const router = useRouter();
  const q = useQuery(`srcitem:${sourceId}:${itemId}`, () => api.sourceItem(sourceId, itemId));
  const src = useQuery("sources", () => api.sources());
  const source = src.data?.find((s) => s.id === sourceId);
  const canRead = !!source?.caps.pages;
  const tasks = useSourceTasks(sourceId, itemId);
  const lastId = useLastChapter(sourceId, itemId);
  const [target, setTarget] = useState<Target>({ libraryId: null, autoImport: true });
  const [sheet, setSheet] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [selecting, setSelecting] = useState(false);
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [asc, setAsc] = useState(false);
  const d = q.data;
  const chapters = useMemo(() => (d ? (asc ? d.chapters : [...d.chapters].reverse()) : []), [d, asc]);
  const [opened] = useState(() => Date.now());
  const shown = tasks.filter((t) => isActive(t) || Date.parse(t.updatedAt) > opened - 30 * 60_000).slice(0, 2);
  const notDownloaded = d?.chapters.filter((c) => !c.downloaded) ?? [];
  // a recommendation index (Douban Books, Bangumi ...): no download here; "Find sources" searches the download sources
  const index = !!source?.caps.index;
  const [findQ, setFindQ] = useState<string | undefined>(undefined);
  const find = useQuery(index ? `srcfind:${sourceId}:${itemId}:${findQ ?? ""}` : null, () => api.sourceItemFind(sourceId, itemId, findQ), { staleMs: 10 * 60_000 });
  // the item's place in my library; an index item takes it from the find result when its own detail has none
  const libItem = d ? { sourceId, id: itemId, title: d.title, inLibrary: d.inLibrary ?? find.data?.inLibrary ?? null, inStore: d.inStore ?? find.data?.inStore ?? null } : null;
  const m = useMembership(libItem);
  const add = async (key: string) => {
    if (!libItem || !m.inStore) return;
    setBusy(key);
    await addToLibrary(libItem, m.inStore);
    setBusy(null);
  };
  const comic = d?.kind === "comic" && !index;

  const download = async (key: string, body: { variantId?: string; chapterIds?: string[] }, label: string) => {
    if (!d) return;
    setBusy(key);
    try {
      const t = await api.download({ sourceId, itemId, ...body, libraryId: target.libraryId ?? undefined, autoImport: target.autoImport, title: label });
      upsertTask(t);
      toast("已加入下载", t.title, { label: "查看任务", onPress: () => router.push("/tasks") });
      setSelecting(false);
      setSel(new Set());
      setSheet(false);
    } catch (e) {
      const err = e as { action?: ErrorAction };
      if (err.action) toast("未能开始下载", e instanceof Error ? e.message : String(e), { label: err.action.label, onPress: () => void runErrorAction(err.action!, { sourceId }) }, true);
      else toastError("未能开始下载", e);
    } finally {
      setBusy(null);
    }
  };

  const open = (c: Chapter) => {
    if (c.downloaded) router.push(`/read/${c.downloaded.bookId}`);
    else if (canRead) router.push({ pathname: "/read/online", params: { sourceId, itemId, chapterId: c.id, title: `${d?.title ?? ""} ${c.title}` } });
    else toast("这个来源不能在线阅读", "下载后可以阅读");
  };
  const toggle = (c: Chapter) => {
    if (c.downloaded) return;
    setSel((s) => {
      const n = new Set(s);
      if (n.has(c.id)) n.delete(c.id);
      else n.add(c.id);
      return n;
    });
  };
  const startSelect = (c?: Chapter) => {
    setSheet(false);
    setSelecting(true);
    setSel(c && !c.downloaded ? new Set([c.id]) : new Set());
  };

  // Start reading = the first chapter; Continue reading = the one last opened here
  const last = d?.chapters.find((c) => c.id === lastId);
  const next = last ?? d?.chapters[0];

  const header = d ? (
    <FadeIn>
      <Hero d={d} sourceName={source?.name ?? sourceId} authors={find.data?.authors} />
      <View style={{ flexDirection: "row", gap: 10, paddingHorizontal: 18, marginTop: 18 }}>
        {comic && next ? (
          <PillButton style={{ flex: 1 }} icon="book" label={`${last ? "继续阅读" : "开始阅读"} · ${next.title}`} onPress={() => open(next)} />
        ) : index ? null : m.inLibrary ? (
          <PillButton style={{ flex: 1 }} icon="library" label="在书库中打开" onPress={() => openInLibrary(m.inLibrary!)} />
        ) : null}
        {comic ? (
          <Press label="下载" onPress={() => setSheet(true)} style={{ width: 48, height: 48, borderRadius: 24, alignItems: "center", justifyContent: "center", backgroundColor: colors.card }}>
            <Ionicons name="arrow-down" size={21} color={colors.text} />
          </Press>
        ) : null}
        {comic && m.inLibrary?.seriesId ? (
          <Press label="书库中的系列" onPress={() => router.push(`/series/${m.inLibrary!.seriesId}`)} style={{ width: 48, height: 48, borderRadius: 24, alignItems: "center", justifyContent: "center", backgroundColor: colors.card }}>
            <Ionicons name="library-outline" size={20} color={colors.text} />
          </Press>
        ) : null}
      </View>
      {shown.length ? <View style={{ gap: 10, marginTop: 14, paddingHorizontal: 18 }}>{shown.map((t) => <TaskCard key={t.id} task={t} onSourcePage />)}</View> : null}
      {(index || (comic && m.inStore)) && libItem ? <LibraryBar item={libItem} /> : null}
      <About d={d} />

      {index ? (
        <>
          {d.extra.length ? (
            <View style={{ marginHorizontal: 18, marginTop: 18, padding: 14, gap: 8, borderRadius: radius.md, backgroundColor: colors.card }}>
              {d.extra.map((x) => (
                <View key={x.label} style={{ flexDirection: "row", gap: 12 }}>
                  <Text style={[styles.faint, { width: 84, fontSize: 14 }]}>{x.label}</Text>
                  <Text style={{ flex: 1, fontSize: 14, color: colors.text }} selectable>{x.value}</Text>
                </View>
              ))}
            </View>
          ) : null}
          <FindSection sourceId={sourceId} find={find} onQuery={setFindQ} />
        </>
      ) : !comic ? (
        <View style={{ paddingHorizontal: 18, marginTop: 24, gap: 10 }}>
          <Text style={{ fontFamily: fonts.display, fontSize: 20, fontWeight: "700", color: colors.text }}>版本</Text>
          {d.variants.map((v) => <VariantRow key={v.id} v={v} inStore={!!m.inStore} busy={busy === v.id} onDownload={() => void (m.inStore ? add(v.id) : download(v.id, { variantId: v.id }, d.title))} />)}
          {d.variants.length === 0 ? <Text style={styles.faint}>这个条目没有可下载的文件</Text> : null}
          {m.inStore ? (
            <Text style={styles.faint}>服务器上已经有这本书，加入书库不用再下载。</Text>
          ) : (
            <View style={{ marginTop: 8, padding: 14, borderRadius: radius.md, backgroundColor: colors.card }}>
              <TargetRows kind={d.kind} target={target} setTarget={setTarget} />
            </View>
          )}
        </View>
      ) : (
        <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 18, marginTop: 26, marginBottom: 4, gap: 12 }}>
          <Text style={{ flex: 1, fontFamily: fonts.display, fontSize: 20, fontWeight: "700", color: colors.text }}>{d.chapters.length} 话</Text>
          {selecting ? (
            <>
              <Pressable hitSlop={8} onPress={() => setSel(sel.size === notDownloaded.length ? new Set() : new Set(notDownloaded.map((c) => c.id)))}>
                <Text style={{ color: colors.primary, fontSize: 15 }}>{sel.size === notDownloaded.length && sel.size ? "全不选" : "全选未下载"}</Text>
              </Pressable>
              <Pressable hitSlop={8} onPress={() => { setSelecting(false); setSel(new Set()); }}>
                <Text style={{ color: colors.text, fontSize: 15, fontWeight: "600" }}>完成</Text>
              </Pressable>
            </>
          ) : (
            <Pressable hitSlop={8} onPress={() => setAsc(!asc)} style={{ flexDirection: "row", alignItems: "center", gap: 3 }}>
              <Ionicons name="swap-vertical" size={15} color={colors.textSoft} />
              <Text style={{ color: colors.textSoft, fontSize: 14 }}>{asc ? "最早在前" : "最新在前"}</Text>
            </Pressable>
          )}
        </View>
      )}
      {comic && d.chapters.length === 0 ? <Text style={[styles.faint, { paddingHorizontal: 18, paddingVertical: 12 }]}>这部漫画在来源上还没有章节</Text> : null}
    </FadeIn>
  ) : null;

  const barH = useTopBarHeight();
  return (
    <Screen>
      <TopBar transparent title="" />
      {!d ? <View style={{ height: barH }} /> : null}
      {q.error && !d ? <ErrorState back code={q.errorCode} text={q.error} action={q.errorAction} onAction={(a) => void runErrorAction(a, { sourceId, retry: q.refresh })} onRetry={() => void q.refresh()} /> : null}
      {!d && !q.error ? (
        <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18, paddingTop: 8 }}>
          <Bone width={112} height={168} />
          <View style={{ flex: 1, gap: 8, justifyContent: "flex-end" }}><Bone width="85%" height={22} /><Bone width="50%" height={14} /></View>
        </View>
      ) : null}
      {d ? (
        <FlatList
          data={comic ? chapters : []}
          keyExtractor={(c) => c.id}
          ListHeaderComponent={header ?? undefined}
          renderItem={({ item }) => (
            <ChapterRow
              c={item}
              last={item.id === lastId}
              selecting={selecting}
              selected={sel.has(item.id)}
              onPress={() => (selecting ? toggle(item) : open(item))}
              onLongPress={() => { longPressHaptic(); if (selecting) toggle(item); else startSelect(item); }}
            />
          )}
          // starts at the top of the screen: the blurred cover runs under the transparent top bar and status bar
          contentContainerStyle={{ paddingTop: barH, paddingBottom: selecting ? 120 : 60 }}
          initialNumToRender={30}
        />
      ) : null}

      {selecting && d ? (
        <View style={{ position: "absolute", left: 14, right: 14, bottom: 28, flexDirection: "row", alignItems: "center", gap: 10, padding: 10, paddingLeft: 16, borderRadius: 22, backgroundColor: colors.sheet, shadowColor: "#000", shadowOpacity: 0.15, shadowRadius: 16, shadowOffset: { width: 0, height: 6 } }}>
          <Text style={{ flex: 1, color: colors.text, fontSize: 15 }}>已选 {sel.size} 话</Text>
          <PillButton small variant="soft" icon="settings-outline" label="存到" onPress={() => setSheet(true)} />
          <PillButton small icon="arrow-down" label="下载" disabled={!sel.size} loading={busy === "sel"} onPress={() => void download("sel", { chapterIds: [...sel] }, `${d.title}（${sel.size} 话）`)} />
        </View>
      ) : null}

      {d ? (
        <Sheet visible={sheet} onClose={() => setSheet(false)} title={selecting ? "下载设置" : "下载到书库"}>
          <View style={{ gap: 18, paddingBottom: 6 }}>
            <TargetRows kind={d.kind} target={target} setTarget={setTarget} />
            {!selecting ? (
              <View style={{ gap: 10 }}>
                <PillButton icon="arrow-down" label={notDownloaded.length ? `下载全部未下载的 ${notDownloaded.length} 话` : "已全部下载"} disabled={!notDownloaded.length} loading={busy === "all"}
                  onPress={() => void download("all", { chapterIds: notDownloaded.map((c) => c.id) }, `${d.title}（${notDownloaded.length} 话）`)} />
                <PillButton variant="soft" icon="checkmark-circle-outline" label="选择章节下载" onPress={() => startSelect()} />
              </View>
            ) : <PillButton label="完成" onPress={() => setSheet(false)} />}
          </View>
        </Sheet>
      ) : null}
    </Screen>
  );
}
