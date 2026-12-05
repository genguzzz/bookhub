// Paged book list (grid of covers or rows, per Settings → layout) used by library, collection and person
// pages. Loads more as the user nears the end; skeleton while the first page loads.
import type { ReactElement } from "react";
import { FlatList, useWindowDimensions, View } from "react-native";
import { BookRow, BookTile, gridColumns } from "./BookCards";
import { EmptyState, ErrorState, MoreFooter, Pull, Skeleton } from "./ui";
import type { BookSummary } from "@/lib/api";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";
import type { usePaged } from "@/lib/query";

type PagedBooks = ReturnType<typeof usePaged<BookSummary>>;

export function GridSkeleton({ width }: { width: number }) {
  const { cols, gap, tile } = gridColumns(width);
  return (
    <View style={{ flexDirection: "row", flexWrap: "wrap", gap, paddingHorizontal: 18, paddingTop: 8 }}>
      {Array.from({ length: cols * 3 }, (_, i) => (
        <View key={i} style={{ gap: 6 }}>
          <Skeleton width={tile} height={tile * 1.5} />
          <Skeleton width={tile * 0.75} height={12} />
        </View>
      ))}
    </View>
  );
}

export function BookList({ q, header, empty, bottom = 40 }: { q: PagedBooks; header?: ReactElement; empty: string; bottom?: number }) {
  const { width } = useWindowDimensions();
  const layout = useSettings((s) => s.layout);
  const inner = width - 36;
  const { cols, gap, tile } = gridColumns(inner);
  const grid = layout === "grid";
  return (
    <FlatList
      key={grid ? `g${cols}` : "list"}
      data={q.items}
      keyExtractor={(b) => String(b.id)}
      numColumns={grid ? cols : 1}
      columnWrapperStyle={grid ? { gap, paddingHorizontal: 18 } : undefined}
      contentContainerStyle={{ paddingBottom: bottom, gap: grid ? 18 : 0 }}
      ListHeaderComponent={
        <>
          {header}
          {q.error && !q.hasData ? <ErrorState text={q.error} onRetry={() => void q.refresh()} style={{ paddingTop: 40 }} /> : null}
          {!q.hasData && !q.error ? <GridSkeleton width={width} /> : null}
          {q.hasData && q.items.length === 0 ? <EmptyState icon="book-outline" text={empty} /> : null}
        </>
      }
      renderItem={({ item }) =>
        grid ? <BookTile book={item} width={tile} /> : (
          <View style={{ paddingHorizontal: 18, borderBottomWidth: 1, borderBottomColor: colors.border }}>
            <BookRow book={item} />
          </View>
        )
      }
      onEndReachedThreshold={0.6}
      onEndReached={() => void q.more()}
      ListFooterComponent={<MoreFooter show={q.hasMore || !!q.moreError} error={q.moreError} onRetry={q.retryMore} />}
      refreshControl={<Pull onRefresh={() => q.refresh()} />}
      initialNumToRender={18}
      windowSize={9}
      removeClippedSubviews
    />
  );
}
