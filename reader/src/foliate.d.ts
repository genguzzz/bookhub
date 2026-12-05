// The vendored foliate-js is plain JavaScript (vendor/foliate-js). Its modules are typed loosely here; the
// text engine is the only place that touches them.
/* eslint-disable @typescript-eslint/no-explicit-any */
declare module "foliate/*" {
  /** Also takes a file-like object with name, type, size and slice() (reader/src/remote.ts RemoteFile). */
  export const makeBook: (file: File | Blob | string | { name: string; type: string; size: number; slice: (a?: number, b?: number) => unknown }) => Promise<any>;
  export const Overlayer: any;
  export const compare: (a: string, b: string) => number;
  export const configure: (o: Record<string, unknown>) => void;
  export const ZipReader: any;
  export const BlobReader: any;
  export const BlobWriter: any;
}
