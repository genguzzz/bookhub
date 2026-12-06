// Search: the library (full-text, pinyin) and every enabled online source, each in its own tab.
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Link, useSearchParams } from "react-router";
import type { SourceInfo } from "@shared/api-types";
import { api } from "@/api";
import { useLoad } from "@/lib/hooks";
import { BookCard, SeriesCard } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Empty, ErrorState } from "@/ui/kit";
import { BookGridSkeleton, SectionHeadSkeleton } from "@/ui/skeleton";
import { SourceResults, useSourceSearch } from "@/sources/parts";
import { searchableSources } from "@shared/api-client";

export function SearchPage() {
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const tab = params.get("tab") ?? "library";
  const sources = useLoad(() => api.sources(), []);
  const [bar, setBar] = useState<HTMLDivElement | null>(null);
  const enabled = searchableSources(sources.data ?? []);
  const setTab = (t: string) => {
    const p = new URLSearchParams(params);
    if (t === "library") p.delete("tab");
    else p.set("tab", t);
    setParams(p, { replace: true });
  };
  if (!q.trim()) return <Empty icon="search" title="搜索书库和在线来源" body="在上方输入书名、作者、系列、ISBN 或拼音首字母。" />;
  return (
    <>
      <div className="ph">
        <h1>「{q}」的搜索结果</h1>
      </div>
      <div className="tabs" role="tablist" ref={setBar}>
        <button className={tab === "library" ? "on" : ""} onClick={() => setTab("library")}>
          <Icon name="library" size="sm" />
          书库
        </button>
      </div>
      {tab === "library" ? <LocalResults q={q} /> : null}
      {bar ? enabled.map((s) => <SourceSearch key={s.id} s={s} q={q} on={tab === s.id} onClick={() => setTab(s.id)} bar={bar} />) : null}
    </>
  );
}

/** One source: its tab (portalled into the tab bar) and, when selected, its results with its own count or error. */
function SourceSearch({ s, q, on, onClick, bar }: { s: SourceInfo; q: string; on: boolean; onClick: () => void; bar: HTMLElement }) {
  // a source is asked only once its tab has been opened for this query (no requests to sites the user did not pick)
  const [asked, setAsked] = useState(on);
  useEffect(() => setAsked(on), [q]);
  useEffect(() => {
    if (on) setAsked(true);
  }, [on]);
  const r = useSourceSearch(s.id, q, {}, asked);
  return (
    <>
      {createPortal(
        <button className={on ? "on" : ""} onClick={onClick} role="tab">
          <Icon name={s.kind === "comic" ? "comic" : "books"} size="sm" />
          {s.name}
          {r.busy && !r.done ? <span className="spin" style={{ width: 12, height: 12 }} /> : r.error ? <span className="status-dot err" /> : r.done ? <span className="chip" style={{ height: 20, padding: "0 7px" }}>{r.total ?? r.items.length}{r.hasMore && r.total === null ? "+" : ""}</span> : null}
        </button>,
        bar,
      )}
      {on ? <SourceResults sourceId={s.id} s={r} /> : null}
    </>
  );
}

function LocalResults({ q }: { q: string }) {
  const res = useLoad(() => api.search(q, { limit: 40 }), [q]);
  if (res.error) return <ErrorState error={res.error} retry={res.reload} />;
  if (!res.data)
    return (
      <section className="section" style={{ marginTop: 0 }}>
        <SectionHeadSkeleton w={40} />
        <BookGridSkeleton n={8} />
      </section>
    );
  const { books, series, persons } = res.data;
  if (!books.length && !series.length && !persons.length)
    return <Empty icon="search" title="书库里没有找到" body="可以切到右边的在线来源标签，从网上找这本书。" />;
  return (
    <div className={res.fresh ? "enter" : undefined}>
      {persons.length ? (
        <section className="section" style={{ marginTop: 0 }}>
          <div className="section-h">
            <h2>作者</h2>
          </div>
          <div className="chips">
            {persons.map((p) => (
              <Link key={p.id} to={`/persons/${p.id}`} className="chip" style={{ height: 34, padding: "0 14px", fontSize: 14 }}>
                <Icon name="person" size="sm" />
                {p.name}
                <span className="faint">{p.bookCount}</span>
              </Link>
            ))}
          </div>
        </section>
      ) : null}
      {series.length ? (
        <section className="section" style={persons.length ? undefined : { marginTop: 0 }}>
          <div className="section-h">
            <h2>作品</h2>
          </div>
          <div className="bgrid">
            {series.map((s, i) => (
              <SeriesCard key={s.id} s={s} i={i} />
            ))}
          </div>
        </section>
      ) : null}
      {books.length ? (
        <section className="section" style={persons.length || series.length ? undefined : { marginTop: 0 }}>
          <div className="section-h">
            <h2>书籍</h2>
          </div>
          <div className="bgrid">
            {books.map((b, i) => (
              <BookCard key={b.id} b={b} i={i} />
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
}
