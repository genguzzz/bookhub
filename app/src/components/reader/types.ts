import type { HostToReader, ReaderToHost } from "@shared/reader-protocol";

export interface ReaderFrameHandle {
  post: (msg: HostToReader) => void;
  reload: () => void;
}

export interface ReaderFrameProps {
  uri: string; // the reader page: `${server}/reader/reader.html`, or the offline copy (file://)
  localDir?: string; // file:// directory the offline page may read
  background: string;
  onMessage: (msg: ReaderToHost) => void;
  onLoadError: (message: string) => void;
}
