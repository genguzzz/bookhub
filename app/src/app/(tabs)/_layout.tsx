import { View } from "react-native";
import { NativeTabs } from "expo-router/native-tabs";
import { colors } from "@/lib/theme";
import { useActiveCount, useIngestPending } from "@/lib/tasks";
import { useDockExpanded } from "@/lib/dock";

// Five tabs on the system tab bar. The Tasks badge = running/queued tasks + files waiting in the ingest queue (from SSE).
export default function TabsLayout() {
  const active = useActiveCount();
  const pending = useIngestPending();
  const badge = active + pending;
  const bg = { backgroundColor: colors.bg };
  // minimizes on scrolling down; held expanded after scrolling back up (lib/dock.ts)
  const expanded = useDockExpanded(); // the tab's native container, otherwise system white/black
  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <NativeTabs tintColor={colors.primary} minimizeBehavior={expanded ? "never" : "onScrollDown"}>
        <NativeTabs.Trigger name="index" contentStyle={bg}>
          <NativeTabs.Trigger.Icon sf={{ default: "house", selected: "house.fill" }} md="home" />
          <NativeTabs.Trigger.Label>首页</NativeTabs.Trigger.Label>
        </NativeTabs.Trigger>
        <NativeTabs.Trigger name="library" contentStyle={bg}>
          <NativeTabs.Trigger.Icon sf={{ default: "books.vertical", selected: "books.vertical.fill" }} md="library_books" />
          <NativeTabs.Trigger.Label>书库</NativeTabs.Trigger.Label>
        </NativeTabs.Trigger>
        <NativeTabs.Trigger name="discover" contentStyle={bg}>
          <NativeTabs.Trigger.Icon sf={{ default: "safari", selected: "safari.fill" }} md="explore" />
          <NativeTabs.Trigger.Label>发现</NativeTabs.Trigger.Label>
        </NativeTabs.Trigger>
        <NativeTabs.Trigger name="tasks" contentStyle={bg}>
          <NativeTabs.Trigger.Icon sf={{ default: "arrow.down.circle", selected: "arrow.down.circle.fill" }} md="downloading" />
          <NativeTabs.Trigger.Label>任务</NativeTabs.Trigger.Label>
          {badge > 0 ? <NativeTabs.Trigger.Badge>{String(badge)}</NativeTabs.Trigger.Badge> : null}
        </NativeTabs.Trigger>
        <NativeTabs.Trigger name="me" contentStyle={bg}>
          <NativeTabs.Trigger.Icon sf={{ default: "person.crop.circle", selected: "person.crop.circle.fill" }} md="person" />
          <NativeTabs.Trigger.Label>我的</NativeTabs.Trigger.Label>
        </NativeTabs.Trigger>
      </NativeTabs>
    </View>
  );
}
