// An author's page: photo, life dates and the bio (Wikipedia, via the server's profile), their books in the library,
// and the works timeline — every known work by year (Wikidata) with the ones in the library linked; the others search Discover.
import { useMemo, useState } from "react";
import { ScrollView, Text, useWindowDimensions, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { BookTile } from "@/components/BookCards";
import { PersonAvatar } from "@/components/PersonAvatar";
import { ErrorState, FadeIn, Press, Screen, SectionTitle, TopBar, styles } from "@/components/ui"
import { api, type BookSummary, type PersonProfile } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { ROLE_LABEL } from "@/lib/format";
import { colors, fonts, radius } from "@/lib/theme";
import { Bone } from "@/components/Skeletons";

const norm = (s: string) => s.toLowerCase().replace(/[\s·・:：,，.。!！?？《》「」『』()（）\-—_]/g, "");

function lifespan(p: PersonProfile) {
  const y = (d: string | null) => (d ? d.slice(0, 4) : "");
  if (!p.born && !p.died) return "";
  return p.died ? `${y(p.born) || "?"} – ${y(p.died)}` : `生于 ${p.born!.length >= 10 ? p.born!.replace(/^(\d{4})-(\d{2})-(\d{2})$/, "$1 年 $2 月 $3 日").replace(/ 0/g, " ") : y(p.born) + " 年"}`;
}

type Entry = { year: number | null; title: string; book?: BookSummary };

/** Works by year: Wikidata's list, the library's books matched to it by title, and library books it lacks. */
function timeline(p: PersonProfile, books: BookSummary[]): Entry[] {
  const used = new Set<number>();
  const same = (title: string, k: string) => k.length >= 2 && (norm(title) === k || norm(title).startsWith(k) || k.startsWith(norm(title)));
  const out: Entry[] = p.works.map((w) => {
    const keys = [w.title, w.alt ?? ""].map(norm);
    const b = books.find((x) => !used.has(x.id) && keys.some((k) => same(x.title, k)));
    if (b) used.add(b.id);
    return { year: w.year ?? null, title: w.title, book: b };
  });
  for (const b of books) {
    if (!used.has(b.id)) out.push({ year: null, title: b.title, book: b });
  }
  return out.sort((a, b) => (a.year ?? 9999) - (b.year ?? 9999));
}

function Timeline({ entries }: { entries: Entry[] }) {
  const router = useRouter();
  const [all, setAll] = useState(false);
  const shown = all ? entries : entries.slice(0, 12);
  return (
    <View>
      {shown.map((e, i) => {
        const newYear = i === 0 || e.year !== shown[i - 1].year;
        return (
          <View key={`${e.title}${i}`} style={{ flexDirection: "row", minHeight: 40 }}>
            <Text style={{ width: 50, paddingTop: 10, fontSize: 13, fontWeight: "600", color: colors.textSoft, fontVariant: ["tabular-nums"] }}>{newYear ? (e.year ?? "年份不详") : ""}</Text>
            <View style={{ width: 18, alignItems: "center" }}>
              <View style={{ position: "absolute", top: 0, bottom: 0, width: 1.5, backgroundColor: colors.border }} />
              <View style={{ width: 9, height: 9, borderRadius: 5, marginTop: 15, backgroundColor: e.book ? colors.primary : colors.card, borderWidth: 1.5, borderColor: e.book ? colors.primary : colors.textFaint }} />
            </View>
            <Press
              scale={0.98}
              label={e.title}
              onPress={() => (e.book ? router.push(`/book/${e.book.id}`) : router.navigate({ pathname: "/discover", params: { q: e.title } }))}
              style={{ flex: 1, flexDirection: "row", alignItems: "center", gap: 6, paddingVertical: 10, paddingLeft: 8 }}
            >
              <Text style={{ flex: 1, fontSize: 15, color: e.book ? colors.text : colors.textSoft, fontWeight: e.book ? "600" : "400" }} numberOfLines={2}>{e.title}</Text>
              {e.book ? <Text style={{ fontSize: 12, color: colors.primary }}>书库中</Text> : <Ionicons name="search" size={14} color={colors.textFaint} />}
            </Press>
          </View>
        );
      })}
      {entries.length > shown.length ? (
        <Press scale={0.98} label="显示全部作品" onPress={() => setAll(true)} style={{ marginTop: 6, paddingVertical: 10, alignItems: "center", borderRadius: radius.md, backgroundColor: colors.card }}>
          <Text style={{ color: colors.primary, fontSize: 15 }}>显示全部 {entries.length} 部作品</Text>
        </Press>
      ) : null}
    </View>
  );
}

export default function PersonPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const { width } = useWindowDimensions();
  const p = useQuery(`person:${id}`, () => api.person(id));
  const books = useQuery(`books:person:${id}`, () => api.books({ person: id, sort: "title", limit: 200 }));
  const [bioOpen, setBioOpen] = useState(false);
  const d = p.data;
  const items = useMemo(() => books.data?.items ?? [], [books.data]);
  const entries = useMemo(() => (d ? timeline(d, items) : []), [d, items]);
  const tile = Math.min(116, (width - 36 - 28) / 3);
  return (
    <Screen>
      <TopBar title="" />
      <ScrollView contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 60 }}>
        {p.error && !d ? <ErrorState back code={p.errorCode} text={p.error} onRetry={() => void p.refresh()} /> : null}
        {!d && !p.error ? (
          <View style={{ alignItems: "center", gap: 12 }}>
            <Bone width={104} height={104} round />
            <Bone width={140} height={26} />
            <Text style={styles.faint}>正在查找作者资料…</Text>
          </View>
        ) : null}
        {d ? (
          <FadeIn>
            <View style={{ alignItems: "center", gap: 6 }}>
              <PersonAvatar id={d.id} name={d.name} photo={d.photo} size={104} />
              <Text style={{ fontFamily: fonts.display, fontSize: 28, fontWeight: "700", color: colors.text, marginTop: 8, textAlign: "center" }} selectable>{d.name}</Text>
              {d.description ? <Text style={[styles.body, { textAlign: "center" }]}>{d.description}</Text> : null}
              <Text style={styles.faint}>
                {[lifespan(d), d.roles.map((r) => ROLE_LABEL[r] ?? r).join("、"), `书库中 ${d.bookCount} 本`].filter(Boolean).join(" · ")}
              </Text>
            </View>

            {d.bio ? (
              <Press scale={1} label="简介" onPress={() => setBioOpen(!bioOpen)} style={{ marginTop: 20, padding: 14, borderRadius: radius.md, backgroundColor: colors.card }}>
                <Text style={[styles.body, { color: colors.text, lineHeight: 23 }]} numberOfLines={bioOpen ? undefined : 5}>{d.bio}</Text>
                <Text style={{ color: colors.primary, fontSize: 13, marginTop: 6 }}>{bioOpen ? "收起" : "展开"} · 来自维基百科</Text>
              </Press>
            ) : d.lookedUp ? <Text style={[styles.faint, { marginTop: 16, textAlign: "center" }]}>维基数据里没有找到这位作者</Text> : null}

            {items.length ? (
              <>
                <SectionTitle title="书库中的作品" />
                <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginHorizontal: -18 }} contentContainerStyle={{ gap: 14, paddingHorizontal: 18 }}>
                  {items.map((b) => <BookTile key={b.id} book={b} width={tile} />)}
                </ScrollView>
              </>
            ) : null}

            {entries.length ? (
              <>
                <SectionTitle title="创作年表" />
                <Timeline entries={entries} />
              </>
            ) : null}
          </FadeIn>
        ) : null}
      </ScrollView>
    </Screen>
  );
}
