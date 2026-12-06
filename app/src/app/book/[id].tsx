// Book page: immersive cover header (zoom transition target from the tapped card), actions at the top
// (Read / Download to this phone / More: remove from my library, and for admins edit, match, refresh and trash), then description, files, details, notes and where it came from.
import { useState } from "react";
import { ActivityIndicator, ScrollView, Text, TextInput, useWindowDimensions, View } from "react-native";
import { Link, useLocalSearchParams, useRouter } from "expo-router";
import { Image } from "expo-image";
import { LinearGradient } from "expo-linear-gradient";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "@/components/Cover";
import { ActionSheet, type SheetAction } from "@/components/ActionSheet";
import { bookActions } from "@/components/BookMenu";
import { ShareSheet } from "@/components/ShareSheet";
import { Chip, ErrorBox, ErrorState, FadeIn, Group, ListItem, PillButton, Press, ProgressBar, Row, Screen, SectionTitle, Sheet, TopBar, styles, toast, toastError, useTopBarHeight } from "@/components/ui"
import { api, coverSource, type Book, type Candidate, type MetadataField, type ProviderResult } from "@/lib/api";
import { invalidate, mutate, useQuery } from "@/lib/query";
import { bookMeta, cacheSupported, canCache, cancelDownload, download, removeBook, useCachedBook } from "@/lib/bookCache";
import { ROLE_LABEL, ago, date, pct, size } from "@/lib/format";
import { colors, radius } from "@/lib/theme";
import { useSettings } from "@/lib/settings";
import { Bone } from "@/components/Skeletons";

function Hero({ book }: { book: Book }) {
  const { width } = useWindowDimensions();
  const router = useRouter();
  const bg = coverSource(book.cover, 160);
  const cw = Math.min(150, width * 0.38);
  return (
    <View style={{ alignItems: "center", paddingTop: 4 }}>
      <View style={{ position: "absolute", top: -200, left: 0, right: 0, height: 200 + cw * 1.5 + 40, overflow: "hidden" }}>
        {bg ? <Image source={bg} blurRadius={40} style={{ position: "absolute", width: "100%", height: "100%", opacity: 0.6 }} contentFit="cover" /> : <View style={{ flex: 1, backgroundColor: book.cover?.color ?? colors.primarySoft, opacity: 0.4 }} />}
        <LinearGradient colors={["transparent", colors.bg]} style={{ position: "absolute", left: 0, right: 0, bottom: 0, height: "60%" }} />
      </View>
      <Link.AppleZoomTarget>
        <View style={{ borderRadius: 10, shadowColor: "#000", shadowOpacity: 0.3, shadowRadius: 18, shadowOffset: { width: 0, height: 10 } }}>
          <Cover cover={book.cover} title={book.title} width={cw} radius={10} size={640} />
        </View>
      </Link.AppleZoomTarget>
      <FadeIn style={{ alignItems: "center", paddingHorizontal: 24, marginTop: 16, gap: 4 }}>
        <Text style={[styles.h2, { textAlign: "center" }]} selectable>{book.title}</Text>
        {book.subtitle ? <Text style={[styles.body, { textAlign: "center" }]}>{book.subtitle}</Text> : null}
        <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "center", gap: 6, marginTop: 4 }}>
          {book.authors.map((a) => (
            <Text key={a.id} onPress={() => { router.push(`/person/${a.id}`); }} style={{ fontSize: 15, color: colors.primary, fontWeight: "600" }}>{a.name}</Text>
          ))}
        </View>
        {book.series ? (
          <Text onPress={() => { router.push(`/series/${book.series!.id}`); }} style={{ fontSize: 13, color: colors.textSoft, marginTop: 2 }}>
            {book.series.name}{book.series.index !== null ? ` · 第 ${book.series.index} 卷` : ""} ›
          </Text>
        ) : null}
        {book.rating != null || book.genres?.length || book.publishedDate ? (
          <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "center", alignItems: "center", gap: 6, marginTop: 8 }}>
            {book.rating != null ? (
              <View style={{ flexDirection: "row", alignItems: "center", gap: 3, paddingHorizontal: 8, height: 24, borderRadius: 12, backgroundColor: colors.card }}>
                <Ionicons name="star" size={12} color={colors.primary} />
                <Text style={{ fontSize: 13, fontWeight: "600", color: colors.text, fontVariant: ["tabular-nums"] }}>{book.rating.toFixed(1)}</Text>
                {book.ratingSource === "douban" ? <Text style={{ fontSize: 11, color: colors.textSoft }}>豆瓣</Text> : null}
              </View>
            ) : null}
            {(book.genres ?? []).map((g) => (
              <Text key={g} onPress={() => router.navigate({ pathname: "/library", params: { kind: book.kind, genre: g } })} style={{ fontSize: 13, color: colors.primary, paddingHorizontal: 8, lineHeight: 24, borderRadius: 12, overflow: "hidden", backgroundColor: colors.primarySoft }}>{g}</Text>
            ))}
            {book.publishedDate ? <Text style={{ fontSize: 13, color: colors.textSoft }}>{book.publishedDate.slice(0, 4)} 年</Text> : null}
          </View>
        ) : null}
      </FadeIn>
    </View>
  );
}

