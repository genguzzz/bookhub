// Library search (GET /api/search): title, series, people, tags, ISBN and pinyin, as you type.
import { useEffect, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Text, TextInput, View } from "react-native";
import { useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { BookRow, SeriesTile } from "@/components/BookCards";
import { EmptyState, ErrorBox, FadeIn, ListItem, PillButton, Screen, SectionTitle, tap } from "@/components/ui";
import { api } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";

export default function Search() {
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  useEffect(() => {
    const t = setTimeout(() => setQ(text.trim()), 250);
    return () => clearTimeout(t);
  }, [text]);
  const r = useQuery(q ? `search:${q}` : null, () => api.search(q, { limit: 30 }), { staleMs: 60_000 });
  const d = r.data;
  const empty = d && !d.books.length && !d.series.length && !d.persons.length;
  return (
    <Screen>
      <View style={{ paddingTop: insets.top + 8, paddingHorizontal: 16, paddingBottom: 10, flexDirection: "row", alignItems: "center", gap: 10 }}>
        <View style={{ flex: 1, flexDirection: "row", alignItems: "center", gap: 8, height: 42, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted }}>
          <Ionicons name="search" size={17} color={colors.textFaint} />
          <TextInput autoFocus value={text} onChangeText={setText} placeholder="书名、作者、系列、ISBN 或拼音" placeholderTextColor={colors.textFaint} returnKeyType="search" style={{ flex: 1, color: colors.text, fontSize: 16, height: "100%" }} accessibilityLabel="搜索书库" />
          {r.loading ? <ActivityIndicator size="small" color={colors.textFaint} /> : text ? <Pressable hitSlop={8} onPress={() => { tap(); setText(""); }}><Ionicons name="close-circle" size={17} color={colors.textFaint} /></Pressable> : null}
        </View>
        <Pressable hitSlop={8} onPress={() => { tap(); router.back(); }}><Text style={{ color: colors.primary, fontSize: 16 }}>取消</Text></Pressable>
      </View>
      <ScrollView keyboardDismissMode="on-drag" keyboardShouldPersistTaps="handled" contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: insets.bottom + 40 }}>
        {r.error ? <ErrorBox style={{ marginHorizontal: 0 }} text={r.error} onRetry={() => void r.refresh()} /> : null}
        {empty ? (
          <EmptyState icon="search-outline" text={`书库里没有找到「${q}」`} action={<PillButton small icon="globe-outline" label="去网上找" onPress={() => router.push({ pathname: "/discover", params: { q } })} />} />
        ) : null}
        {d ? (
          <FadeIn key={q}>
            {d.series.length ? (
              <>
                <SectionTitle title="系列" />
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: 12 }}>
                  {d.series.map((s) => <SeriesTile key={s.id} series={s} width={96} />)}
                </ScrollView>
              </>
            ) : null}
            {d.persons.length ? (
              <>
                <SectionTitle title="作者" />
                <View style={{ borderRadius: radius.md, overflow: "hidden", backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border }}>
                  {d.persons.map((p, i) => <ListItem key={p.id} icon="person-outline" title={p.name} detail={`${p.bookCount} 本`} onPress={() => router.push(`/person/${p.id}`)} last={i === d.persons.length - 1} />)}
                </View>
              </>
            ) : null}
            {d.books.length ? (
              <>
                <SectionTitle title="书" />
                {d.books.map((b) => <BookRow key={b.id} book={b} />)}
              </>
            ) : null}
          </FadeIn>
        ) : null}
      </ScrollView>
    </Screen>
  );
}
