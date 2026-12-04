import type { HostToReader, ReaderToHost } from "@shared/reader-protocol";

export interface ReaderFrameHandle {
  post: (msg: HostToReader) => void;
  reload: () => void;
}

export interface ReaderFrameProps {
  uri: string; // the reader page: the copy bundled with the app (file://, lib/readerBundle.ts); web: `${server}/reader/reader.html`
  localDir?: string; // file:// root the page may read: the reader bundle and the cached books (lib/bookCache.ts cacheRoot)
  background: string;
  onMessage: (msg: ReaderToHost) => void;
  onLoadError: (message: string) => void;
}
