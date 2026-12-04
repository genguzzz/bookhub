// A person (author, translator, illustrator): roles and their books.
import { Text, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { BookList } from "@/components/BookList";
import { Screen, Skeleton, TopBar, styles } from "@/components/ui";
import { api } from "@/lib/api";
import { useQuery, usePaged } from "@/lib/query";
import { ROLE_LABEL } from "@/lib/format";

export default function PersonPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const p = useQuery(`person:${id}`, () => api.person(id));
  const q = usePaged(`books:person:${id}`, (offset, limit) => api.books({ person: id, sort: "title", offset, limit }));
  return (
    <Screen>
      <TopBar title={p.data?.name ?? ""} />
      <BookList
        q={q}
        empty="书库里没有这个人的书"
        header={
          <View style={{ paddingHorizontal: 18, paddingBottom: 14, gap: 4 }}>
            {p.data ? (
              <>
                {p.data.originalName ? <Text style={styles.body}>{p.data.originalName}</Text> : null}
                <Text style={styles.faint}>{p.data.roles.map((r) => ROLE_LABEL[r] ?? r).join("、")} · {p.data.bookCount} 本</Text>
              </>
            ) : <Skeleton width={160} height={14} />}
          </View>
        }
      />
    </Screen>
  );
}
