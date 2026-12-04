// 我的 → 反馈问题: pick what went wrong, say a few words, and (by default) attach this phone's log.
// The log goes to POST /api/logs first; the report (POST /api/feedback) carries its id. Below: earlier reports
// and how they were handled. Works for crashes too: after an abnormal exit the log is already uploaded and
// its id arrives here as ?logId=.
import { useState } from "react";
import { ScrollView, Switch, Text, TextInput, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { Card, Chip, ChipRow, EmptyState, ErrorBox, Group, ListItem, PillButton, Screen, Tag, TopBar, styles, tap, toast, toastError } from "@/components/ui";
import { api, type Feedback } from "@/lib/api";
import { uploadLogs } from "@/lib/feedback";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";


const KINDS = ["闪退崩溃", "下载失败", "打开太慢", "翻页卡顿", "文字模糊", "排版问题", "书籍信息错误", "找不到书", "界面问题", "其他"];
const STATUS = { open: { text: "待处理", color: () => colors.warning }, done: { text: "已处理", color: () => colors.success }, wontfix: { text: "不处理", color: () => colors.textSoft } };

export default function FeedbackScreen() {
  const params = useLocalSearchParams<{ logId?: string; bookId?: string; title?: string }>();
  const signedIn = !!useSettings((s) => s.token);
  const [kinds, setKinds] = useState<string[]>(params.logId ? ["闪退崩溃"] : []);
  const [text, setText] = useState("");
  const [withLog, setWithLog] = useState(true);
  const [busy, setBusy] = useState(false);
  const [uploadedId, setUploadedId] = useState<string | null>(null);
  const list = useQuery(signedIn ? "feedback:mine" : null, () => api.feedbackList(), { staleMs: 15_000 });

  const toggle = (k: string) => { tap(); setKinds((ks) => (ks.includes(k) ? ks.filter((x) => x !== k) : [...ks, k])); };

  const uploadOnly = async () => {
    setBusy(true);
    try {
      const id = await uploadLogs("手动上传");
      setUploadedId(id);
      toast("已上传日志", `编号 ${id}`);
    } catch (e) {
      toastError("未能上传日志", e);
    } finally {
      setBusy(false);
    }
  };

  const submit = async () => {
    if (!kinds.length && !text.trim()) return toast("请选择问题类型或写几句描述");
    setBusy(true);
    try {
      let logId = params.logId ?? uploadedId ?? undefined;
      if (withLog && !logId) logId = await uploadLogs("反馈问题", { kinds });
      const f = await api.createFeedback({ kinds, text, logId, bookId: params.bookId ? Number(params.bookId) : undefined, title: params.title });
      toast("已提交反馈", `编号 ${f.id}${logId ? `，日志 ${logId}` : ""}`);
      setKinds([]); setText(""); setUploadedId(null);
      list.refresh();
    } catch (e) {
      toastError("未能提交反馈", e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Screen>
      <TopBar title="反馈问题" />
      <ScrollView contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 60 }} keyboardShouldPersistTaps="handled">
        <View style={{ flexDirection: "row", gap: 10, marginBottom: 14 }}>
          <PillButton label="提交反馈" icon="paper-plane-outline" loading={busy} disabled={!signedIn} onPress={() => void submit()} />
          <PillButton variant="soft" label={uploadedId ? `已上传 ${uploadedId}` : "只上传日志"} icon="cloud-upload-outline" disabled={busy} onPress={() => void uploadOnly()} />
        </View>
        {!signedIn ? <Text style={[styles.faint, { marginBottom: 10 }]}>登录后才能提交反馈；不登录也能上传日志。</Text> : null}
        {params.logId ? <Text style={[styles.body, { marginBottom: 10 }]}>已附带上次异常退出时的日志（编号 {params.logId}）。</Text> : null}
        {params.title ? <Text style={[styles.body, { marginBottom: 10 }]}>关于：{params.title}</Text> : null}

        <Text style={styles.title}>遇到了什么问题</Text>
        <ChipRow style={{ marginTop: 8, marginBottom: 14, flexWrap: "wrap" }}>
          {KINDS.map((k) => <Chip key={k} label={k} active={kinds.includes(k)} onPress={() => toggle(k)} />)}
        </ChipRow>

        <TextInput
          value={text}
          onChangeText={setText}
          placeholder="具体是在哪个页面、点了什么、出现了什么（可选）"
          placeholderTextColor={colors.textFaint}
          multiline
          style={{ minHeight: 110, borderRadius: 14, padding: 14, backgroundColor: colors.card, color: colors.text, fontSize: 15, lineHeight: 21, textAlignVertical: "top" }}
        />

        <Group style={{ marginTop: 14 }}>
          <ListItem icon="document-text-outline" title="附带这台手机的日志" detail="最近 3 天，不含密码和令牌" right={<Switch value={withLog || !!params.logId} disabled={!!params.logId} onValueChange={(v) => { tap(); setWithLog(v); }} />} last />
        </Group>

        <Text style={[styles.title, { marginTop: 24, marginBottom: 10 }]}>我的反馈</Text>
        {list.error ? <ErrorBox text={list.error} onRetry={list.refresh} /> : null}
        {list.data && !list.data.length ? <EmptyState icon="chatbubble-ellipses-outline" text="还没有反馈。" /> : null}
        <View style={{ gap: 10 }}>
          {(list.data ?? []).map((f) => {
            const st = STATUS[f.status] ?? STATUS.open;
            return (
              <Card key={f.id} style={{ gap: 6 }}>
                <View style={{ flexDirection: "row", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                  {f.kinds.map((k) => <Tag key={k} text={k} color={colors.primary} />)}
                  <View style={{ flex: 1 }} />
                  <Tag text={st.text} color={st.color()} />
                </View>
                {f.title ? <Text style={styles.title} numberOfLines={1}>{f.title}</Text> : null}
                {f.text ? <Text style={styles.body}>{f.text}</Text> : null}
                {f.note ? <Text style={[styles.body, { color: colors.success }]}>处理说明：{f.note}</Text> : null}
                <Text style={styles.faint}>{[`编号 ${f.id}`, f.at.slice(0, 16).replace("T", " "), f.logId ? `日志 ${f.logId}` : ""].filter(Boolean).join(" · ")}</Text>
              </Card>
            );
          })}
        </View>
      </ScrollView>
    </Screen>
  );
}