function HeroSkeleton() {
  return (
    <View style={{ alignItems: "center", gap: 12, paddingTop: 4 }}>
      <Bone width={140} height={210} />
      <Bone width={200} height={22} />
      <Bone width={120} height={14} />
    </View>
  );
}

function OfflineButton({ book }: { book: Book }) {
  const { entry, pinned, progress } = useCachedBook(book.id);
  const file = book.files.find(canCache);
  if (!cacheSupported || !file) return null;
  if (progress) {
    return (
      <Press onPress={() => cancelDownload(book.id)} label="取消下载" style={{ width: 48, height: 48, borderRadius: 24, alignItems: "center", justifyContent: "center", backgroundColor: colors.cardMuted }}>
        <Text style={{ fontSize: 11, fontWeight: "700", color: colors.primary }}>{progress.total ? pct(progress.done / progress.total) : "…"}</Text>
      </Press>
    );
  }
  return (
    <Press
      label={pinned ? "已下载到本机" : "下载到本机"}
      onPress={() => {
        if (pinned && entry) {
          toast("已在本机", `${size(entry.size)} · 没有网络时也能读`, { label: "删除本机副本", onPress: () => { removeBook(book.id); toast("已删除本机副本"); } });
          return;
        }
        void download(bookMeta(book), file, { pin: true }).then(() => toast("已下载到本机", book.title), (e: unknown) => toastError("未能下载到本机", e));
      }}
      style={{ width: 48, height: 48, borderRadius: 24, alignItems: "center", justifyContent: "center", backgroundColor: colors.cardMuted }}
    >
      <Ionicons name={pinned ? "checkmark-circle" : "arrow-down-circle-outline"} size={24} color={pinned ? colors.success : colors.text} />
    </Press>
  );
}

const FIELD_LABEL: Record<MetadataField, string> = { title: "书名", subtitle: "副标题", authors: "作者", description: "简介", publisher: "出版社", publishedDate: "出版日期", isbn: "ISBN", series: "系列", tags: "标签", cover: "封面", language: "语言" };

