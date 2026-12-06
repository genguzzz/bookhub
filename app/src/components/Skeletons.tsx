// Loading skeletons. One pulse drives every bone on screen (they breathe together, never out of step), and each
// composed skeleton mirrors a real component's box: same cover size and radius, same text line boxes (a bone
// sits centred in the line height the text uses), same paddings and gaps, so content replaces it without a jump.
// Bones on the page use `colors.skeleton`; bones inside a card use `colors.cardMuted` (`onCard`), which stays
// visible on the card colour in both themes.
import { useEffect, useState, type ReactNode } from "react";
import { Animated, Platform, StyleSheet, View, type DimensionValue, type StyleProp, type ViewStyle } from "react-native";
import { gridColumns } from "./BookCards";
import { colors, radius as R } from "@/lib/theme";

const native = Platform.OS !== "web";

// ---------- the one pulse ----------
const pulse = new Animated.Value(0.55);
let users = 0;
let loop: Animated.CompositeAnimation | null = null;
function usePulse() {
  useEffect(() => {
    if (users++ === 0) {
      loop = Animated.loop(Animated.sequence([
        Animated.timing(pulse, { toValue: 1, duration: 750, useNativeDriver: native }),
        Animated.timing(pulse, { toValue: 0.55, duration: 750, useNativeDriver: native }),
      ]));
      loop.start();
    }
    return () => {
      if (--users === 0) {
        loop?.stop();
        loop = null;
        pulse.setValue(0.55);
      }
    };
  }, []);
  return pulse;
}

// ---------- primitives ----------

/** A plain block. round: a circle/pill (radius = height / 2). */
export function Bone({ width, height, radius, round, onCard, style }: { width: DimensionValue; height: number; radius?: number; round?: boolean; onCard?: boolean; style?: StyleProp<ViewStyle> }) {
  const a = usePulse();
  return <Animated.View style={[{ width, height, borderRadius: round ? height / 2 : radius ?? R.sm, backgroundColor: onCard ? colors.cardMuted : colors.skeleton, opacity: a }, style]} />;
}

/** One line of text: a bone of the font's cap height, centred in the text's line box. */
export function Line({ size, lineHeight, width, onCard, style }: { size: number; lineHeight?: number; width: DimensionValue; onCard?: boolean; style?: StyleProp<ViewStyle> }) {
  const lh = lineHeight ?? Math.round(size * 1.3);
  return (
    <View style={[{ height: lh, justifyContent: "center" }, style]}>
      <Bone width={width} height={Math.round(size * 0.82)} radius={4} onCard={onCard} />
    </View>
  );
}

/** A cover frame (2:3 by default) with the Cover component's radius. */
export const CoverBone = ({ width, ratio = 1.5, radius = 5, onCard }: { width: number; ratio?: number; radius?: number; onCard?: boolean }) => (
  <Bone width={width} height={width * ratio} radius={radius} onCard={onCard} />
);

const Repeat = ({ n, children }: { n: number; children: (i: number) => ReactNode }) => <>{Array.from({ length: n }, (_, i) => children(i))}</>;

// ---------- covers and grids ----------

/** BookTile / SeriesTile / ShelfTile: cover, 6 gap, title (13/18), author (12/16, 2 below). */
export function TileSkeleton({ width }: { width: number }) {
  return (
    <View style={{ width }}>
      <CoverBone width={width} />
      <Line size={13} lineHeight={18} width="82%" style={{ marginTop: 6 }} />
      <Line size={12} lineHeight={16} width="55%" style={{ marginTop: 2 }} />
    </View>
  );
}

/** SourceItemCard / Discover SourceTile: cover (radius 8 when big), 7 gap, title (14/19), author (12/16). */
export function SourceTileSkeleton({ width }: { width: number }) {
  const big = width > 140;
  return (
    <View style={{ width }}>
      <CoverBone width={width} radius={big ? 8 : 5} />
      <Line size={big ? 14 : 13} lineHeight={big ? 19 : 17} width="85%" style={{ marginTop: 7 }} />
      <Line size={12} lineHeight={16} width="50%" style={{ marginTop: 2 }} />
    </View>
  );
}

/** Rows of tiles in a wrapping grid (Home two-column sections, the gridColumns() grids of the lists). */
export function TileGridSkeleton({ tile, cols, rows = 2, gap, rowGap, source, style }: { tile: number; cols: number; rows?: number; gap: number; rowGap: number; source?: boolean; style?: StyleProp<ViewStyle> }) {
  return (
    <View style={[{ flexDirection: "row", flexWrap: "wrap", columnGap: gap, rowGap }, style]}>
      <Repeat n={cols * rows}>{(i) => (source ? <SourceTileSkeleton key={i} width={tile} /> : <TileSkeleton key={i} width={tile} />)}</Repeat>
    </View>
  );
}

