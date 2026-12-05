// Book / series / source cover: 2:3 frame filled with the cover's dominant colour (from CoverRef.color) while
// the image loads, a title placeholder when there is no cover, and a crossfade when it arrives.
import { Text, View, type StyleProp, type ViewStyle } from "react-native";
import { Image } from "expo-image";
import type { CoverRef } from "@/lib/api";
import { coverSource, imgSource } from "@/lib/api";
import { colors, scheme } from "@/lib/theme";

const PLACEHOLDER = ["#7C5C3B", "#3E5C6B", "#5B4B73", "#4F6B4A", "#7A4545", "#3F4E73"];

function hash(s: string) {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) | 0;
  return Math.abs(h);
}

export function Cover({ cover, url, title, width, ratio = 1.5, style, radius = 5, size }: {
  cover?: CoverRef | null; url?: string | null; title: string; width: number; ratio?: number; style?: StyleProp<ViewStyle>; radius?: number; size?: 160 | 320 | 640;
}) {
  const src = cover ? coverSource(cover, size ?? (width > 160 ? 640 : width > 80 ? 320 : 160)) : imgSource(url);
  const bg = cover?.color ?? (src ? colors.cardMuted : PLACEHOLDER[hash(title) % PLACEHOLDER.length]);
  // the shadow sits on an outer view (a view that clips its children draws no shadow on iOS)
  return (
    <View style={[{ width, height: width * ratio, borderRadius: radius }, width >= 48 ? coverShadow() : null, style]}>
      <View style={{ flex: 1, borderRadius: radius, overflow: "hidden", backgroundColor: bg }}>
        {src ? (
          <Image source={src} style={{ width: "100%", height: "100%" }} contentFit="cover" transition={180} cachePolicy="disk" recyclingKey={src.uri} accessibilityIgnoresInvertColors />
        ) : (
          <View style={{ flex: 1, padding: width * 0.1, justifyContent: "space-between" }}>
            <View style={{ height: 2, width: "40%", backgroundColor: "rgba(255,255,255,0.5)" }} />
            <Text style={{ color: "#fff", fontWeight: "700", fontSize: Math.max(10, width * 0.11), lineHeight: Math.max(13, width * 0.145) }} numberOfLines={4}>{title}</Text>
            <View style={{ height: 2, width: "25%", backgroundColor: "rgba(255,255,255,0.35)" }} />
          </View>
        )}
      </View>
    </View>
  );
}

function coverShadow() {
  return scheme === "dark"
    ? null
    : { shadowColor: "#000", shadowOpacity: 0.18, shadowRadius: 6, shadowOffset: { width: 0, height: 3 }, elevation: 3 };
}