function MetadataSheet({ book, visible, onClose }: { book: Book; visible: boolean; onClose: () => void }) {
  const [query, setQuery] = useState(book.title);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<ProviderResult[] | null>(null);
  const [applying, setApplying] = useState<string | null>(null);
  const search = async () => {
    setBusy(true);
    try {
      setResults((await api.metadataSearch(book.id, { query })).results);
    } catch (e) {
      toastError("未能搜索元数据", e);
    } finally {
      setBusy(false);
    }
  };
  const apply = async (c: Candidate) => {
    const fields = (Object.keys(FIELD_LABEL) as MetadataField[]).filter((f) => !book.lockedFields.includes(f));
    setApplying(c.provider + c.id);
    try {
      const b = await api.metadataApply(book.id, { provider: c.provider, candidateId: c.id, fields });
      mutate<Book>(`book:${book.id}`, () => b);
      invalidate("home");
      invalidate("books");
      toast("已更新书籍信息", `来自 ${c.provider}`);
      onClose();
    } catch (e) {
      toastError("未能更新书籍信息", e);
    } finally {
      setApplying(null);
    }
  };
  return (
    <Sheet visible={visible} onClose={onClose} title="匹配元数据" scroll>
      <Text style={[styles.faint, { marginBottom: 10 }]}>从各个数据源查找这本书，选中的结果会覆盖未锁定的字段（手动改过的字段已锁定）。</Text>
      <View style={{ flexDirection: "row", gap: 8, marginBottom: 12 }}>
        <TextInput value={query} onChangeText={setQuery} onSubmitEditing={() => void search()} returnKeyType="search" placeholder="书名、作者或 ISBN" placeholderTextColor={colors.textFaint} style={{ flex: 1, height: 42, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
        <PillButton small label="搜索" icon="search" loading={busy} onPress={() => void search()} />
      </View>
      {results?.map((r) => (
        <View key={r.provider} style={{ marginBottom: 12 }}>
          <Text style={[styles.title, { marginBottom: 6 }]}>{r.providerName}</Text>
          {!r.ok ? <Text style={{ color: colors.danger, fontSize: 13 }}>{r.error ?? "未能查询"}</Text> : r.candidates.length === 0 ? <Text style={styles.faint}>没有结果</Text> : null}
          {r.candidates.map((c) => (
            <Press key={c.id} onPress={() => void apply(c)} disabled={!!applying} style={{ flexDirection: "row", gap: 10, padding: 10, borderRadius: radius.md, backgroundColor: colors.card, marginBottom: 6 }}>
              <Cover url={c.coverUrl} title={c.title} width={44} radius={4} />
              <View style={{ flex: 1, gap: 2 }}>
                <Text style={styles.title} numberOfLines={2}>{c.title}</Text>
                <Text style={styles.faint} numberOfLines={1}>{[c.authors.join("、"), c.publisher, c.publishedDate].filter(Boolean).join(" · ")}</Text>
                <Text style={[styles.faint, { color: colors.primary }]}>匹配度 {pct(c.score)}</Text>
              </View>
              {applying === c.provider + c.id ? <ActivityIndicator color={colors.primary} /> : null}
            </Press>
          ))}
        </View>
      ))}
    </Sheet>
  );
}

function EditSheet({ book, visible, onClose }: { book: Book; visible: boolean; onClose: () => void }) {
  const [title, setTitle] = useState(book.title);
  const [auth, setAuth] = useState(book.authors.map((a) => a.name).join("、"));
  const [series, setSeries] = useState(book.series?.name ?? "");
  const [index, setIndex] = useState(book.series?.index?.toString() ?? "");
  const [tags, setTags] = useState(book.tags.join("、"));
  const [desc, setDesc] = useState(book.description ?? "");
  const [busy, setBusy] = useState(false);
  const split = (s: string) => s.split(/[、,，;；]/).map((x) => x.trim()).filter(Boolean);
  const save = async () => {
    setBusy(true);
    try {
      const b = await api.updateBook(book.id, {
        title: title.trim(), authors: split(auth), seriesName: series.trim() || null, seriesIndex: index.trim() ? Number(index) : null, tags: split(tags), description: desc.trim() || null,
      });
      mutate<Book>(`book:${book.id}`, () => b);
      invalidate("home");
      invalidate("books");
      toast("已保存", "改过的字段已锁定，刷新元数据时不会被覆盖");
      onClose();
    } catch (e) {
      toastError("未能保存", e);
    } finally {
      setBusy(false);
    }
  };
  const input = (label: string, v: string, set: (s: string) => void, multi?: boolean) => (
    <View style={{ gap: 4, marginBottom: 10 }}>
      <Text style={styles.faint}>{label}</Text>
      <TextInput value={v} onChangeText={set} multiline={multi} placeholderTextColor={colors.textFaint} style={{ minHeight: multi ? 90 : 42, borderRadius: radius.md, paddingHorizontal: 12, paddingVertical: 10, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15, textAlignVertical: "top" }} />
    </View>
  );
  return (
    <Sheet visible={visible} onClose={onClose} title="编辑信息" scroll right={<PillButton small label="保存" loading={busy} onPress={() => void save()} />}>
      {input("书名", title, setTitle)}
      {input("作者（用顿号分隔）", auth, setAuth)}
      <View style={{ flexDirection: "row", gap: 10 }}>
        <View style={{ flex: 3 }}>{input("系列", series, setSeries)}</View>
        <View style={{ flex: 1 }}>{input("卷号", index, setIndex)}</View>
      </View>
      {input("标签（用顿号分隔）", tags, setTags)}
      {input("简介", desc, setDesc, true)}
    </Sheet>
  );
}

export default function BookPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const router = useRouter();
  const admin = useSettings((s) => s.userRole === "admin");
  const q = useQuery(`book:${id}`, () => api.book(id));
  const notes = useQuery(`book:${id}:notes`, () => api.annotations(id));
  const [more, setMore] = useState(false);
  const [meta, setMeta] = useState(false);
  const [edit, setEdit] = useState(false);
  const [share, setShare] = useState(false);
  const [descOpen, setDescOpen] = useState(false);
  const b = q.data;

  const read = (fileId?: number) => router.push(fileId ? `/read/${id}?fileId=${fileId}` : `/read/${id}`);
  const p = b?.progress;
  const extra: SheetAction[] = b
    ? [
        { label: "分享", icon: "share-outline", note: "生成免登录的链接，发到其他应用", run: () => { setTimeout(() => setShare(true), 350); } },
        // book data is shared by every user: editing it is for admins (docs/MULTIUSER.md §6)
        ...(admin ? [
          { label: "编辑信息", icon: "create-outline" as const, run: () => { setTimeout(() => setEdit(true), 350); } },
          { label: "匹配元数据", icon: "sparkles-outline" as const, note: "从数据源查找书名、作者、简介和封面", run: () => { setTimeout(() => setMeta(true), 350); } },
          { label: "重新读取文件信息", icon: "refresh-outline" as const, run: async () => { await api.refreshBook(id); toast("已开始刷新", "完成后页面会自动更新"); } },
        ] : []),
      ]
    : [];

  const barH = useTopBarHeight();
  return (
    <Screen>
      <TopBar transparent title="" />
      {/* the scroll view starts at the top of the screen: the blurred cover runs under the status bar */}
      <ScrollView style={{ flex: 1 }} contentContainerStyle={{ paddingTop: barH, paddingBottom: 60 }}>
        {q.error && !b ? <ErrorState back code={q.errorCode} text={q.error} onRetry={() => void q.refresh()} /> : null}
        {!b && !q.error ? <HeroSkeleton /> : null}
        {b ? (
          <>
            <Hero book={b} />
            <FadeIn delay={80} style={{ paddingHorizontal: 18 }}>
              <View style={{ flexDirection: "row", gap: 10, marginTop: 20, alignItems: "center" }}>
                <PillButton
                  style={{ flex: 1 }}
                  icon="book"
                  label={b.status === "missing" ? "文件缺失" : p?.finished ? "重新阅读" : p ? `继续阅读 · ${pct(p.percentage)}` : "开始阅读"}
                  disabled={b.status === "missing" || !b.files.length}
                  onPress={() => read()}
                />
                <OfflineButton book={b} />
                <Press label="更多" onPress={() => setMore(true)} style={{ width: 48, height: 48, borderRadius: 24, alignItems: "center", justifyContent: "center", backgroundColor: colors.cardMuted }}>
                  <Ionicons name="ellipsis-horizontal" size={22} color={colors.text} />
                </Press>
              </View>
              {p && !p.finished ? <ProgressBar value={p.percentage} style={{ marginTop: 12 }} /> : null}
              {p ? <Text style={[styles.faint, { marginTop: 6 }]}>{p.finished ? "已读完" : `已读 ${pct(p.percentage)}`} · {ago(p.updatedAt)}</Text> : null}
              {b.errorMessage ? <ErrorBox style={{ marginHorizontal: 0 }} text={b.errorMessage} /> : null}

              {b.description ? (
                <Press scale={1} onPress={() => setDescOpen(!descOpen)} style={{ marginTop: 18 }}>
                  <Text style={[styles.body, { fontSize: 15, lineHeight: 23 }]} numberOfLines={descOpen ? undefined : 5}>{b.description}</Text>
                  <Text style={{ color: colors.primary, fontSize: 13, marginTop: 4 }}>{descOpen ? "收起" : "展开"}</Text>
                </Press>
              ) : null}

              {b.tags.length ? (
                <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 8, marginTop: 14 }}>
                  {b.tags.map((t) => <Chip key={t} label={t} />)}
                </View>
              ) : null}

              {b.files.length > 1 ? (
                <>
                  <SectionTitle title="格式" />
                  <Group style={{ marginTop: 0 }}>
                    {b.files.map((f, i) => (
                      <ListItem key={f.id} icon={f.engine === "comic" ? "images-outline" : f.engine === "pdf" ? "document-outline" : "book-outline"} title={f.format.toUpperCase()} detail={f.status === "ok" ? size(f.size) : f.errorMessage ?? "文件缺失"} onPress={f.status === "ok" ? () => read(f.id) : undefined} last={i === b.files.length - 1} />
                    ))}
                  </Group>
                </>
              ) : null}

              <SectionTitle title="详细信息" />
              <View>
                {b.people.filter((x) => x.role !== "author").map((x) => <Row key={`${x.role}${x.id}`} label={ROLE_LABEL[x.role]} value={x.name} onPress={() => router.push(`/person/${x.id}`)} />)}
                <Row label="出版社" value={b.publisher} />
                <Row label="出版日期" value={b.publishedDate} />
                <Row label="ISBN" value={b.isbn} />
                <Row label="语言" value={b.language} />
                <Row label="页数" value={b.pageCount} />
                <Row label="格式" value={b.files.map((f) => `${f.format.toUpperCase()} ${size(f.size)}`).join("，")} />
                <Row label="文件" value={b.files[0]?.path} />
                <Row label="添加时间" value={date(b.addedAt)} />
                {b.collections.length ? <Row label="书单" value={b.collections.map((c) => c.name).join("、")} /> : null}
                {b.externalIds.map((x) => <Row key={x.provider} label={x.provider} value={x.value} />)}
              </View>

              {notes.data && notes.data.length ? (
                <>
                  <SectionTitle title={`笔记 · ${notes.data.length}`} />
                  <View style={{ gap: 8 }}>
                    {notes.data.slice(0, 5).map((a) => (
                      <View key={a.id} style={{ padding: 12, borderRadius: radius.md, backgroundColor: colors.card, borderLeftWidth: 3, borderLeftColor: a.kind === "bookmark" ? colors.primary : colors.warning }}>
                        <Text style={styles.body} numberOfLines={3}>{a.text ?? (a.kind === "bookmark" ? "书签" : "")}</Text>
                        {a.note ? <Text style={[styles.title, { marginTop: 4 }]} numberOfLines={3}>{a.note}</Text> : null}
                        <Text style={[styles.faint, { marginTop: 4 }]}>{a.chapter ?? ""} {ago(a.updatedAt)}</Text>
                      </View>
                    ))}
                  </View>
                </>
              ) : null}

              {b.sourceLinks.length ? (
                <>
                  <SectionTitle title="来源" />
                  <View style={{ gap: 8 }}>
                    {b.sourceLinks.map((s) => (
                      <ListItem key={s.sourceId + s.itemId} icon="globe-outline" title={s.sourceName} detail="查看来源" onPress={() => router.push(`/item/${encodeURIComponent(s.sourceId)}/${s.itemId}`)} />
                    ))}
                  </View>
                </>
              ) : null}
            </FadeIn>
            <ActionSheet visible={more} onClose={() => setMore(false)} title={b.title} actions={[...bookActions(b, { detail: true }).filter((a) => !["继续阅读", "阅读"].includes(a.label)), ...extra]} />
            {admin ? <MetadataSheet book={b} visible={meta} onClose={() => setMeta(false)} /> : null}
            {admin ? <EditSheet key={b.updatedAt} book={b} visible={edit} onClose={() => setEdit(false)} /> : null}
            <ShareSheet kind="book" targetId={b.id} title={b.title} visible={share} onClose={() => setShare(false)} />
          </>
        ) : null}
      </ScrollView>
    </Screen>
  );
}
