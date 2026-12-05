// Covers, book and series cards. The cover of the card that was clicked gets a view-transition-name, so it
// morphs into the detail page's cover (shared element transition) where the browser supports it.
import { useState } from "react";
import { Link } from "react-router";
import type { BookSummary, CoverRef, SeriesSummary } from "@shared/api-types";
import { displayTitle } from "@shared/api-client";
import { api } from "@/api";
import { authors, hue, pct } from "@/lib/format";
import { Icon } from "./icons";

let lastShared: string | null = null;
export const sharedName = (kind: "book" | "series", id: number) => `cover-${kind}-${id}`;

export function Cover({ cover, title, sub, w = 320, progress, finished, shared, tag, className }: {
  cover: CoverRef | null;
  title: string;
  sub?: string;
  w?: 160 | 320 | 640;
  progress?: number | null;
  finished?: boolean;
  shared?: string | null;
  tag?: string | null;
  className?: string;
}) {
  const [ready, setReady] = useState(false);
  const [failed, setFailed] = useState(false);
  const h = hue(title);
  const bg = cover?.color ?? `linear-gradient(160deg, hsl(${h} 38% 46%), hsl(${(h + 40) % 360} 42% 30%))`;
  const showImg = cover && !failed;
  return (
    <div
      className={`cover${className ? ` ${className}` : ""}`}
      style={{ background: bg, viewTransitionName: shared ?? undefined } as React.CSSProperties}
    >
      {showImg ? (
        <img
          src={api.coverUrl(cover, w)}
          alt=""
          loading="lazy"
          decoding="async"
          className={ready ? "ready" : ""}
          onLoad={() => setReady(true)}
          onError={() => {
            console.warn("[web] cover failed", cover.url);
            setFailed(true);
          }}
        />
      ) : (
        <div className="ph-cover">
          <b>{title}</b>
          {sub ? <small>{sub}</small> : null}
        </div>
      )}
      {tag ? <span className="tagline">{tag}</span> : null}
      {finished ? (
        <span className="done" title="已读完">
          <Icon name="check" size="sm" />
        </span>
      ) : progress ? (
        <span className="prog" title={`已读 ${pct(progress)}`}>
          <i style={{ width: `${Math.max(3, progress * 100)}%` }} />
        </span>
      ) : null}
    </div>
  );
}

export function BookCard({ b, i = 0, showSeries }: { b: BookSummary; i?: number; showSeries?: boolean }) {
  const name = sharedName("book", b.id);
  return (
    <Link to={`/books/${b.id}`} viewTransition className="bcard" style={{ "--i": Math.min(i, 30) } as React.CSSProperties} onClick={() => (lastShared = name)}>
      <Cover cover={b.cover} title={displayTitle(b)} sub={authors(b.authors)} progress={b.progress?.percentage} finished={b.progress?.finished} shared={lastShared === name ? name : null} tag={showSeries && b.series?.index != null ? `#${b.series.index}` : b.status !== "ok" ? (b.status === "missing" ? "文件缺失" : "出错") : null} />
      <div className="t">{showSeries ? b.title : displayTitle(b)}</div>
      <div className="a">{authors(b.authors) || " "}</div>
    </Link>
  );
}

/** tag: the cover badge (default the book count); line: the line under the name (default unread / authors). */
export function SeriesCard({ s, i = 0, tag, line }: { s: SeriesSummary; i?: number; tag?: string | null; line?: string | null }) {
  const name = sharedName("series", s.id);
  return (
    <Link to={`/series/${s.id}`} viewTransition className="bcard" style={{ "--i": Math.min(i, 30) } as React.CSSProperties} onClick={() => (lastShared = name)}>
      <Cover cover={s.cover} title={s.name} sub={authors(s.authors)} shared={lastShared === name ? name : null} tag={tag ?? `${s.bookCount} ${s.kind === "comic" ? "话/卷" : "本"}`} />
      <div className="t">{s.name}</div>
      <div className="a">{line ?? (s.unreadCount ? `${s.unreadCount} 本未读` : authors(s.authors) || " ")}</div>
    </Link>
  );
}

export function BookRow({ b, right }: { b: BookSummary; right?: React.ReactNode }) {
  return (
    <Link to={`/books/${b.id}`} viewTransition className="lrow">
      <Cover cover={b.cover} title={displayTitle(b)} w={160} progress={b.progress?.percentage} finished={b.progress?.finished} />
      <div className="grow">
        <div className="t">{displayTitle(b)}</div>
        <div className="s">
          {[authors(b.authors), b.series ? `${b.series.name}${b.series.index != null ? ` #${b.series.index}` : ""}` : null].filter(Boolean).join(" · ") || " "}
        </div>
      </div>
      <div className="meta">{right ?? (b.progress ? (b.progress.finished ? "已读完" : pct(b.progress.percentage)) : b.formats.join(" / ").toUpperCase())}</div>
    </Link>
  );
}
