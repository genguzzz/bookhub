// 书库管理 (admin): add a library (folder picker over GET /api/fs/dirs), scan, watch / auto-import switches,
// remove (files on disk are never touched).
import { useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Switch, Text, TextInput, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { ActionSheet } from "@/components/ActionSheet";
import { Card, EmptyState, ErrorBox, IconButton, PillButton, Pull, Screen, Segmented, Sheet, Skeleton, TopBar, styles, tap, toast, toastError } from "@/components/ui";
import { api, type Kind, type Library } from "@/lib/api";
import { invalidate, mutate, useQuery } from "@/lib/query";
import { ago } from "@/lib/format";
import { colors, radius } from "@/lib/theme";

function FolderPicker({ value, onPick }: { value: string; onPick: (p: string) => void }) {
  const [path, setPath] = useState<string | undefined>(value || undefined);
  const q = useQuery(`dirs:${path ?? ""}`, () => api.dirs(path), { staleMs: 5000 });
  return (
    <View style={{ borderRadius: radius.md, borderWidth: 1, borderColor: colors.border, overflow: "hidden" }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, padding: 10, backgroundColor: colors.cardMuted }}>
        <IconButton name="arrow-up" size={18} label="上一级" disabled={!q.data?.parent} onPress={() => setPath(q.data?.parent ?? undefined)} />
        <Text style={{ flex: 1, fontSize: 13, color: colors.text }} numberOfLines={1}>{q.data?.path ?? path ?? "/"}</Text>
        {q.data ? <PillButton small label="选这里" onPress={() => onPick(q.data!.path)} /> : null}
      </View>
      {q.error ? <Text style={{ padding: 10, color: colors.danger, fontSize: 13 }}>{q.error}</Text> : null}
      {q.loading && !q.data ? <ActivityIndicator style={{ padding: 14 }} color={colors.primary} /> : null}
      <ScrollView style={{ maxHeight: 220 }} nestedScrollEnabled>
        {q.data?.dirs.map((d) => (
          <Pressable key={d} onPress={() => { tap(); setPath(`${q.data!.path.replace(/\/$/, "")}/${d}`); }} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 11, paddingHorizontal: 12, borderTopWidth: 1, borderTopColor: colors.border, backgroundColor: pressed ? colors.cardMuted : "transparent" })}>
            <Ionicons name="folder-outline" size={18} color={colors.primary} />
            <Text style={{ flex: 1, color: colors.text, fontSize: 14 }} numberOfLines={1}>{d}</Text>
            <Ionicons name="chevron-forward" size={14} color={colors.textFaint} />
          </Pressable>
        ))}
        {q.data && q.data.dirs.length === 0 ? <Text style={[styles.faint, { padding: 12 }]}>没有子文件夹</Text> : null}
      </ScrollView>
    </View>
  );
}

