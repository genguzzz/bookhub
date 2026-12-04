// The reader bundle in a WKWebView (docs/READER.md §2, app column). Messages are JSON strings both ways:
// host → reader with webview.postMessage, reader → host with window.ReactNativeWebView.postMessage.
// Web builds use ReaderFrame.web.tsx (an iframe) instead.
import { forwardRef, useImperativeHandle, useMemo, useRef, type ComponentType, type Ref } from "react";
import { Linking } from "react-native";
import { WebView, type WebViewMessageEvent, type WebViewProps } from "react-native-webview";
import type { HostToReader, ReaderToHost } from "@shared/reader-protocol";
import { isReaderMessage } from "@shared/reader-protocol";
import { logger } from "@/lib/log";
import type { ReaderFrameHandle, ReaderFrameProps } from "./types";

const log = logger("reader-frame");

// react-native-webview 14.0.1 declares `WebView<P = undefined>` with props `WebViewProps & P`, which is
// `never` for the default P; this is the same component with its real props.
const Web = WebView as unknown as ComponentType<WebViewProps & { ref?: Ref<WebView> }>;

export const ReaderFrame = forwardRef<ReaderFrameHandle, ReaderFrameProps>(function ReaderFrame({ uri, localDir, background, onMessage, onLoadError }, ref) {
  const web = useRef<WebView>(null);
  useImperativeHandle(ref, () => ({
    post: (msg: HostToReader) => web.current?.postMessage(JSON.stringify(msg)),
    reload: () => web.current?.reload(),
  }));
  const page = uri.split("#")[0];
  const source = useMemo(() => ({ uri }), [uri]); // a new object would make the WebView compare sources each render
  return (
    <Web
      ref={web}
      source={source}
      originWhitelist={["*"]}
      style={{ flex: 1, backgroundColor: background }}
      containerStyle={{ backgroundColor: background }}
      onMessage={(e: WebViewMessageEvent) => {
        let msg: unknown;
        try {
          msg = JSON.parse(e.nativeEvent.data);
        } catch {
          log.warn("non-JSON message from reader", e.nativeEvent.data.slice(0, 200));
          return;
        }
        if (isReaderMessage(msg)) onMessage(msg as ReaderToHost);
        else log.warn("unknown message from reader", msg);
      }}
      onError={(e: { nativeEvent: { description?: string } }) => onLoadError(e.nativeEvent.description || "未能打开阅读器")}
      onHttpError={(e: { nativeEvent: { statusCode: number } }) => onLoadError(`阅读器页面返回 ${e.nativeEvent.statusCode}`)}
      onContentProcessDidTerminate={() => {
        log.warn("web content process terminated, reloading");
        onLoadError("阅读器意外退出");
      }}
      // Only the reader page itself loads in the WebView; any other navigation goes to the system browser.
      onShouldStartLoadWithRequest={(r: { url: string }) => {
        if (r.url.split("#")[0] === page || r.url.startsWith("about:") || r.url.startsWith("blob:") || r.url.startsWith("data:")) return true;
        log.info("external link", r.url.slice(0, 120));
        void Linking.openURL(r.url);
        return false;
      }}
      scrollEnabled={false}
      bounces={false}
      overScrollMode="never"
      contentInsetAdjustmentBehavior="never"
      automaticallyAdjustContentInsets={false}
      allowsBackForwardNavigationGestures={false}
      allowsLinkPreview={false}
      setSupportMultipleWindows={false}
      keyboardDisplayRequiresUserAction={false}
      hideKeyboardAccessoryView
      allowsInlineMediaPlayback
      mediaPlaybackRequiresUserAction
      webviewDebuggingEnabled={__DEV__}
      // the bundled reader page (file://) reads the cached book files under the same root
      allowFileAccess={!!localDir}
      allowingReadAccessToURL={localDir}
      allowFileAccessFromFileURLs={!!localDir}
      allowUniversalAccessFromFileURLs={!!localDir}
    />
  );
});
