// One task with live progress from SSE (task.updated): steps download → verify → import → metadata → index, bytes and
// speed, the error with its action, and the explicit Cancel / Retry / Delete actions (no automatic retries).
import { useState } from "react";
import { Text, View } from "react-native";
import { router } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Card, PillButton, ProgressBar, Steps, confirm, styles, toast, toastError } from "./ui";
import { runErrorAction } from "./SourceParts";
import { api, type Task } from "@/lib/api";
import { isActive, removeTask, upsertTask } from "@/lib/tasks";
import { KIND_LABEL, STATUS_LABEL, ago, speed, taskFraction, taskProgress } from "@/lib/format";
import { colors } from "@/lib/theme";

const STATUS_ICON: Record<Task["status"], keyof typeof Ionicons.glyphMap> = { queued: "time-outline", running: "sync", done: "checkmark-circle", failed: "alert-circle", canceled: "close-circle" };

export function TaskCard({ task: t, compact, onSourcePage }: { task: Task; compact?: boolean; onSourcePage?: boolean }) {
  const [busy, setBusy] = useState<string | null>(null);
  const run = async (key: string, fn: () => Promise<unknown>, fail: string) => {
    setBusy(key);
    try {
      await fn();
    } catch (e) {
      toastError(fail, e);
    } finally {
      setBusy(null);
    }
  };
  const statusColor = t.status === "failed" ? colors.danger : t.status === "done" ? colors.success : t.status === "canceled" ? colors.textFaint : colors.primary;
  const frac = taskFraction(t);
  const book = t.result?.bookIds[0];
  return (
    <Card style={{ gap: 10 }}>
      <View style={{ flexDirection: "row", alignItems: "flex-start", gap: 10 }}>
        <Ionicons name={STATUS_ICON[t.status]} size={20} color={statusColor} style={{ marginTop: 1 }} />
        <View style={{ flex: 1, gap: 2 }}>
          <Text style={styles.title} numberOfLines={2}>{t.title}</Text>
          <Text style={styles.faint}>{KIND_LABEL[t.kind]} · {STATUS_LABEL[t.status]} · {ago(t.updatedAt)}</Text>
        </View>
      </View>
      {t.steps.length && !compact ? <Steps steps={t.steps} /> : null}
      {isActive(t) ? (
        <View style={{ gap: 6 }}>
          <ProgressBar value={frac ?? (t.status === "queued" ? 0 : null)} />
          <View style={{ flexDirection: "row" }}>
            <Text style={[styles.faint, { flex: 1 }]} numberOfLines={1}>{taskProgress(t) || (t.status === "queued" ? "排队中" : "正在处理")}</Text>
            {t.speed ? <Text style={styles.faint}>{speed(t.speed)}</Text> : null}
          </View>
        </View>
      ) : t.message && t.status !== "failed" ? <Text style={styles.faint}>{t.message}</Text> : null}
      {t.error ? <Text style={{ color: colors.danger, fontSize: 13, lineHeight: 19 }}>{t.error.message}</Text> : null}
      <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 8 }}>
        {t.status === "done" && book ? <PillButton small icon="book-outline" label="打开" onPress={() => router.push(`/book/${book}`)} /> : null}
        {t.status === "done" && !book && t.result?.ingestItemIds.length ? <PillButton small icon="file-tray-outline" label="去入库" onPress={() => router.push({ pathname: "/tasks", params: { view: "ingest" } })} /> : null}
        {t.error?.action && t.error.action.kind !== "retry" ? (
          <PillButton small label={t.error.action.label} loading={busy === "action"} onPress={() => void run("action", () => runErrorAction(t.error!.action!, { sourceId: t.source?.sourceId }), "未能处理")} />
        ) : null}
        {t.status === "failed" || t.status === "canceled" ? (
          <PillButton small variant="soft" icon="refresh" label="重试" loading={busy === "retry"} onPress={() => void run("retry", async () => { upsertTask(await api.retryTask(t.id)); toast("已重新开始", t.title); }, "未能重试")} />
        ) : null}
        {isActive(t) ? (
          <PillButton small variant="soft" icon="stop-circle-outline" label="取消" loading={busy === "cancel"} onPress={() => confirm("取消任务", t.title, "取消任务", () => void run("cancel", async () => { upsertTask(await api.cancelTask(t.id)); toast("已取消", t.title); }, "未能取消"), true)} />
        ) : (
          <PillButton small variant="ghost" icon="trash-outline" label="删除记录" loading={busy === "delete"} onPress={() => void run("delete", async () => { await api.deleteTask(t.id); removeTask(t.id); }, "未能删除")} />
        )}
        {t.source && !compact && !onSourcePage ? <PillButton small variant="ghost" icon="globe-outline" label="来源" onPress={() => router.push(`/item/${encodeURIComponent(t.source!.sourceId)}/${t.source!.itemId}`)} /> : null}
      </View>
    </Card>
  );
}
