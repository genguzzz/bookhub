// Native capabilities the running binary may lack: an OTA update can run on an older build, so feature code asks
// has() before it loads a module that came later. Haptics follow the owner's rule: long presses, voice and errors only.
import { Platform } from "react-native";
import { requireOptionalNativeModule } from "expo";
import * as Haptics from "expo-haptics";

const MODULES = { speech: "ExpoSpeechRecognition" } as const;
type Capability = keyof typeof MODULES;
const present = new Map<Capability, boolean>();

export function has(c: Capability): boolean {
  if (Platform.OS === "web") return false;
  if (!present.has(c)) present.set(c, requireOptionalNativeModule(MODULES[c]) !== null);
  return present.get(c)!;
}

export function haptic(kind: "medium" | "select") {
  if (Platform.OS === "web") return;
  void (kind === "select" ? Haptics.selectionAsync() : Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium)).catch(() => {});
}