/** The grid of BookList / works / series lists: gridColumns() over the screen width less 2 × 18. */
export function ListGridSkeleton({ width, rows = 3 }: { width: number; rows?: number }) {
  const { cols, gap, tile } = gridColumns(width - 36);
  return <TileGridSkeleton tile={tile} cols={cols} rows={rows} gap={gap} rowGap={18} style={{ paddingHorizontal: 18 }} />;
}

/** A horizontal shelf of tiles (Discover shelves, author page). */
export function ShelfSkeleton({ tile, count = 4, gap = 14, source }: { tile: number; count?: number; gap?: number; source?: boolean }) {
  return (
    <View style={{ flexDirection: "row", gap, overflow: "hidden" }}>
      <Repeat n={count}>{(i) => (source ? <SourceTileSkeleton key={i} width={tile} /> : <TileSkeleton key={i} width={tile} />)}</Repeat>
    </View>
  );
}

/** SectionTitle: 22pt serif heading, 28 above, 12 below. */
export function SectionTitleSkeleton({ width = 96, first }: { width?: number; first?: boolean }) {
  return <Line size={22} lineHeight={28} width={width} style={{ marginTop: first ? 0 : 28, marginBottom: 12 }} />;
}

/** Two waterfall columns of SourceItemCards with uneven title lengths (source page, Discover feed). */
export function MasonrySkeleton({ tile, gap = 16 }: { tile: number; gap?: number }) {
  const col = (offset: number) => (
    <View style={{ gap: 20 }}>
      <Repeat n={3}>{(i) => (
        <View key={i} style={{ width: tile }}>
          <CoverBone width={tile} radius={8} />
          <Line size={14} lineHeight={19} width="88%" style={{ marginTop: 7 }} />
          {(i + offset) % 2 ? <Line size={14} lineHeight={19} width="60%" /> : null}
          <Line size={12} lineHeight={16} width="48%" style={{ marginTop: 2 }} />
        </View>
      )}</Repeat>
    </View>
  );
  return <View style={{ flexDirection: "row", gap, alignItems: "flex-start" }}>{col(0)}{col(1)}</View>;
}

/** ContinueCard (Home "Continue reading"): card with a 62 cover, title, author, read-progress line and progress bar. */
export function ContinueCardSkeleton({ width }: { width: number }) {
  return (
    <View style={{ width, flexDirection: "row", gap: 14, padding: 12, borderRadius: 14, backgroundColor: colors.card }}>
      <CoverBone onCard width={62} radius={4} />
      <View style={{ flex: 1, justifyContent: "space-between", paddingVertical: 2 }}>
        <View style={{ gap: 3 }}>
          <Line onCard size={15} lineHeight={20} width="80%" />
          <Line onCard size={13} lineHeight={17} width="45%" />
        </View>
        <View style={{ gap: 6 }}>
          <Line onCard size={12} lineHeight={16} width={60} />
          <Bone onCard width="100%" height={3} round />
        </View>
      </View>
    </View>
  );
}

