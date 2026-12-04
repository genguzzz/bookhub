// Any route that does not exist lands here (instead of expo-router's sitemap). The path is logged so the
// link that sent the user here can be found in an uploaded log.
import { useEffect } from "react";
import { Text, View } from "react-native";
import { router, useGlobalSearchParams, usePathname } from "expo-router";
import { PillButton, Screen } from "@/components/ui";
import { logger } from "@/lib/log";
import { colors } from "@/lib/theme";

export default function NotFound() {
  const path = usePathname();
  const params = useGlobalSearchParams();
  useEffect(() => {
    logger("router").warn("unknown route", { path, params });
  }, [path, params]);
  return (
    <Screen>
      <View style={{ flex: 1, alignItems: "center", justifyContent: "center", gap: 14, padding: 32 }}>
        <Text style={{ fontSize: 18, fontWeight: "700", color: colors.text }}>这个页面不存在</Text>
        <Text style={{ fontSize: 13, color: colors.textSoft }} selectable>{path}</Text>
        <PillButton label="回到首页" icon="home-outline" onPress={() => router.replace("/")} />
      </View>
    </Screen>
  );
}