function AddSheet({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState<Kind>("ebook");
  const [root, setRoot] = useState("");
  const [autoImport, setAutoImport] = useState(true);
  const [busy, setBusy] = useState(false);
  const create = async () => {
    setBusy(true);
    try {
      const l = await api.createLibrary({ name: name.trim(), kind, rootPath: root, watch: true, autoImport });
      mutate<Library[]>("libraries", (d) => [...(d ?? []), l]);
      invalidate("home");
      toast("已添加书库", `${l.name}，正在扫描`);
      onClose();
    } catch (e) {
      toastError("未能添加书库", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Sheet visible onClose={onClose} title="添加书库" scroll right={<PillButton small label="添加" loading={busy} disabled={!name.trim() || !root} onPress={() => void create()} />}>
      <View style={{ gap: 12 }}>
        <TextInput value={name} onChangeText={setName} placeholder="名称，如 小说、漫画" placeholderTextColor={colors.textFaint} style={{ height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
        <Segmented value={kind} onChange={setKind} options={[{ value: "ebook", label: "电子书" }, { value: "comic", label: "漫画" }]} />
        <Text style={styles.faint}>{root ? `文件夹：${root}` : "选择服务器上的文件夹"}</Text>
        <FolderPicker value={root} onPick={(p) => { setRoot(p); if (!name.trim()) setName(p.split("/").filter(Boolean).pop() ?? ""); }} />
        <View style={{ flexDirection: "row", alignItems: "center" }}>
          <Text style={[styles.body, { flex: 1 }]}>新文件直接入库（关闭时先进 待入库）</Text>
          <Switch value={autoImport} onValueChange={setAutoImport} trackColor={{ true: colors.primary }} />
        </View>
      </View>
    </Sheet>
  );
}

function LibraryCard({ l, onMore }: { l: Library; onMore: () => void }) {
  const [busy, setBusy] = useState(false);
  const update = async (patch: Partial<Pick<Library, "watch" | "autoImport">>) => {
    try {
      const n = await api.updateLibrary(l.id, patch);
      mutate<Library[]>("libraries", (d) => d?.map((x) => (x.id === n.id ? n : x)));
    } catch (e) {
      toastError("未能修改", e);
    }
  };
  const scan = async () => {
    setBusy(true);
    try {
      await api.scanLibrary(l.id);
      toast("已开始扫描", l.name);
    } catch (e) {
      toastError("未能开始扫描", e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card style={{ gap: 10 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
        <Ionicons name={l.kind === "comic" ? "albums-outline" : "book-outline"} size={22} color={colors.primary} />
        <View style={{ flex: 1 }}>
          <Text style={styles.title}>{l.name}</Text>
          <Text style={styles.faint} numberOfLines={1}>{l.rootPath}</Text>
        </View>
        <PillButton small variant="soft" icon="refresh" label="扫描" loading={busy || l.state === "scanning"} onPress={() => void scan()} />
        <IconButton name="ellipsis-horizontal" label="更多" onPress={onMore} />
      </View>
      {l.state === "watch_error" || l.state === "missing_root" ? <Text style={{ color: colors.danger, fontSize: 13 }}>{l.stateMessage ?? "需要处理"}</Text> : null}
      <Text style={styles.faint}>{l.kind === "comic" ? `${l.seriesCount} 部 · ` : ""}{l.bookCount} 本 · {l.scannedAt ? `扫描于 ${ago(l.scannedAt)}` : "还没扫描"}</Text>
      <View style={{ flexDirection: "row", alignItems: "center" }}>
        <Text style={[styles.body, { flex: 1 }]}>监听文件夹变化</Text>
        <Switch value={l.watch} onValueChange={(v) => { tap(); void update({ watch: v }); }} trackColor={{ true: colors.primary }} />
      </View>
      <View style={{ flexDirection: "row", alignItems: "center" }}>
        <Text style={[styles.body, { flex: 1 }]}>新文件直接入库</Text>
        <Switch value={l.autoImport} onValueChange={(v) => { tap(); void update({ autoImport: v }); }} trackColor={{ true: colors.primary }} />
      </View>
    </Card>
  );
}

export default function Libraries() {
  const q = useQuery("libraries", () => api.libraries());
  const [adding, setAdding] = useState(false);
  const [more, setMore] = useState<Library | null>(null);
  return (
    <Screen>
      <TopBar title="书库管理" right={<IconButton name="add" size={26} label="添加书库" onPress={() => setAdding(true)} />} />
      <ScrollView contentContainerStyle={{ padding: 18, gap: 12, paddingBottom: 40 }} refreshControl={<Pull onRefresh={() => q.refresh()} />}>
        {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
        {!q.data && !q.error ? [0, 1].map((i) => <Skeleton key={i} width="100%" height={150} />) : null}
        {q.data?.length === 0 ? <EmptyState icon="library-outline" text="还没有书库" action={<PillButton small icon="add" label="添加书库" onPress={() => setAdding(true)} />} /> : null}
        {q.data?.map((l) => <LibraryCard key={l.id} l={l} onMore={() => setMore(l)} />)}
      </ScrollView>
      {adding ? <AddSheet onClose={() => setAdding(false)} /> : null}
      {more ? (
        <ActionSheet
          visible
          onClose={() => setMore(null)}
          title={more.name}
          message={more.rootPath}
          actions={[
            { label: "完整扫描", icon: "scan-outline", note: "重新读取每个文件的信息，书多时较慢", run: async () => { await api.scanLibrary(more.id, true); toast("已开始完整扫描", more.name); } },
            {
              label: "移除书库", icon: "trash-outline", destructive: true, note: "只从书库移除，磁盘上的文件不会删除",
              confirm: { title: "移除书库", message: `「${more.name}」会从书库移除，磁盘上的文件不会删除。`, ok: "移除" },
              run: async () => { await api.deleteLibrary(more.id); mutate<Library[]>("libraries", (d) => d?.filter((x) => x.id !== more.id)); invalidate("home"); toast("已移除书库", more.name); },
            },
          ]}
        />
      ) : null}
    </Screen>
  );
}
