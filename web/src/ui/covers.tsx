// Covers, book and series cards. The cover of the card that was clicked gets a view-transition-name, so it
// morphs into the detail page's cover (shared element transition) where the browser supports it.
import { useState } from "react";
import { Link } from "react-router";
import type { BookSummary, CoverRef, SeriesSummary, ShelfItem } from "@shared/api-types";
import { displayTitle, UNIT_WORD } from "@shared/api-client";
import { api } from "@/api";
import { authors, hue, pct } from "@/lib/format";
import { Icon } from "./icons";

let lastShared: string | null = null;
/** Cover images already shown this session: they appear at once when a page is shown again (no fade-in again). */
const shown = new Set<string>();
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
  const src = cover ? api.coverUrl(cover, w) : "";
  // A large cover (the book page) opens over the smaller one the card already showed: that copy is drawn at once
  // and the large one fades in over it. Without it the page (and the cover morph into it) showed only the placeholder
  // colour, often pale, until the large image loaded: a light flash on opening a book.
  const small = cover && w > 320 ? api.coverUrl(cover, 320) : "";
  const under = small && shown.has(small) ? small : "";
  const [ready, setReady] = useState(() => shown.has(src));
  const [needUnder] = useState(() => !shown.has(src)); // kept under while the large one fades in
  const [failed, setFailed] = useState(false);
  const h = hue(title);
  const bg = cover?.color ?? `linear-gradient(160deg, hsl(${h} 38% 46%), hsl(${(h + 40) % 360} 42% 30%))`;
  const showImg = cover && !failed;
  return (
    <div
      className={`cover${className ? ` ${className}` : ""}`}
      style={{ background: bg, viewTransitionName: shared ?? undefined } as React.CSSProperties}
    >
      {showImg && under && needUnder ? <img src={under} alt="" className="ready under" /> : null}
      {showImg ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          className={ready ? "ready" : ""}
          onLoad={() => {
            shown.add(src);
            setReady(true);
          }}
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
      <Cover cover={s.cover} title={s.name} sub={authors(s.authors)} shared={lastShared === name ? name : null} tag={tag ?? `${s.bookCount} ${UNIT_WORD[s.unit]}`} />
      <div className="t">{s.name}</div>
      <div className="a">{line ?? (s.unreadCount ? `${s.unreadCount} ${UNIT_WORD[s.unit]}未读` : authors(s.authors) || " ")}</div>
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

export function SeriesRow({ s }: { s: SeriesSummary }) {
  return (
    <Link to={`/series/${s.id}`} viewTransition className="lrow">
      <Cover cover={s.cover} title={s.name} w={160} />
      <div className="grow">
        <div className="t">{s.name}</div>
        <div className="s">{authors(s.authors) || " "}</div>
      </div>
      <div className="meta">{s.unreadCount ? `${s.unreadCount} ${UNIT_WORD[s.unit]}未读 · ` : ""}{s.bookCount} {UNIT_WORD[s.unit]}</div>
    </Link>
  );
}

/** One work of a shelf (GET /api/works, home "Recently added"): a series card, or a book card. */
export function WorkCard({ it, i = 0, tag, line }: { it: ShelfItem; i?: number; tag?: string | null; line?: string | null }) {
  if (it.series) return <SeriesCard s={it.series} i={i} tag={tag} line={line} />;
  if (it.book) return <BookCard b={it.book} i={i} />;
  return null;
}

export function WorkRow({ it }: { it: ShelfItem }) {
  if (it.series) return <SeriesRow s={it.series} />;
  if (it.book) return <BookRow b={it.book} />;
  return null;
}

export const workKey = (it: ShelfItem) => (it.series ? `s${it.series.id}` : `b${it.book?.id}`);
