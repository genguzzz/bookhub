// Book and series cards. Tapping opens the detail page with the iOS zoom transition from the cover
// (Link.AppleZoom → Link.AppleZoomTarget on the detail page; a plain push elsewhere); long press opens the
// More sheet (components/BookMenu.tsx).
import { useState, type ReactNode } from "react";
import { Animated, Platform, Pressable, Text, View, type StyleProp, type ViewStyle } from "react-native";
import { Link, type Href } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "./Cover";
import { ProgressBar, Tag, longPressHaptic } from "./ui";
import { openBookMenu } from "./BookMenu";
import { colors } from "@/lib/theme";
import type { BookSummary, SeriesSummary, ShelfItem } from "@/lib/api";
import { authors, bookLine, pct, progressText } from "@/lib/format";
import { UNIT_WORD, displayTitle, newBooksLabel } from "@shared/api-client";
import { usePinnedBook } from "@/lib/bookCache";

function ZoomLink({ href, children, onLongPress, style, label }: { href: Href; children: ReactNode; onLongPress?: () => void; style?: StyleProp<ViewStyle>; label: string }) {
  // Link's Slot does not merge a style function, so the pressed scale lives on an inner Animated.View.
  const [scale] = useState(() => new Animated.Value(1));
  const to = (v: number) => Animated.spring(scale, { toValue: v, useNativeDriver: Platform.OS !== "web", speed: 40, bounciness: 6 }).start();
  return (
    <Link href={href} asChild>
      <Pressable
        accessibilityLabel={label}
        onPressIn={() => { to(0.96); }}
        onPressOut={() => to(1)}
        onLongPress={onLongPress ? () => { longPressHaptic(); onLongPress(); } : undefined}
        delayLongPress={350}
      >
        <Animated.View style={[style, { transform: [{ scale }] }]}>{children}</Animated.View>
      </Pressable>
    </Link>
  );
}

function OfflineDot({ bookId }: { bookId: number }) {
  if (!usePinnedBook(bookId)) return null;
  return (
    <View style={{ position: "absolute", top: 6, right: 6, width: 22, height: 22, borderRadius: 11, backgroundColor: "rgba(0,0,0,0.55)", alignItems: "center", justifyContent: "center" }}>
      <Ionicons name="arrow-down-circle" size={16} color="#fff" />
    </View>
  );
}

/** Dark translucent label on a cover's bottom-left corner (count of a series, "Finished"): reads on any cover. */
function CoverBadge({ text, icon }: { text: string; icon: keyof typeof Ionicons.glyphMap }) {
  return (
    <View style={{ position: "absolute", left: 6, bottom: 6, flexDirection: "row", alignItems: "center", gap: 3, backgroundColor: "rgba(0,0,0,0.55)", borderRadius: 6, paddingHorizontal: 6, paddingVertical: 2 }}>
      <Ionicons name={icon} size={11} color="#fff" />
      <Text style={{ color: "#fff", fontSize: 11, fontWeight: "700" }}>{text}</Text>
    </View>
  );
}

export function BookTile({ book, width, showProgress = true }: { book: BookSummary; width: number; showProgress?: boolean }) {
  const p = book.progress;
  return (
    <ZoomLink href={`/book/${book.id}`} label={displayTitle(book)} onLongPress={() => openBookMenu(book)} style={{ width }}>
      <View>
        <Link.AppleZoom>
          <Cover cover={book.cover} title={displayTitle(book)} width={width} />
        </Link.AppleZoom>
        <OfflineDot bookId={book.id} />
        {book.status !== "ok" ? <View style={{ position: "absolute", left: 6, top: 6 }}><Tag solid color={colors.danger} text={book.status === "missing" ? "文件缺失" : "出错"} /></View> : null}
        {p?.finished ? <CoverBadge text="已读完" icon="checkmark" /> : null}
      </View>
      {showProgress && p && !p.finished ? <ProgressBar value={p.percentage} height={3} style={{ marginTop: 6 }} /> : null}
      <Text style={{ fontSize: 13, fontWeight: "600", color: colors.text, marginTop: 6, lineHeight: 18 }} numberOfLines={2}>{displayTitle(book)}</Text>
      <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 2 }} numberOfLines={1}>{authors(book.authors) || (book.series?.name ?? "")}</Text>
    </ZoomLink>
  );
}

// Wide card for the "Continue reading" history row on Home: cover, title, author, progress.
export function ContinueCard({ book, width }: { book: BookSummary; width: number }) {
  const p = book.progress;
  return (
    <ZoomLink href={`/book/${book.id}`} label={`继续阅读 ${displayTitle(book)}`} onLongPress={() => openBookMenu(book)} style={{ width, flexDirection: "row", gap: 14, padding: 12, borderRadius: 14, backgroundColor: colors.card }}>
      <View>
        <Link.AppleZoom>
          <Cover cover={book.cover} title={displayTitle(book)} width={62} radius={4} />
        </Link.AppleZoom>
      </View>
      <View style={{ flex: 1, justifyContent: "space-between", paddingVertical: 2 }}>
        <View style={{ gap: 3 }}>
          <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text, lineHeight: 20 }} numberOfLines={2}>{displayTitle(book)}</Text>
          <Text style={{ fontSize: 13, color: colors.textSoft }} numberOfLines={1}>{authors(book.authors)}</Text>
        </View>
        <View style={{ gap: 6 }}>
          <Text style={{ fontSize: 12, color: colors.textSoft, fontVariant: ["tabular-nums"] }}>已读 {pct(p?.percentage ?? 0)}</Text>
          <ProgressBar value={p?.percentage ?? 0} height={3} />
        </View>
      </View>
    </ZoomLink>
  );
}

