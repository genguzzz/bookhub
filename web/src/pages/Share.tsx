// Share link pages (docs/DESIGN.md §15 "Share links"), open without an account: /s/:token is the shared book,
// series (chapters grouped by volume) or list, /s/:token/b/:bookId a book of a shared series or list, /s/:token/read/:bookId/:fileId reads a file online. The header
// offers sign-in and a link to the home page (the library itself needs an account). A password share asks once; the password stays in
// this tab (sessionStorage) and the server's key goes on cover and file URLs.

import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import type { PublicBook, PublicBookCard, PublicFile, PublicSeries, PublicShare } from "@shared/api-types";
import { groupByVolume, UNIT_WORD } from "@shared/api-client";
import { DEFAULT_READER_SETTINGS, type OpenBook } from "@shared/reader-protocol";
import { api, ApiError } from "@/api";
import { READER_URL } from "@/lib/readerUrl";
import { bytes, date } from "@/lib/format";
import { Icon } from "@/ui/icons";
import { Empty, ErrorState } from "@/ui/kit";
import { HeroSkeleton } from "@/ui/skeleton";
import { isDark } from "@/theme/theme";
import { safeArea, useReaderFrame } from "./Reader";

const pwKey = (token: string) => `share-pw:${token}`;
const withQ = (u: string, q: string) => u + (u.includes("?") ? "&" : "?") + q;

function Frame({ children }: { children: React.ReactNode }) {
  return (
    <div className="pub">
      <header className="pubbar">
        <Link to="/" className="brand" style={{ padding: 0 }}><img className="logo" src="/icon-192.png" alt="" />书库</Link>
        <span className="spacer" />
        <Link className="btn ghost" to="/">去首页</Link>
        <Link className="btn primary" to="/login?next=/">登录</Link>
      </header>
      <main className="pubmain">{children}</main>
      <footer className="pubfoot small faint">通过书库的分享链接打开 · 浏览整个书库需要登录</footer>
    </div>
  );
}

function PubCover({ url, title, w = 320 }: { url: string | null; title: string; w?: number }) {
  const [ready, setReady] = useState(false);
  const [failed, setFailed] = useState(false);
  return (
    <div className="cover">
      {url && !failed ? <img src={withQ(url, `w=${w}`)} alt="" className={ready ? "ready" : ""} onLoad={() => setReady(true)} onError={() => setFailed(true)} /> : (
        <div className="ph-cover"><b>{title}</b></div>
      )}
    </div>
  );
}

/** The share (asks for the password when it needs one). */
function useShare(token: string) {
  const [state, setState] = useState<{ data?: PublicShare; error?: unknown; needPw?: boolean; wrong?: boolean }>({});
  const load = async (pw?: string) => {
    const saved = pw ?? sessionStorage.getItem(pwKey(token)) ?? undefined;
    try {
      const data = await api.publicShare(token, saved);
      if (saved) sessionStorage.setItem(pwKey(token), saved);
      setState({ data });
    } catch (e) {
      if (e instanceof ApiError && e.code === "share_password") setState({ needPw: true, wrong: !!pw });
      else setState({ error: e });
    }
  };
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token]);
  return { ...state, submit: (pw: string) => load(pw) };
}

function Gone({ error }: { error: unknown }) {
  if (error instanceof ApiError && (error.code === "share_expired" || error.status === 404))
    return <Empty icon="link" title="链接已失效" body={error.message} action={<Link className="btn primary" to="/login?next=/">登录书库</Link>} />;
  return <ErrorState error={error} retry={() => location.reload()} />;
}

function Password({ wrong, submit }: { wrong?: boolean; submit: (pw: string) => void }) {
  const [pw, setPw] = useState("");
  return (
    <form className="card pubpw" onSubmit={(e) => { e.preventDefault(); if (pw.trim()) submit(pw.trim()); }}>
      <Icon name="key" />
      <h2>这个分享需要密码</h2>
      <input className="input" type="password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} placeholder="输入访问密码" />
      {wrong ? <div className="small" style={{ color: "var(--danger)" }}>密码不对，请再试一次</div> : null}
      <button className="btn primary lg" type="submit">打开</button>
    </form>
  );
}

