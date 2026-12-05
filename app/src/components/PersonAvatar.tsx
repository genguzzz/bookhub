// A person's round photo (from the server's profile cache) or their first character on a tinted circle.
import { Text, View } from "react-native";
import { Image } from "expo-image";
import { api, imgSource } from "@/lib/api";
import { colors } from "@/lib/theme";

const TINTS = ["#C4823A", "#5E7FA6", "#7C6AA6", "#5F8F73", "#A65E5E", "#6E7B8B"];

export function PersonAvatar({ id, name, photo, size }: { id: number; name: string; photo: boolean; size: number }) {
  const src = photo ? imgSource(api.personPhotoUrl(id)) : undefined;
  return (
    <View style={{ width: size, height: size, borderRadius: size / 2, overflow: "hidden", backgroundColor: src ? colors.cardMuted : TINTS[id % TINTS.length], alignItems: "center", justifyContent: "center" }}>
      {src ? (
        <Image source={src} style={{ width: size, height: size }} contentFit="cover" contentPosition="top" transition={160} cachePolicy="disk" accessibilityIgnoresInvertColors />
      ) : (
        <Text style={{ color: "#fff", fontSize: size * 0.42, fontWeight: "600" }}>{[...name.trim()][0] ?? "?"}</Text>
      )}
    </View>
  );
}