/** Collection cards on the Library tab: small cover, name, count. */
export function CollectionChipsSkeleton() {
  return (
    <View style={{ flexDirection: "row", gap: 10, paddingHorizontal: 18, paddingTop: 12, overflow: "hidden" }}>
      <Repeat n={3}>{(i) => (
        <View key={i} style={{ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 8, paddingHorizontal: 10, borderRadius: R.md, backgroundColor: colors.card }}>
          <CoverBone onCard width={26} radius={3} />
          <View style={{ gap: 2 }}>
            <Line onCard size={14} lineHeight={18} width={64} />
            <Line onCard size={13} lineHeight={17} width={32} />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

// ---------- rows ----------

/** BookRow (52 cover, title 15, line 13, format tags) and SourceItemRow (56 cover). */
export function CoverRowSkeleton({ cover = 52, radius = 6, divider, paddingVertical = 8 }: { cover?: number; radius?: number; divider?: boolean; paddingVertical?: number }) {
  return (
    <View style={[{ flexDirection: "row", gap: 12, paddingVertical, alignItems: "center" }, divider && { borderBottomWidth: 1, borderBottomColor: colors.border }]}>
      <CoverBone width={cover} radius={radius} />
      <View style={{ flex: 1, gap: 3 }}>
        <Line size={15} lineHeight={20} width="72%" />
        <Line size={13} lineHeight={17} width="46%" />
        <View style={{ flexDirection: "row", gap: 6, marginTop: 1 }}>
          <Bone width={38} height={17} radius={5} />
          <Bone width={30} height={17} radius={5} />
        </View>
      </View>
    </View>
  );
}

export function CoverRowsSkeleton({ n = 4, ...p }: { n?: number } & Parameters<typeof CoverRowSkeleton>[0]) {
  return <View><Repeat n={n}>{(i) => <CoverRowSkeleton key={i} {...p} />}</Repeat></View>;
}

/** Series page chapter rows: 40 cover, title, unread line, chevron, divider. */
export function ChapterRowsSkeleton({ n = 6, cover = 40 }: { n?: number; cover?: number }) {
  return (
    <View>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, paddingHorizontal: 18, borderBottomWidth: 1, borderBottomColor: colors.border }}>
          {cover ? <CoverBone width={cover} radius={4} /> : null}
          <View style={{ flex: 1, gap: 3 }}>
            <Line size={15} lineHeight={20} width={i % 2 ? "58%" : "70%"} />
            <Line size={13} lineHeight={17} width={40} />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

/** Avatar rows (Library → Authors): 46 circle, name 16, detail 13. */
export function PersonRowsSkeleton({ n = 6 }: { n?: number }) {
  return (
    <View>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, paddingHorizontal: 18 }}>
          <Bone width={46} height={46} round />
          <View style={{ flex: 1, gap: 2 }}>
            <Line size={16} lineHeight={21} width={i % 2 ? "34%" : "42%"} />
            <Line size={13} lineHeight={17} width="62%" />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

/** Rounded cards with an icon and two lines (Share management ShareRow, AI chat history, source rows). */
export function CardRowsSkeleton({ n = 3, height = 56, icon = 20, gap = 10 }: { n?: number; height?: number; icon?: number; gap?: number }) {
  return (
    <View style={{ gap }}>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ height, borderRadius: R.md, backgroundColor: colors.card, flexDirection: "row", alignItems: "center", gap: 10, paddingHorizontal: 12 }}>
          {icon ? <Bone onCard width={icon} height={icon} round /> : null}
          <View style={{ flex: 1, gap: 2 }}>
            <Line onCard size={15} lineHeight={20} width={i % 2 ? "48%" : "64%"} />
            <Line onCard size={12} lineHeight={16} width="36%" />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

/** My notes cards: kind tag + book line, two text lines, time. */
export function NoteCardsSkeleton({ n = 3 }: { n?: number }) {
  return (
    <View style={{ gap: 10 }}>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ padding: 14, borderRadius: R.md, backgroundColor: colors.card, borderLeftWidth: 4, borderLeftColor: colors.cardMuted, gap: 6 }}>
          <View style={{ flexDirection: "row", gap: 8, alignItems: "center" }}>
            <Bone onCard width={30} height={17} radius={5} />
            <Line onCard size={13} lineHeight={17} width="50%" />
          </View>
          <View>
            <Line onCard size={15} lineHeight={22} width="96%" />
            <Line onCard size={15} lineHeight={22} width={i % 2 ? "70%" : "84%"} />
          </View>
          <Line onCard size={13} lineHeight={17} width={64} />
        </View>
      )}</Repeat>
    </View>
  );
}

/** TaskCard: status icon + title + kind line, the five step dots with labels, the small action pills. */
export function TaskCardsSkeleton({ n = 3 }: { n?: number }) {
  return (
    <View style={{ gap: 12 }}>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ padding: 14, borderRadius: R.md, backgroundColor: colors.card, gap: 10 }}>
          <View style={{ flexDirection: "row", gap: 10, alignItems: "flex-start" }}>
            <Bone onCard width={20} height={20} round style={{ marginTop: 1 }} />
            <View style={{ flex: 1, gap: 2 }}>
              <Line onCard size={15} lineHeight={20} width={i % 2 ? "62%" : "78%"} />
              <Line onCard size={13} lineHeight={17} width="44%" />
            </View>
          </View>
          <View style={{ flexDirection: "row" }}>
            <Repeat n={5}>{(k) => (
              <View key={k} style={{ flex: 1, alignItems: "center", gap: 4 }}>
                <Bone onCard width={14} height={14} round />
                <Line onCard size={11} lineHeight={14} width={24} />
              </View>
            )}</Repeat>
          </View>
          <View style={{ flexDirection: "row", gap: 8 }}>
            <Bone onCard width={72} height={36} round />
            <Bone onCard width={96} height={36} round />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

