// The home page: continue reading, recently added (by work: a series batch is one card), libraries.
import { Link } from "react-router";
import { api } from "@/api";
import { useMe } from "@/lib/auth";
import { authors, pct, ago } from "@/lib/format";
import { useLoad, useReloadOn } from "@/lib/hooks";
import { displayTitle, newBooksLabel } from "@shared/api-client";
import { Cover, WorkCard, workKey } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Empty, ErrorState } from "@/ui/kit";
import { ContSkeleton, SectionHeadSkeleton, ShelfSkeleton } from "@/ui/skeleton";

export function Home() {
  const me = useMe();
  const home = useLoad(() => api.home(), []);
  useReloadOn(home.reload, (ev) => ev.type === "library.changed" || ev.type === "progress.updated");
  const h = home.data;
  const hour = new Date().getHours();
  const greet = hour < 6 ? "夜深了" : hour < 12 ? "早上好" : hour < 18 ? "下午好" : "晚上好";
  return (
    <>
      <div className="ph">
        <h1>
          {greet}，{me.name}
        </h1>
      </div>
      {home.error ? <ErrorState error={home.error} retry={home.reload} /> : null}
      {!h && !home.error ? (
        <>
          <section className="section">
            <SectionHeadSkeleton w={72} />
            <ContSkeleton n={2} />
          </section>
          <section className="section">
            <SectionHeadSkeleton w={72} />
            <ShelfSkeleton />
          </section>
        </>
      ) : null}
      <div className={home.fresh ? "enter" : undefined}>
      {h && !h.libraries.length ? (
        <Empty
          icon="library"
          title="还没有书库"
          body={me.role === "admin" ? "添加一个放电子书或漫画的文件夹，书库会自动扫描并整理。" : "请让管理员先添加书库。"}
          action={me.role === "admin" ? <Link className="btn primary" to="/settings/libraries">添加书库</Link> : null}
        />
      ) : null}
      {h && h.libraries.length && !h.libraries.some((l) => l.bookCount) ? (
        <Empty
          icon="discover"
          title="你的书库还是空的"
          body="在找书里搜索想读的书。服务器上已有的书可以直接加入书库，不用下载。"
          action={<Link className="btn primary" to="/discover">去找书</Link>}
        />
      ) : null}
      {h && h.continueReading.length ? (
        <section className="section">
          <div className="section-h">
            <h2>继续阅读</h2>
          </div>
          <div className="cont">
            {h.continueReading.slice(0, 6).map((b, i) => (
              <Link key={b.id} to={`/read/${b.id}`} className="card" style={{ "--i": i * 2 } as React.CSSProperties}>
                <Cover cover={b.cover} title={displayTitle(b)} w={160} />
                <div className="info">
                  <b>{displayTitle(b)}</b>
                  <span>{authors(b.authors) || " "}</span>
                  <div className="bar">
                    <i style={{ width: pct(b.progress?.percentage ?? 0) }} />
                  </div>
                  <span className="small faint">
                    已读 {pct(b.progress?.percentage ?? 0)} · {ago(b.progress?.updatedAt)}
                  </span>
                </div>
                <Icon name="play" />
              </Link>
            ))}
          </div>
        </section>
      ) : null}
      {h && h.recent.length ? (
        <section className="section">
          <div className="section-h">
            <h2>最近添加</h2>
          </div>
          {/* by work: a comic imported with its chapters is one series card ("12 new chapters") */}
          <div className="hrow">
            {h.recent.map((it, i) => (
              <WorkCard key={workKey(it)} it={it} i={i} tag={newBooksLabel(it)} line={it.series ? authors(it.series.authors) || "\u00a0" : undefined} />
            ))}
          </div>
        </section>
      ) : null}
      {h && h.libraries.length ? (
        <section className="section">
          <div className="section-h">
            <h2>书库</h2>
          </div>
          <div className="cont">
            {h.libraries.map((l, i) => (
              <Link key={l.id} to={`/library/${l.id}`} className="card" style={{ "--i": i * 2 } as React.CSSProperties}>
                <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)" }}>
                  <Icon name={l.kind === "comic" ? "comic" : "books"} />
                </span>
                <div className="info">
                  <b>{l.name}</b>
                  <span>
                    {l.bookCount} 本{l.seriesCount ? ` · ${l.seriesCount} 个系列` : ""}
                    {l.state === "scanning" ? " · 正在扫描…" : l.stateMessage ? ` · ${l.stateMessage}` : ""}
                  </span>
                </div>
                <Icon name="chevron" />
              </Link>
            ))}
          </div>
        </section>
      ) : null}
      </div>
    </>
  );
}
