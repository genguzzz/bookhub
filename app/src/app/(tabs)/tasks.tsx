// Tasks: In progress / Recent (live from SSE task.updated) and the ingest queue (pending review: approve, edit, reject, upload).
import { useState } from "react";
import { Platform, ScrollView, Text, TextInput, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import * as DocumentPicker from "expo-document-picker";
import { Cover } from "@/components/Cover";
import { TaskCard } from "@/components/TaskCard";
import { Card, Chip, ChipRow, EmptyState, ErrorBox, FadeIn, IconButton, PillButton, Pull, Segmented, Sheet, TAB_BAR_SPACE, TabHeader, Tag, confirm, styles, toast, toastError } from "@/components/ui"
import { api, type IngestItem } from "@/lib/api";
import { invalidate, mutate, useQuery } from "@/lib/query";
import { isActive, reloadTasks, upsertTask, useIngestPending, useTasks } from "@/lib/tasks";
import { reconnectEvents, useStreamState } from "@/lib/events";
import { size } from "@/lib/format";
import { colors, radius } from "@/lib/theme";
import { logger } from "@/lib/log";
import { signedInOnly } from "@/components/SignedOut";
import { IngestCardsSkeleton, TaskCardsSkeleton } from "@/components/Skeletons";
import { dockScroll } from "@/lib/dock";

const log = logger("ingest");
type View_ = "active" | "recent" | "ingest";

function StreamBanner() {
  const st = useStreamState();
  if (st === "open" || st === "off") return null;
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 10, padding: 12, borderRadius: radius.md, backgroundColor: colors.warning + "18", borderWidth: 1, borderColor: colors.warning + "44", marginBottom: 12 }}>
      <Ionicons name="cloud-offline-outline" size={18} color={colors.warning} />
      <Text style={{ flex: 1, color: colors.text, fontSize: 13 }}>{st === "connecting" ? "正在连接服务器，进度暂不更新…" : "与服务器的连接已断开，进度暂不更新"}</Text>
      {st === "down" ? <PillButton small variant="soft" label="重新连接" onPress={reconnectEvents} /> : null}
    </View>
  );
}

function IngestEdit({ item, onClose }: { item: IngestItem; onClose: () => void }) {
  const libs = useQuery("libraries", () => api.libraries());
  const [title, setTitle] = useState(item.metadata?.title ?? item.detected.title ?? "");
  const [authors, setAuthors] = useState((item.metadata?.authors ?? item.detected.authors).join("、"));
  const [series, setSeries] = useState(item.detected.series ?? "");
  const [lib, setLib] = useState(item.libraryId);
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true);
    try {
      const r = await api.updateIngest(item.id, { title: title.trim(), authors: authors.split(/[、,，]/).map((x) => x.trim()).filter(Boolean), series: series.trim() || null, libraryId: lib ?? undefined });
      mutate<IngestItem[]>("ingest", (d) => d?.map((x) => (x.id === r.id ? r : x)));
      toast("已修改入库信息", r.targetPath ?? undefined);
      onClose();
    } catch (e) {
      toastError("未能修改", e);
    } finally {
      setBusy(false);
    }
  };
  const input = (label: string, v: string, set: (s: string) => void) => (
    <View style={{ gap: 4, marginBottom: 10 }}>
      <Text style={styles.faint}>{label}</Text>
      <TextInput value={v} onChangeText={set} style={{ height: 42, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }} />
    </View>
  );
  return (
    <Sheet visible onClose={onClose} title="修改入库信息" scroll right={<PillButton small label="保存" loading={busy} onPress={() => void save()} />}>
      {input("书名", title, setTitle)}
      {input("作者（用顿号分隔）", authors, setAuthors)}
      {input("系列", series, setSeries)}
      <Text style={[styles.faint, { marginBottom: 6 }]}>存到</Text>
      <ChipRow style={{ marginHorizontal: -18 }}>{libs.data?.map((l) => <Chip key={l.id} label={l.name} active={lib === l.id} onPress={() => setLib(l.id)} />)}</ChipRow>
    </Sheet>
  );
}