function BookView({ token, b, share }: { token: string; b: PublicBook; share: PublicShare }) {
  const nav = useNavigate();
  const readable = b.files.find((f) => f.engine === "foliate") ?? b.files.find((f) => f.engine === "pdf") ?? b.files.find((f) => !!f.pages) ?? null;
  const meta = [b.series, b.publisher, b.publishedDate?.slice(0, 4), b.language].filter(Boolean).join(" · ");
  return (
    <div className="hero">
      <PubCover url={b.coverUrl} title={b.title} w={640} />
      <div style={{ minWidth: 0 }}>
        <h1>{b.title}</h1>
        {b.subtitle ? <div className="muted">{b.subtitle}</div> : null}
        <div className="people">{b.authors.join("、")}</div>
        {meta ? <div className="small muted" style={{ marginTop: 6 }}>{meta}</div> : null}
        {b.rating !== null || b.genres.length ? (
          <div className="chips" style={{ marginTop: 10 }}>
            {b.rating !== null ? <span className="chip">★ {b.rating.toFixed(1)}{b.ratingSource === "douban" ? " 豆瓣" : ""}</span> : null}
            {b.genres.map((g) => <span key={g} className="chip">{g}</span>)}
          </div>
        ) : null}
        <div className="actions">
          {readable ? (
            <button className="btn primary lg" onClick={() => nav(`/s/${token}/read/${b.id}/${readable.id}`)}>
              <Icon name="read" size="sm" />在线阅读
            </button>
          ) : null}
          {share.allowDownload ? b.files.map((f: PublicFile) => (
            <a key={f.id} className="btn lg" href={withQ(f.url, "download=1")} download>
              <Icon name="download" size="sm" />{f.format.toUpperCase()} · {bytes(f.size)}
            </a>
          )) : null}
        </div>
        {b.description ? <p className="desc" style={{ marginTop: 16 }}>{b.description}</p> : null}
        {b.tags.length ? <div className="chips" style={{ marginTop: 12 }}>{b.tags.slice(0, 16).map((t) => <span key={t} className="chip">{t}</span>)}</div> : null}
        <div className="small faint" style={{ marginTop: 18 }}>
          {share.sharedBy} 分享{share.expiresAt ? ` · ${date(share.expiresAt).split(" ")[0]} 前有效` : ""}
        </div>
      </div>
    </div>
  );
}

const SERIES_STATUS = { ongoing: "连载中", completed: "已完结", unknown: null } as const;

/** "Chapter 12" / "Volume 3" for a numbered card whose title does not say it already. */
function unitLabel(b: PublicBookCard): string {
  if (b.index == null || b.unit === "book") return b.title;
  const n = `第 ${b.index} ${UNIT_WORD[b.unit]}`;
  return b.title.includes(String(b.index)) ? b.title : `${n} ${b.title}`;
}

function SeriesView({ token, s, share }: { token: string; s: PublicSeries; share: PublicShare }) {
  const counts = { book: 0, volume: 0, chapter: 0 };
  for (const b of s.books) counts[b.unit]++;
  const unit = counts.chapter >= Math.max(counts.volume, counts.book) && counts.chapter ? "chapter" : counts.volume >= counts.book && counts.volume ? "volume" : "book";
  const status = SERIES_STATUS[s.status];
  return (
    <>
      <div className="hero">
        <PubCover url={s.coverUrl} title={s.name} w={640} />
        <div style={{ minWidth: 0 }}>
          <div className="small muted">系列</div>
          <h1>{s.name}</h1>
          <div className="people">{s.authors.join("、")}</div>
          <div className="chips" style={{ marginTop: 10 }}>
            {status ? <span className={`chip${s.status === "ongoing" ? " warn" : " ok"}`}>{status}</span> : null}
            <span className="chip">共 {s.books.length} {UNIT_WORD[unit]}</span>
          </div>
          {s.books[0] ? (
            <div className="actions">
              <Link className="btn primary lg" to={`/s/${token}/b/${s.books[0].id}`}>
                <Icon name="read" size="sm" />从{s.books[0].index != null && s.books[0].unit !== "book" ? `第 ${s.books[0].index} ${UNIT_WORD[s.books[0].unit]}` : "第一本"}开始
              </Link>
            </div>
          ) : null}
          {s.description ? <p className="desc clamp" style={{ marginTop: 16 }}>{s.description}</p> : null}
          <div className="small faint" style={{ marginTop: 18 }}>
            {share.sharedBy} 分享{share.expiresAt ? ` · ${date(share.expiresAt).split(" ")[0]} 前有效` : ""}
          </div>
        </div>
      </div>
      {!s.books.length ? <Empty icon="books" title="这个系列还没有内容" /> : null}
      {groupByVolume(s.books).map((g, gi) => (
        <section key={gi} className="section">
          <div className="section-h">
            <h2>{g.volume != null ? `第 ${g.volume} 卷` : gi === 0 ? "全部" : "其他"}</h2>
            <span className="small faint">{g.books.length} {UNIT_WORD[g.books[0].unit]}</span>
          </div>
          {g.books.every((b) => b.unit === "chapter") ? (
            <div className="chgrid">
              {g.books.map((b) => (
                <Link key={b.id} to={`/s/${token}/b/${b.id}`} className="chtile" title={b.title}>
                  <b>{b.index ?? "–"}</b>
                  <span>{b.title}</span>
                </Link>
              ))}
            </div>
          ) : (
            <div className="bgrid">
              {g.books.map((b, i) => (
                <Link key={b.id} to={`/s/${token}/b/${b.id}`} className="bcard" style={{ "--i": Math.min(i, 30) } as React.CSSProperties}>
                  <PubCover url={b.coverUrl} title={b.title} />
                  <div className="t">{unitLabel(b)}</div>
                  <div className="a">{b.authors.join("、") || "\u00a0"}</div>
                </Link>
              ))}
            </div>
          )}
        </section>
      ))}
    </>
  );
}

