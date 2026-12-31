// A scroll box inside the assistant's chat list (a step's request / result, an expanded thought). iOS gave the
// pan to the outer list every time, so while a finger is down in the box the chat list stops scrolling
// (ai.tsx provides the lock) and the box gets the drag; lifting the finger hands it back.
import { createContext, useContext, useEffect, useRef, type ReactNode } from "react";
import { ScrollView, type StyleProp, type ViewStyle } from "react-native";

export const ScrollLock = createContext<(locked: boolean) => void>(() => {});

export function InnerScroll({ maxHeight, style, contentStyle, children }: { maxHeight: number; style?: StyleProp<ViewStyle>; contentStyle?: StyleProp<ViewStyle>; children: ReactNode }) {
  const lock = useContext(ScrollLock);
  const release = () => lock(false);
  // a stage folding under the finger unmounts the box: no touch end arrives
  useEffect(() => () => lock(false), [lock]);
  const size = useRef({ box: 0, content: 0 }); // a box that shows everything leaves the drag to the chat
  return (
    <ScrollView
      nestedScrollEnabled
      style={[{ maxHeight }, style]}
      contentContainerStyle={contentStyle}
      onLayout={(e) => { size.current.box = e.nativeEvent.layout.height; }}
      onContentSizeChange={(_, h) => { size.current.content = h; }}
      onTouchStart={() => { if (size.current.content > size.current.box + 1) lock(true); }}
      onTouchEnd={release}
      onTouchCancel={release}
      onScrollEndDrag={release}
      onMomentumScrollEnd={release}
    >
      {children}
    </ScrollView>
  );
}
