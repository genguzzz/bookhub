// One online source: its state and actions at the top (验证 / 登录 / 检查, admin), then 搜索 (with the
// source's own filters), 浏览 (explore sections, comic sources) and 设置 (admin; passwords are never shown).
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Switch, Text, TextInput, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Chip, ChipRow, EmptyState, ErrorBox, FadeIn, MoreFooter, PillButton, Pull, Screen, Segmented, Skeleton, TopBar, styles, tap, toast, toastError } from "@/components/ui";
import { SourceItemRow, StatusDot, runErrorAction } from "@/components/SourceParts";
import { api, ApiError, type ErrorAction, type SourceInfoWithSettings, type SourcePage, type SourceSetting } from "@/lib/api";
import { invalidate, mutate, useAutoMore, useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { colors, radius } from "@/lib/theme";
import { ago } from "@/lib/format";
import { logger } from "@/lib/log";

const log = logger("source");

// Page-numbered list (source search / explore): page 1 on key change, `more()` appends the next page.
function usePages(key: string | null, fetchPage: (page: number) => Promise<SourcePage>) {
  const [state, setState] = useState<{ key: string | null; items: SourcePage["items"]; page: number; hasMore: boolean; total: number | null; loading: boolean; error: string | null; action?: ErrorAction }>({ key: null, items: [], page: 0, hasMore: false, total: null, loading: false, error: null });
  const load = useCallback(async (page: number, k: string) => {
    setState((s) => ({ ...s, key: k, loading: true, error: null, ...(page === 1 ? { items: [], page: 0 } : {}) }));
    try {
      const r = await fetchPage(page);
      setState((s) => (s.key !== k ? s : { ...s, items: page === 1 ? r.items : [...s.items, ...r.items.filter((x) => !s.items.some((y) => y.id === x.id))], page, hasMore: r.hasMore, total: r.total, loading: false }));
    } catch (e) {
      log.warn("page load failed", { key: k, page, e });
      setState((s) => (s.key !== k ? s : { ...s, loading: false, error: e instanceof Error ? e.message : String(e), action: e instanceof ApiError ? e.action : undefined }));
    }
  }, [fetchPage]);
  useEffect(() => {
    if (key) void load(1, key);
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- fetchPage follows key
  return {
    ...state,
    refresh: () => (key ? load(1, key) : Promise.resolve()),
    more: () => {
      if (key && state.hasMore && !state.loading && !state.error) void load(state.page + 1, key);
    },
    retryMore: () => key && void load(state.page + 1, key),
  };
}

function SettingsForm({ src }: { src: SourceInfoWithSettings }) {
  const [vals, setVals] = useState<Record<string, string | null>>({});
  const [busy, setBusy] = useState(false);
  const dirty = Object.keys(vals).length > 0;
  const save = async () => {
    setBusy(true);
    try {
      const info = await api.saveSourceSettings(src.id, vals);
      mutate<SourceInfoWithSettings>(`source:${src.id}`, (d) => (d ? { ...d, ...info } : d));
      invalidate(`source:${src.id}`);
      invalidate("sources");
      setVals({});
      toast("已保存来源设置", src.name);
    } catch (e) {
      toastError("未能保存", e);
    } finally {
      setBusy(false);
    }
  };
  const field = (s: SourceSetting) => {
    const v = s.key in vals ? vals[s.key] : s.value;
    const set = (x: string | null) => setVals((o) => ({ ...o, [s.key]: x }));
    if (s.type === "bool") {
      return <Switch value={v === "true"} onValueChange={(x) => { tap(); set(x ? "true" : "false"); }} trackColor={{ true: colors.primary }} />;
    }
    if (s.type === "select") {
      return <ChipRow style={{ marginHorizontal: -16 }}>{s.options?.map((o) => <Chip key={o.value} label={o.label} active={v === o.value} onPress={() => set(o.value)} />)}</ChipRow>;
    }
    return (
      <TextInput
        value={v ?? ""}
        onChangeText={set}
        secureTextEntry={s.type === "password"}
        keyboardType={s.type === "number" ? "numeric" : "default"}
        autoCapitalize="none"
        autoCorrect={false}
        placeholder={s.type === "password" ? (s.set ? "已设置，留空不修改" : "未设置") : ""}
        placeholderTextColor={colors.textFaint}
        style={{ height: 42, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, color: colors.text, fontSize: 15 }}
      />
    );
  };
  return (
    <View style={{ gap: 14 }}>
      <PillButton label="保存设置" icon="save-outline" disabled={!dirty} loading={busy} onPress={() => void save()} />
      {src.settings.length === 0 ? <Text style={styles.faint}>这个来源没有可以设置的项目</Text> : null}
      {src.settings.map((s) => (
        <View key={s.key} style={{ gap: 6 }}>
          <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between" }}>
            <Text style={styles.title}>{s.label}</Text>
            {s.type === "bool" ? field(s) : null}
            {s.type === "password" && s.set ? (
              <Pressable hitSlop={8} onPress={() => { tap(); setVals((o) => ({ ...o, [s.key]: null })); }}><Text style={{ color: colors.danger, fontSize: 13 }}>清除</Text></Pressable>
            ) : null}
          </View>
          {s.type === "bool" ? null : field(s)}
          {s.help ? <Text style={styles.faint}>{s.help}</Text> : null}
        </View>
      ))}
    </View>
  );
}

export default function SourceScreen() {
  const { sourceId: raw, q: q0 } = useLocalSearchParams<{ sourceId: string; q?: string }>();
  const id = decodeURIComponent(raw);
  const admin = useSettings((s) => s.userRole === "admin");
  const src = useQuery(`source:${id}`, () => api.source(id));
  const s = src.data;
  const [tab, setTab] = useState<"search" | "explore" | "settings">("search");
  const [text, setText] = useState(q0 ?? "");
  const [q, setQ] = useState(q0 ?? "");
  const [filters, setFilters] = useState<Record<string, string | string[]>>({});
  const [running, setRunning] = useState<string | null>(null);
  const sections = useQuery(s?.caps.explore ? `source:${id}:sections` : null, () => api.sourceSections(id));
  const [section, setSection] = useState<string | null>(null);
  const sec = section ?? sections.data?.sections[0]?.id ?? null;

  const fkey = JSON.stringify(filters);
  const search = usePages(tab === "search" && q ? `${id}|${q}|${fkey}` : null, useCallback((p: number) => api.sourceSearch(id, q, p, filters), [id, q, filters]));
  const explore = usePages(tab === "explore" && sec ? `${id}|explore|${sec}` : null, useCallback((p: number) => api.sourceExplore(id, sec ?? "", p), [id, sec]));
  const list = tab === "explore" ? explore : search;
  const auto = useAutoMore(list.more);

  const act = async (actionId: string, label: string) => {
    setRunning(actionId);
    try {
      const st = await api.sourceAction(id, actionId);
      mutate<SourceInfoWithSettings>(`source:${id}`, (d) => (d ? { ...d, status: st } : d));
      invalidate("sources");
      if (st.state === "ok") toast(`已${label}`, s?.name);
      else toast(`未能${label}`, st.message ?? undefined, undefined, true);
    } catch (e) {
      toastError(`未能${label}`, e);
    } finally {
      setRunning(null);
    }
  };
  const setEnabled = async (on: boolean) => {
    try {
      const info = await api.setSourceEnabled(id, on);
      mutate<SourceInfoWithSettings>(`source:${id}`, (d) => (d ? { ...d, ...info } : d));
      invalidate("sources");
      toast(on ? "已启用来源" : "已停用来源", s?.name);
    } catch (e) {
      toastError("未能修改", e);
    }
  };

  return (
    <Screen>
      <TopBar title={s?.name ?? ""} />
      <ScrollView {...auto} keyboardShouldPersistTaps="handled" keyboardDismissMode="on-drag" contentContainerStyle={{ paddingHorizontal: 16, paddingBottom: 60 }} refreshControl={<Pull onRefresh={() => Promise.all([src.refresh(), list.refresh()])} />}>
        {src.error && !s ? <ErrorBox style={{ marginHorizontal: 0 }} text={src.error} onRetry={() => void src.refresh()} /> : null}
        {!s && !src.error ? <Skeleton width="100%" height={110} /> : null}
        {s ? (
          <FadeIn>
            <View style={{ padding: 14, borderRadius: radius.md, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border, gap: 8 }}>
              {admin && s.status.actions.length ? (
                <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 8 }}>
                  {s.status.actions.map((a) => <PillButton key={a.id} small variant={a.destructive ? "danger" : a.id === "verify" || a.id === "login" ? "primary" : "soft"} label={a.label} loading={running === a.id} disabled={!!running && running !== a.id} onPress={() => void act(a.id, a.label)} />)}
                </View>
              ) : null}
              <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
                <View style={{ flex: 1 }}><StatusDot status={s.status} /></View>
                {admin ? <Switch value={s.enabled} onValueChange={(v) => { tap(); void setEnabled(v); }} trackColor={{ true: colors.primary }} accessibilityLabel="启用来源" /> : null}
              </View>
              {s.status.details.map((d) => (
                <View key={d.label} style={{ flexDirection: "row", gap: 10 }}>
                  <Text style={[styles.faint, { width: 84 }]}>{d.label}</Text>
                  <Text style={{ flex: 1, fontSize: 13, color: colors.text }}>{d.value}</Text>
                </View>
              ))}
              {s.status.checkedAt ? <Text style={styles.faint}>检查于 {ago(s.status.checkedAt)}{s.hosts.length ? ` · ${s.hosts.join("、")}` : ""}</Text> : null}
            </View>

            <Segmented
              style={{ marginTop: 14 }}
              value={tab}
              onChange={setTab}
              options={[
                { value: "search" as const, label: "搜索" },
                ...(s.caps.explore ? [{ value: "explore" as const, label: "浏览" }] : []),
                ...(admin ? [{ value: "settings" as const, label: "设置" }] : []),
              ]}
            />

            {tab === "settings" ? <View style={{ marginTop: 16 }}><SettingsForm key={JSON.stringify(s.settings)} src={s} /></View> : null}

            {tab === "search" ? (
              <View style={{ marginTop: 14, gap: 10 }}>
                <View style={{ flexDirection: "row", alignItems: "center", gap: 8, height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted }}>
                  <Ionicons name="search" size={17} color={colors.textFaint} />
                  <TextInput value={text} onChangeText={setText} onSubmitEditing={() => setQ(text.trim())} returnKeyType="search" placeholder={`在 ${s.name} 里搜索`} placeholderTextColor={colors.textFaint} style={{ flex: 1, fontSize: 16, color: colors.text, height: "100%" }} />
                </View>
                {s.filters.filter((f) => f.type === "select" || f.type === "multi").map((f) => (
                  <ChipRow key={f.key} style={{ marginHorizontal: -16 }}>
                    <Text style={[styles.faint, { alignSelf: "center" }]}>{f.label}</Text>
                    {f.options?.map((o) => {
                      const cur = filters[f.key];
                      const on = Array.isArray(cur) ? cur.includes(o.value) : cur === o.value;
                      return (
                        <Chip key={o.value} label={o.label} active={on} onPress={() => setFilters((x) => {
                          const n = { ...x };
                          if (f.type === "multi") {
                            const arr = Array.isArray(n[f.key]) ? [...(n[f.key] as string[])] : [];
                            n[f.key] = on ? arr.filter((v) => v !== o.value) : [...arr, o.value];
                          } else if (on) delete n[f.key];
                          else n[f.key] = o.value;
                          return n;
                        })} />
                      );
                    })}
                  </ChipRow>
                ))}
              </View>
            ) : null}

            {tab === "explore" ? (
              <ChipRow style={{ marginHorizontal: -16, marginTop: 14 }}>
                {sections.data?.sections.map((x) => <Chip key={x.id} label={x.title} active={sec === x.id} onPress={() => setSection(x.id)} />)}
              </ChipRow>
            ) : null}

            {tab !== "settings" ? (
              <View style={{ marginTop: 8 }}>
                {list.error && !list.items.length ? (
                  <ErrorBox style={{ marginHorizontal: 0 }} text={list.error} action={list.action} onAction={(a) => void runErrorAction(a, { sourceId: id, retry: list.refresh })} onRetry={() => void list.refresh()} />
                ) : null}
                {list.loading && !list.items.length ? <ActivityIndicator style={{ marginTop: 30 }} color={colors.primary} /> : null}
                {tab === "search" && !q ? <EmptyState icon="search-outline" text={`输入关键词，在 ${s.name} 里找书`} /> : null}
                {!list.loading && !list.error && list.key && list.items.length === 0 ? <EmptyState icon="file-tray-outline" text="没有找到" /> : null}
                {list.total ? <Text style={[styles.faint, { marginVertical: 6 }]}>共 {list.total} 条</Text> : null}
                {list.items.map((it) => <SourceItemRow key={it.id} item={it} />)}
                <MoreFooter show={list.items.length > 0 && (list.hasMore || (!!list.error && list.items.length > 0))} error={list.items.length ? list.error ?? undefined : undefined} onRetry={list.retryMore} />
              </View>
            ) : null}
          </FadeIn>
        ) : null}
      </ScrollView>
    </Screen>
  );
}
