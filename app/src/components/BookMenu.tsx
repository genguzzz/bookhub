// The More sheet for a book (long press on any book card, More on the book page). One host in the root
// layout; openBookMenu(book) shows it from anywhere. Everyone can remove a book from their own library; only admins
// move it to the trash (which hides it from every user).
import { useSyncExternalStore } from "react";
import { router } from "expo-router";
import * as Sharing from "expo-sharing";
import { ActionSheet, type SheetAction } from "./ActionSheet";
import { toast, toastError } from "./ui";
import { api, type BookSummary } from "@/lib/api";
import { invalidate } from "@/lib/query";
import { bookMeta, cacheSupported, cachedFor, canCache, download, pickFile, removeBook, isPinned, shareCopy } from "@/lib/bookCache";
import { authors } from "@/lib/format";
import { getSettings } from "@/lib/settings";
import { removeFromLibrary, removeMessage } from "@/lib/library";

let current: BookSummary | null = null;
const listeners = new Set<() => void>();
const set = (b: BookSummary | null) => {
  current = b;
  listeners.forEach((l) => l());
};
export const openBookMenu = (b: BookSummary) => set(b);

/**
 * Open the book file in another app (Books, other readers, Files) through the system share sheet. Uses the copy on
 * this phone, downloading it first (into the cache, not pinned). The share sheet is presented after the action sheet
 * has closed: UIKit cannot present over a modal that is being dismissed.
 */
async function shareFile(b: BookSummary) {
  let e = cachedFor(b.id);
  if (!e) {
    const book = await api.book(b.id);
    const files = book.files.filter(canCache);
    if (!files.length) throw new Error("这本书的格式只能在线逐页阅读，没有可分享的文件");
    const file = pickFile(files);
    e = await download(bookMeta(book), file);
  }
  const uri = shareCopy(e);
  setTimeout(() => void Sharing.shareAsync(uri).catch((err: unknown) => toastError("未能打开分享", err)), 400);
}

export function bookActions(b: BookSummary, opts: { detail?: boolean } = {}): SheetAction[] {
  const p = b.progress;
  const acts: SheetAction[] = [];
  acts.push({ label: p && !p.finished ? "继续阅读" : "阅读", icon: "book-outline", run: () => router.push(`/read/${b.id}`) });
  if (!opts.detail) acts.push({ label: "查看详情", icon: "information-circle-outline", run: () => router.push(`/book/${b.id}`) });
  if (p?.finished) {
    acts.push({ label: "标为未读", icon: "ellipse-outline", run: async () => { await api.clearProgress(b.id); invalidate(`book:${b.id}`); invalidate("home"); invalidate("books"); toast("已标为未读", b.title); } });
  } else {
    acts.push({ label: "标为已读", icon: "checkmark-done-outline", run: async () => { await api.setFinished(b.id, true); invalidate(`book:${b.id}`); invalidate("home"); invalidate("books"); toast("已标为已读", b.title); } });
  }
  if (cacheSupported) {
    acts.push({ label: "分享到其他 App", icon: "share-outline", note: "用“图书”或其他阅读器打开，或存到“文件”", run: () => shareFile(b) });
    if (isPinned(b.id)) {
      acts.push({ label: "删除本机副本", icon: "trash-bin-outline", note: "书库里的书不受影响", run: () => { removeBook(b.id); toast("已删除本机副本", b.title); } });
    } else {
      acts.push({
        label: "下载到本机",
        icon: "arrow-down-circle-outline",
        note: "没有网络时也能读，不会被自动清理",
        run: async () => {
          const book = await api.book(b.id);
          const file = book.files.find(canCache);
          if (!file) throw new Error("这本书的格式只能在线逐页阅读");
          toast("正在下载到本机", book.title);
          void download(bookMeta(book), file, { pin: true }).then(
            () => toast("已下载到本机", book.title),
            (e: unknown) => toast("未能下载到本机", e instanceof Error ? e.message : String(e), { label: "重试", onPress: () => set(b) }, true),
          );
        },
      });
    }
  }
  acts.push({
    label: "从书库移除",
    icon: "remove-circle-outline",
    destructive: true,
    note: "阅读进度和笔记会保留",
    confirm: { title: "从书库移除", message: removeMessage(b.title), ok: "移除" },
    run: async () => {
      await removeFromLibrary({ bookId: b.id });
      invalidate(`series:${b.series?.id ?? 0}`);
      toast("已从书库移除", b.title);
      if (opts.detail && router.canGoBack()) router.back();
    },
  });
  // the trash hides the book from everyone: admins only (docs/MULTIUSER.md §1)
  if (getSettings().userRole === "admin") {
    acts.push({
      label: "移到回收站",
      icon: "trash-outline",
      destructive: true,
      note: "可在 我的 → 回收站 恢复，文件不会删除",
      confirm: { title: "移到回收站", message: `《${b.title}》会从所有成员的书库里隐藏，可以在回收站恢复。`, ok: "移到回收站" },
      run: async () => {
        await api.deleteBook(b.id, false);
        invalidate("home");
        invalidate("books");
        invalidate(`series:${b.series?.id ?? 0}`);
        toast("已移到回收站", b.title, {
          label: "撤销",
          onPress: () =>
            void api.restore(b.id).then(
              () => { invalidate("home"); invalidate("books"); toast("已恢复", b.title); },
              (e: unknown) => toastError("未能恢复", e),
            ),
        });
        if (opts.detail && router.canGoBack()) router.back();
      },
    });
  }
  return acts;
}

export function BookMenuHost() {
  const b = useSyncExternalStore((l) => { listeners.add(l); return () => listeners.delete(l); }, () => current);
  if (!b) return null;
  return <ActionSheet visible onClose={() => set(null)} title={b.title} message={authors(b.authors) || undefined} actions={bookActions(b)} />;
}