function IngestCard({ item, libName, onEdit }: { item: IngestItem; libName: string | null; onEdit: () => void }) {
  const [busy, setBusy] = useState<string | null>(null);
  const title = item.metadata?.title ?? item.detected.title ?? item.filename;
  const authors = (item.metadata?.authors ?? item.detected.authors).join("、");
  const done = (id: number) => mutate<IngestItem[]>("ingest", (d) => d?.filter((x) => x.id !== id));
  const approve = async (addAsFormatOf?: number) => {
    setBusy("approve");
    try {
      upsertTask(await api.approveIngest(item.id, addAsFormatOf ? { addAsFormatOf } : {}));
      done(item.id);
      toast("正在入库", title);
    } catch (e) {
      toastError("未能入库", e);
    } finally {
      setBusy(null);
    }
  };
  const reject = () =>
    confirm("放弃入库", `《${title}》的文件会被删除。`, "放弃并删除", async () => {
      setBusy("reject");
      try {
        await api.rejectIngest(item.id);
        done(item.id);
        toast("已放弃", title);
      } catch (e) {
        toastError("未能放弃", e);
      } finally {
        setBusy(null);
      }
    }, true);
  return (
    <Card style={{ gap: 10 }}>
      <View style={{ flexDirection: "row", gap: 12 }}>
        <Cover url={item.coverUrl} title={title} width={54} radius={5} />
        <View style={{ flex: 1, gap: 3 }}>
          <Text style={styles.title} numberOfLines={2}>{title}</Text>
          {authors ? <Text style={styles.body} numberOfLines={1}>{authors}</Text> : null}
          <View style={{ flexDirection: "row", gap: 6, alignItems: "center", flexWrap: "wrap" }}>
            <Tag text={item.format.toUpperCase()} color={colors.textSoft} />
            <Text style={styles.faint}>{size(item.size)} · {item.origin === "download" ? "下载" : item.origin === "upload" ? "上传" : "收件夹"}</Text>
          </View>
          <Text style={styles.faint} numberOfLines={2}>{libName ? `存到「${libName}」` : "未选书库"}{item.targetPath ? ` · ${item.targetPath}` : ""}</Text>
        </View>
      </View>
      {item.duplicateOf ? (
        <View style={{ flexDirection: "row", gap: 6, alignItems: "center", padding: 8, borderRadius: 8, backgroundColor: colors.warning + "18" }}>
          <Ionicons name="copy-outline" size={15} color={colors.warning} />
          <Text style={{ flex: 1, fontSize: 13, color: colors.text }}>书库里已有《{item.duplicateOf.title}》</Text>
        </View>
      ) : null}
      {item.message ? <Text style={[styles.faint, { color: item.status === "failed" ? colors.danger : colors.textFaint }]}>{item.message}</Text> : null}
      <View style={{ flexDirection: "row", gap: 8, flexWrap: "wrap" }}>
        {item.status === "failed" ? null : <PillButton small icon="checkmark" label="入库" loading={busy === "approve"} disabled={!item.libraryId} onPress={() => void approve()} />}
        {item.duplicateOf && item.status !== "failed" ? <PillButton small variant="soft" label="作为新格式加入" onPress={() => void approve(item.duplicateOf!.bookId)} /> : null}
        {item.status === "failed" ? null : <PillButton small variant="soft" icon="create-outline" label="修改" onPress={onEdit} />}
        <PillButton small variant="ghost" icon="close" label="放弃" loading={busy === "reject"} onPress={reject} />
      </View>
    </Card>
  );
}

async function upload() {
  const r = await DocumentPicker.getDocumentAsync({ multiple: true, copyToCacheDirectory: true });
  if (r.canceled) return;
  const fd = new FormData();
  for (const a of r.assets) {
    if (Platform.OS === "web" && a.file) fd.append("file", a.file, a.name);
    else fd.append("file", { uri: a.uri, name: a.name, type: a.mimeType ?? "application/octet-stream" } as unknown as Blob);
  }
  toast("正在上传", `${r.assets.length} 个文件`);
  try {
    const items = await api.uploadIngest(fd);
    const failed = items.filter((x) => x.status === "failed");
    log.info("uploaded", { count: items.length, failed: failed.length });
    invalidate("ingest");
    if (failed.length) toast(`${failed.length} 个文件未能识别`, failed.map((x) => `${x.filename}：${x.message ?? "不是支持的格式"}`).join("\n"), undefined, true);
    else toast("已上传", `${items.length} 个文件，需要确认的在 待入库`);
  } catch (e) {
    log.warn("upload failed", e);
    toastError("未能上传", e);
  }
}

