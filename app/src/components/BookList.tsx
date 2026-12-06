// Paged lists of covers or rows (per Settings → layout): BookList over books (GET /api/books) and WorkList over
// works (GET /api/works: a series is one entry, so a comic never shows as its chapters). Loads more as the user
// nears the end; the skeleton while the first page loads has the same grid / rows as the loaded list.
import type { ReactElement } from "react";
import { FlatList, useWindowDimensions, View } from "react-native";
import { BookRow, BookTile, ShelfTile, WorkRow, gridColumns, workKey } from "./BookCards";
import { CoverRowsSkeleton, ListGridSkeleton } from "./Skeletons";
import { EmptyState, ErrorState, MoreFooter, Pull, type IconName } from "./ui";
import type { BookSummary, ShelfItem } from "@/lib/api";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";
import type { usePaged } from "@/lib/query";
import { dockScroll } from "@/lib/dock";

type Paged<T> = ReturnType<typeof usePaged<T>>;

function PagedCovers<T>({ q, header, empty, emptyIcon = "book-outline", bottom = 40, layout, keyOf, tile: renderTile, row: renderRow }: {
  q: Paged<T>; header?: ReactElement; empty: string; emptyIcon?: IconName; bottom?: number; layout?: "grid" | "list";
  keyOf: (x: T) => string; tile: (x: T, width: number) => ReactElement | null; row: (x: T) => ReactElement | null;
}) {
  const { width } = useWindowDimensions();
  const setting = useSettings((s) => s.layout);
  const { cols, gap, tile } = gridColumns(width - 36);
  const grid = (layout ?? setting) === "grid";
  return (
    <FlatList
      {...dockScroll}
      key={grid ? `g${cols}` : "list"}
      data={q.items}
      keyExtractor={keyOf}
      numColumns={grid ? cols : 1}
      columnWrapperStyle={grid ? { gap, paddingHorizontal: 18 } : undefined}
      contentContainerStyle={{ paddingBottom: bottom, gap: grid ? 18 : 0 }}
      ListHeaderComponent={
        <>
          {header}
          {q.error && !q.hasData ? <ErrorState text={q.error} onRetry={() => void q.refresh()} style={{ paddingTop: 40 }} /> : null}
          {!q.hasData && !q.error ? (grid ? <ListGridSkeleton width={width} /> : <View style={{ paddingHorizontal: 18 }}><CoverRowsSkeleton n={6} divider /></View>) : null}
          {q.hasData && q.items.length === 0 ? <EmptyState icon={emptyIcon} text={empty} /> : null}
        </>
      }
      renderItem={({ item }) =>
        grid ? renderTile(item, tile) : (
          <View style={{ paddingHorizontal: 18, borderBottomWidth: 1, borderBottomColor: colors.border }}>{renderRow(item)}</View>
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

type ListProps<T> = { q: Paged<T>; header?: ReactElement; empty: string; emptyIcon?: IconName; bottom?: number; layout?: "grid" | "list" };

const bookKey = (b: BookSummary) => String(b.id);
const bookTile = (b: BookSummary, w: number) => <BookTile book={b} width={w} />;
const bookRow = (b: BookSummary) => <BookRow book={b} />;
export function BookList(p: ListProps<BookSummary>) {
  return <PagedCovers {...p} keyOf={bookKey} tile={bookTile} row={bookRow} />;
}

const workTile = (it: ShelfItem, w: number) => <ShelfTile item={it} width={w} />;
const workRow = (it: ShelfItem) => <WorkRow item={it} />;
export function WorkList(p: ListProps<ShelfItem>) {
  return <PagedCovers {...p} keyOf={workKey} tile={workTile} row={workRow} />;
}