export function BookRow({ book, right }: { book: BookSummary; right?: ReactNode }) {
  const pt = progressText(book);
  return (
    <ZoomLink href={`/book/${book.id}`} label={displayTitle(book)} onLongPress={() => openBookMenu(book)} style={{ flexDirection: "row", gap: 12, paddingVertical: 8, alignItems: "center" }}>
      <View>
        <Link.AppleZoom>
          <Cover cover={book.cover} title={displayTitle(book)} width={52} radius={6} />
        </Link.AppleZoom>
      </View>
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }} numberOfLines={1}>{displayTitle(book)}</Text>
        <Text style={{ fontSize: 13, color: colors.textSoft }} numberOfLines={1}>{bookLine(book) || "未知作者"}</Text>
        <View style={{ flexDirection: "row", gap: 6, alignItems: "center" }}>
          {book.formats.slice(0, 3).map((f) => <Tag key={f} text={f.toUpperCase()} color={colors.textSoft} />)}
          {pt ? <Text style={{ fontSize: 12, color: book.progress?.finished ? colors.textSoft : colors.primary }}>{pt}</Text> : null}
        </View>
      </View>
      {right}
    </ZoomLink>
  );
}

/** note replaces the status line, e.g. "12 new chapters" for a series on Recently added. */
export function SeriesTile({ series, width, note }: { series: SeriesSummary; width: number; note?: string | null }) {
  return (
    <ZoomLink href={`/series/${series.id}`} label={series.name} style={{ width }}>
      <View>
        <Link.AppleZoom>
          <Cover cover={series.cover} title={series.name} width={width} />
        </Link.AppleZoom>
        {/* stacked-volumes edge so a series reads differently from a single book */}
        <View style={{ position: "absolute", right: 6, top: 6, flexDirection: "row", gap: 4 }}>
          {series.unreadCount > 0 ? <Tag solid text={`${series.unreadCount} 未读`} /> : null}
        </View>
        <CoverBadge icon="layers-outline" text={String(series.bookCount)} />
      </View>
      <Text style={{ fontSize: 13, fontWeight: "600", color: colors.text, marginTop: 6 }} numberOfLines={2}>{series.name}</Text>
      <Text style={{ fontSize: 12, color: note ? colors.primary : colors.textFaint, marginTop: 2 }} numberOfLines={1}>
        {note ?? (series.status === "completed" ? "已完结" : series.status === "ongoing" ? "连载中" : authors(series.authors))}
      </Text>
    </ZoomLink>
  );
}

/** List-layout row of a series (a work), the counterpart of BookRow. */
export function SeriesRow({ series }: { series: SeriesSummary }) {
  const status = series.status === "completed" ? "已完结" : series.status === "ongoing" ? "连载中" : null;
  return (
    <ZoomLink href={`/series/${series.id}`} label={series.name} style={{ flexDirection: "row", gap: 12, paddingVertical: 8, alignItems: "center" }}>
      <View>
        <Link.AppleZoom>
          <Cover cover={series.cover} title={series.name} width={52} radius={6} />
        </Link.AppleZoom>
      </View>
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }} numberOfLines={1}>{series.name}</Text>
        <Text style={{ fontSize: 13, color: colors.textSoft }} numberOfLines={1}>{authors(series.authors) || "未知作者"}</Text>
        <View style={{ flexDirection: "row", gap: 6, alignItems: "center" }}>
          <Tag text={`${series.bookCount} ${UNIT_WORD[series.unit] ?? "本"}`} color={colors.textSoft} />
          {status ? <Text style={{ fontSize: 12, color: colors.textSoft }}>{status}</Text> : null}
          {series.unreadCount > 0 ? <Text style={{ fontSize: 12, color: colors.primary }}>{series.unreadCount} 未读</Text> : null}
        </View>
      </View>
    </ZoomLink>
  );
}

/** Stable list key of a work (a series and a book can share a numeric id). */
export const workKey = (it: ShelfItem) => (it.series ? `s${it.series.id}` : `b${it.book?.id ?? 0}`);

/** A work as a list row: SeriesRow or BookRow. */
export function WorkRow({ item }: { item: ShelfItem }) {
  if (item.series) return <SeriesRow series={item.series} />;
  if (item.book) return <BookRow book={item.book} />;
  return null;
}

/** One work on a shelf (Recently added, /api/works lists): a book, or the series standing for its books. A comic shows
 * once as its series, never as its chapters ("12 new chapters" on Recently added instead of 12 tiles). */
export function ShelfTile({ item, width }: { item: ShelfItem; width: number }) {
  if (item.series) return <SeriesTile series={item.series} width={width} note={newBooksLabel(item)} />;
  if (item.book) return <BookTile book={item.book} width={width} />;
  return null;
}

// Columns for a grid of 2:3 tiles at the given content width.
export function gridColumns(width: number, min = 104) {
  const gap = 14;
  const cols = Math.max(3, Math.floor((width + gap) / (min + gap)));
  return { cols, gap, tile: Math.floor((width - gap * (cols - 1)) / cols) };
}
