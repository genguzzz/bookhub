// The app opens without a login screen (server, account and password live in Me → Account & server, /account).
// Screens that need the server show this empty state while signed out; books already on this phone stay readable.
import type { ComponentType } from "react";
import { ScrollView, View } from "react-native";
import { router } from "expo-router";
import { EmptyState, PillButton, TAB_BAR_SPACE, TabHeader } from "./ui";
import { useSettings } from "@/lib/settings";
import { cacheSupported, usePinned } from "@/lib/bookCache";

export const useSignedIn = () => useSettings((s) => !!s.token);

export function SignedOut({ title, text }: { title: string; text: string }) {
  const onPhone = usePinned().items.length;
  return (
    <ScrollView style={{ flex: 1 }} contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}>
      <TabHeader title={title} />
      <EmptyState
        icon="person-circle-outline"
        text={text}
        action={
          <View style={{ gap: 10, alignItems: "center" }}>
            <PillButton icon="settings-outline" label="去设置登录" onPress={() => router.push("/account")} />
            {cacheSupported && onPhone ? <PillButton variant="soft" icon="phone-portrait-outline" label={`本机的 ${onPhone} 本书`} onPress={() => router.push("/offline")} /> : null}
          </View>
        }
      />
    </ScrollView>
  );
}

/** Tab screen that needs an account: the screen itself when signed in, the empty state otherwise. */
export function signedInOnly<P extends object>(title: string, text: string, Screen: ComponentType<P>) {
  return function SignedInOnly(props: P) {
    return useSignedIn() ? <Screen {...props} /> : <SignedOut title={title} text={text} />;
  };
}