export function SharePage() {
  const { token = "" } = useParams();
  const s = useShare(token);
  const d = s.data;
  useEffect(() => {
    if (d) document.title = `${d.title} · 书库`;
  }, [d]);
  return (
    <Frame>
      {s.error ? <Gone error={s.error} /> : null}
      {s.needPw ? <Password wrong={s.wrong} submit={s.submit} /> : null}
      {!d && !s.error && !s.needPw ? <HeroSkeleton back={false} actions={2} /> : null}
      {d?.book ? <BookView token={token} b={d.book} share={d} /> : null}
      {d?.series ? <SeriesView token={token} s={d.series} share={d} /> : null}
      {d?.collection ? (
        <>
          <div className="ph">
            <div className="small muted">书单</div>
            <h1>{d.collection.name}</h1>
            <div className="sub">{d.sharedBy} 分享 · {d.collection.books.length} 本{d.expiresAt ? ` · ${date(d.expiresAt).split(" ")[0]} 前有效` : ""}</div>
          </div>
          {!d.collection.books.length ? <Empty icon="collection" title="书单是空的" /> : (
            <div className="bgrid">
              {d.collection.books.map((b, i) => (
                <Link key={b.id} to={`/s/${token}/b/${b.id}`} className="bcard" style={{ "--i": Math.min(i, 30) } as React.CSSProperties}>
                  <PubCover url={b.coverUrl} title={b.title} />
                  <div className="t">{b.title}</div>
                  <div className="a">{b.authors.join("、") || " "}</div>
                </Link>
              ))}
            </div>
          )}
        </>
      ) : null}
    </Frame>
  );
}

export function ShareBookPage() {
  const { token = "", bookId = "" } = useParams();
  const s = useShare(token);
  const [book, setBook] = useState<{ b?: PublicBook; error?: unknown }>({});
  useEffect(() => {
    if (!s.data) return;
    api.publicShareBook(token, Number(bookId), s.data.key).then((b) => setBook({ b }), (error) => setBook({ error }));
  }, [s.data, token, bookId]);
  return (
    <Frame>
      {s.data?.collection || s.data?.series ? (
        <Link className="back" to={`/s/${token}`}><Icon name="back" size="sm" />{s.data.collection?.name ?? s.data.series?.name}</Link>
      ) : null}
      {s.error || book.error ? <Gone error={s.error ?? book.error} /> : null}
      {s.needPw ? <Password wrong={s.wrong} submit={s.submit} /> : null}
      {!book.b && !s.error && !book.error && !s.needPw ? <HeroSkeleton back={false} actions={2} /> : null}
      {book.b && s.data ? <div style={{ marginTop: 12 }}><BookView token={token} b={book.b} share={s.data} /></div> : null}
    </Frame>
  );
}

/** Online reading from a share: the reader with the share's file URL; nothing is saved. */
export function ShareReaderPage() {
  const { token = "", bookId = "", fileId = "" } = useParams();
  const nav = useNavigate();
  const s = useShare(token);
  const [error, setError] = useState<unknown>(null);
  const [open, setOpen] = useState<Record<string, unknown> | null>(null);
  const back = () => nav(s.data?.kind !== "book" ? `/s/${token}/b/${bookId}` : `/s/${token}`, { replace: true });
  const { frame, loaded, post } = useReaderFrame((m, post) => {
    if (m.type === "ready" && open) post(open);
    if (m.type === "closed") back();
  });
  useEffect(() => {
    if (!s.data) return;
    (async () => {
      try {
        const b = s.data!.book?.id === Number(bookId) ? s.data!.book! : await api.publicShareBook(token, Number(bookId), s.data!.key);
        const f = b.files.find((x) => x.id === Number(fileId));
        if (!f) throw new Error("分享里没有这个文件");
        const book: OpenBook = {
          bookId: null,
          fileId: null,
          title: b.title,
          format: f.format,
          engine: f.engine,
          url: f.engine === "comic" ? null : f.url,
          pages: f.pages,
          direction: b.readingDirection,
        };
        const msg = { type: "open", book, settings: DEFAULT_READER_SETTINGS, annotations: [], device: { platform: "web", safeArea: safeArea(), systemDark: isDark() } };
        setOpen(msg);
        post(msg);
      } catch (e) {
        setError(e);
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.data, token, bookId, fileId]);
  if (s.error || error) return <Frame><Gone error={s.error ?? error} /></Frame>;
  if (s.needPw) return <Frame><Password wrong={s.wrong} submit={s.submit} /></Frame>;
  return (
    <>
      <iframe ref={frame} className="reader-frame" src={READER_URL} title="阅读器" allow="fullscreen" onLoad={() => frame.current?.focus()} />
      {!loaded ? <div className="reader-veil" /> : null}
    </>
  );
}