function Tasks() {
  const params = useLocalSearchParams<{ view?: string }>();
  const router = useRouter();
  const [view, setView] = useState<View_>(params.view === "ingest" ? "ingest" : "active");
  const [lastParam, setLastParam] = useState(params.view);
  if (params.view !== lastParam) {
    setLastParam(params.view);
    if (params.view === "ingest") setView("ingest");
  }
  const { tasks, state, error } = useTasks();
  const pending = useIngestPending();
  const ingest = useQuery(view === "ingest" ? "ingest" : null, () => api.ingestQueue());
  const libs = useQuery("libraries", () => api.libraries());
  const [editing, setEditing] = useState<IngestItem | null>(null);
  const active = tasks.filter(isActive);
  const recent = tasks.filter((t) => !isActive(t));
  const list = view === "active" ? active : recent;

  const clear = () =>
    confirm("清除记录", "已完成、失败和已取消的任务记录会被删除，失败下载留下的临时文件也会删除。", "清除", async () => {
      try {
        await api.clearTasks();
        await reloadTasks();
        toast("已清除任务记录");
      } catch (e) {
        toastError("未能清除", e);
      }
    }, true);

  return (
    <ScrollView {...dockScroll} style={{ flex: 1 }} contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }} refreshControl={<Pull onRefresh={() => (view === "ingest" ? ingest.refresh() : reloadTasks())} />}>
      <TabHeader
        title="任务"
        right={
          view === "ingest" ? <IconButton name="cloud-upload-outline" label="上传文件" onPress={() => void upload()} />
          : view === "recent" && recent.length ? <IconButton name="trash-outline" label="清除记录" onPress={clear} />
          : null
        }
      />
      <View style={{ paddingHorizontal: 18 }}>
        <Segmented
          style={{ marginBottom: 14 }}
          value={view}
          onChange={setView}
          options={[{ value: "active", label: active.length ? `进行中 ${active.length}` : "进行中" }, { value: "recent", label: "最近" }, { value: "ingest", label: pending ? `待入库 ${pending}` : "待入库" }]}
        />
        <StreamBanner />
        {view !== "ingest" ? (
          <>
            {state === "error" ? <ErrorBox style={{ margin: 0, marginBottom: 12 }} text={error ?? "未能加载任务"} onRetry={() => void reloadTasks()} /> : null}
            {state === "loading" ? <TaskCardsSkeleton n={2} /> : null}
            {state === "ok" && list.length === 0 ? (
              <EmptyState
                icon={view === "active" ? "cloud-done-outline" : "time-outline"}
                text={view === "active" ? "没有正在进行的任务。去 发现 找书，下载会在这里显示进度。" : "最近 7 天没有任务"}
                action={view === "active" ? <PillButton small icon="compass-outline" label="去发现" onPress={() => router.push("/discover")} /> : undefined}
              />
            ) : null}
            <View style={{ gap: 12 }}>{list.map((t, i) => <FadeIn key={t.id} delay={Math.min(i, 6) * 30}><TaskCard task={t} /></FadeIn>)}</View>
          </>
        ) : (
          <>
            {ingest.error && !ingest.data ? <ErrorBox style={{ margin: 0 }} text={ingest.error} onRetry={() => void ingest.refresh()} /> : null}
            {!ingest.data && !ingest.error ? <IngestCardsSkeleton /> : null}
            {ingest.data?.length === 0 ? (
              <EmptyState icon="file-tray-outline" text="没有等待入库的文件。关闭了「直接入库」的下载、上传的文件和收件夹里的文件会先放在这里。" action={<PillButton small icon="cloud-upload-outline" label="上传文件" onPress={() => void upload()} />} />
            ) : null}
            <View style={{ gap: 12 }}>
              {ingest.data?.map((it) => <IngestCard key={it.id} item={it} libName={libs.data?.find((l) => l.id === it.libraryId)?.name ?? null} onEdit={() => setEditing(it)} />)}
            </View>
          </>
        )}
      </View>
      {editing ? <IngestEdit item={editing} onClose={() => setEditing(null)} /> : null}
    </ScrollView>
  );
}

export default signedInOnly("任务", "登录书库服务器后可以查看下载和入库任务。", Tasks);
