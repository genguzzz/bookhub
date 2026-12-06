// Find sources on an index item's page (Douban Books, WeChat Read, Open Library, Bangumi, AniList): the server searches every enabled
// download source of the item's kind (API.md §7 "Find sources"); each source shows its results or its own error. A result
// opens that source's item page, where the existing download / import actions are.
import { useEffect, useState } from "react";
import { Link } from "react-router";
import type { FindGroup, FindResult } from "@shared/api-types";
import { ApiError } from "@/api";
import type { Loaded } from "@/lib/hooks";
import { Icon } from "@/ui/icons";
import { Empty } from "@/ui/kit";
import { SourceGridSkeleton } from "@/ui/skeleton";
import { SourceError, SourceItemCard } from "./parts";

const PREVIEW = 6;

export function FindSection({ sourceId, find, onQuery }: { sourceId: string; find: Loaded<FindResult | null>; onQuery: (q: string | undefined) => void }) {
  const r = find.data;
  const [text, setText] = useState("");
  useEffect(() => {
    if (r) setText(r.query);
  }, [r]);
  const busy = find.loading;
  return (
    <section className="section">
      <div className="section-h">
        <h2>找资源</h2>
        {busy && r ? <span className="spin" style={{ width: 14, height: 14 }} /> : null}
      </div>
      <form
        className="find-q"
        onSubmit={(e) => {
          e.preventDefault();
          const q = text.trim();
          onQuery(q && q !== r?.queries[0] ? q : undefined);
        }}
      >
        <div className="gsearch" style={{ maxWidth: 420, flex: "1 1 260px" }}>
          <Icon name="search" size="sm" />
          <input value={text} onChange={(e) => setText(e.target.value)} placeholder="在下载来源里搜索" enterKeyHint="search" aria-label="找资源的关键词" />
        </div>
        {r?.queries.map((q) => (
          <button key={q} type="button" className={`chip${q === r.query ? " on" : ""}`} onClick={() => { setText(q); onQuery(q === r.queries[0] ? undefined : q); }}>
            {q}
          </button>
        ))}
      </form>
      {r?.inLibrary ? (
        <div className="notice" style={{ background: "var(--success-soft)", marginBottom: 6 }}>
          <Icon name="check" size="sm" />
          <span style={{ flex: 1 }}>这本书已在书库</span>
          <Link className="btn sm" to={r.inLibrary.bookId ? `/books/${r.inLibrary.bookId}` : `/series/${r.inLibrary.seriesId}`}>
            查看
          </Link>
        </div>
      ) : null}
      {find.error ? <SourceError error={find.error} sourceId={sourceId} retry={find.reload} /> : null}
      {!r && !find.error ? (
        <>
          <div className="small muted" style={{ marginBottom: 10 }}>正在各下载来源里搜索…</div>
          <SourceGridSkeleton n={4} />
        </>
      ) : null}
      {r && !r.groups.length ? <Empty icon="download" title={`没有可用的${r.kind === "comic" ? "漫画" : "电子书"}下载来源`} body="在 设置 → 来源 里启用或设置下载来源。" /> : null}
      {r?.groups.map((g) => <Group key={g.sourceId} g={g} query={r.query} kind={r.kind} retry={find.reload} />)}
    </section>
  );
}

function Group({ g, query, kind, retry }: { g: FindGroup; query: string; kind: string; retry: () => void }) {
  const [all, setAll] = useState(false);
  const err = g.error ? new ApiError(0, g.error.code, g.error.message, g.error.action) : null;
  const items = g.items ?? []; // older servers sent null for a source that found nothing
  const shown = all ? items : items.slice(0, PREVIEW);
  const count = g.total ?? items.length;
  return (
    <div className="find-src">
      <h3>
        {g.sourceName}
        {!err ? <span className="chip" style={{ height: 20, padding: "0 7px" }}>{count}{g.hasMore && g.total === null ? "+" : ""}</span> : null}
        <span className="spacer" />
        {items.length > PREVIEW && !all ? (
          <button className="btn ghost sm" onClick={() => setAll(true)}>显示全部 {items.length} 条</button>
        ) : null}
        {g.hasMore ? (
          <Link className="btn ghost sm" to={`/discover?${new URLSearchParams({ ...(kind === "comic" ? { kind } : {}), source: g.sourceId, q: query })}`}>
            在{g.sourceName}里搜索
          </Link>
        ) : null}
      </h3>
      {err ? <SourceError error={err} sourceId={g.sourceId} retry={retry} /> : null}
      {!err && !items.length ? <div className="small muted">没有找到</div> : null}
      {shown.length ? (
        <div className="sgrid">
          {shown.map((it, i) => (
            <SourceItemCard key={it.id} item={it} i={i} />
          ))}
        </div>
      ) : null}
    </div>
  );
}