/** Ingest queue cards: 54 cover, title, author, format line, target line, action pills. */
export function IngestCardsSkeleton({ n = 2 }: { n?: number }) {
  return (
    <View style={{ gap: 12 }}>
      <Repeat n={n}>{(i) => (
        <View key={i} style={{ padding: 14, borderRadius: R.md, backgroundColor: colors.card, gap: 10 }}>
          <View style={{ flexDirection: "row", gap: 12 }}>
            <CoverBone onCard width={54} />
            <View style={{ flex: 1, gap: 3 }}>
              <Line onCard size={15} lineHeight={20} width="70%" />
              <Line onCard size={15} lineHeight={22} width="40%" />
              <Line onCard size={13} lineHeight={17} width="52%" />
              <Line onCard size={13} lineHeight={17} width="64%" />
            </View>
          </View>
          <View style={{ flexDirection: "row", gap: 8 }}>
            <Bone onCard width={72} height={36} round />
            <Bone onCard width={72} height={36} round />
            <Bone onCard width={72} height={36} round />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

/** A settings Group of ListItems (46 high rows with hairlines). */
export function GroupSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <View style={{ backgroundColor: colors.card, borderRadius: R.md, overflow: "hidden" }}>
      <Repeat n={rows}>{(i) => (
        <View key={i} style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingLeft: 16 }}>
          <Bone onCard width={20} height={20} round />
          <View style={{ flex: 1, minHeight: 46, justifyContent: "center", borderBottomWidth: i === rows - 1 ? 0 : StyleSheet.hairlineWidth, borderBottomColor: colors.border }}>
            <Line onCard size={16} lineHeight={21} width={i % 2 ? "40%" : "55%"} />
          </View>
        </View>
      )}</Repeat>
    </View>
  );
}

// ---------- page heroes ----------

/** Book detail: centred cover (cw), title, author, chips; then the action row and the description. */
export function BookHeroSkeleton({ cw }: { cw: number }) {
  return (
    <View>
      <View style={{ alignItems: "center", paddingTop: 4 }}>
        <CoverBone width={cw} radius={10} />
        <View style={{ alignItems: "center", marginTop: 16, gap: 4, width: "100%" }}>
          <Line size={24} lineHeight={30} width="58%" />
          <Line size={15} lineHeight={20} width="30%" style={{ marginTop: 4 }} />
          <View style={{ flexDirection: "row", gap: 6, marginTop: 8 }}>
            <Bone width={48} height={24} round />
            <Bone width={40} height={24} round />
            <Bone width={40} height={24} round />
          </View>
        </View>
      </View>
      <View style={{ paddingHorizontal: 18 }}>
        <View style={{ flexDirection: "row", gap: 10, marginTop: 20 }}>
          <Bone width="auto" height={48} round style={{ flex: 1 }} />
          <Bone width={48} height={48} round />
          <Bone width={48} height={48} round />
        </View>
        <View style={{ marginTop: 18 }}>
          <Repeat n={4}>{(i) => <Line key={i} size={15} lineHeight={23} width={i === 3 ? "62%" : "100%"} />}</Repeat>
        </View>
      </View>
    </View>
  );
}

/** Series / source item: cover on the left (cw), title lines and tags bottom-aligned beside it, then the
 * action buttons. buttons: one wide pill (series) or a pill and a round button (source item). */
export function SideHeroSkeleton({ cw, radius = 8, buttons = "pill", tags = true }: { cw: number; radius?: number; buttons?: "pill" | "pill+round" | "none"; tags?: boolean }) {
  return (
    <View>
      <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18, alignItems: "flex-end" }}>
        <CoverBone width={cw} radius={radius} />
        <View style={{ flex: 1, gap: 4 }}>
          <Line size={24} lineHeight={30} width="88%" />
          <Line size={24} lineHeight={30} width="52%" />
          <Line size={15} lineHeight={22} width="40%" />
          {tags ? (
            <View style={{ flexDirection: "row", gap: 6, marginTop: 4 }}>
              <Bone width={44} height={19} radius={5} />
              <Bone width={52} height={19} radius={5} />
            </View>
          ) : null}
        </View>
      </View>
      {buttons !== "none" ? (
        <View style={{ flexDirection: "row", gap: 10, paddingHorizontal: 18, marginTop: 18 }}>
          <Bone width="auto" height={48} round style={{ flex: 1 }} />
          {buttons === "pill+round" ? <Bone width={48} height={48} round /> : null}
        </View>
      ) : null}
    </View>
  );
}

/** Author page: 104 avatar, name, description, facts line, bio card, then a shelf of their works. */
export function PersonHeroSkeleton({ tile }: { tile: number }) {
  return (
    <View>
      <View style={{ alignItems: "center", gap: 6 }}>
        <Bone width={104} height={104} round />
        <Line size={28} lineHeight={34} width={150} style={{ marginTop: 8 }} />
        <Line size={15} lineHeight={22} width={200} />
        <Line size={13} lineHeight={17} width={180} />
      </View>
      <View style={{ marginTop: 20, padding: 14, borderRadius: R.md, backgroundColor: colors.card }}>
        <Repeat n={5}>{(i) => <Line key={i} onCard size={15} lineHeight={23} width={i === 4 ? "55%" : "100%"} />}</Repeat>
        <Line onCard size={13} lineHeight={17} width={110} style={{ marginTop: 6 }} />
      </View>
      <SectionTitleSkeleton width={130} />
      <ShelfSkeleton tile={tile} count={3} />
    </View>
  );
}
