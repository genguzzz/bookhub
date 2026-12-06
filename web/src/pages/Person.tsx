// Author / translator: the person's works (GET /api/works: a series once, never its chapters).
import { useParams } from "react-router";
import { api } from "@/api";
import { useLoad, usePaged, useSentinel, useBack } from "@/lib/hooks";
import { WorkCard, workKey } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Empty, ErrorState } from "@/ui/kit";
import { AvatarTitleSkeleton, BookGridSkeleton, Text } from "@/ui/skeleton";

const ROLES: Record<string, string> = { author: "作者", translator: "译者", illustrator: "绘者", editor: "编者" };

export function PersonPage() {
  const { id } = useParams();
  const pid = Number(id);
  const back = useBack("/");
  const p = useLoad(() => api.person(pid), [pid]);
  const books = usePaged((offset, limit) => api.works({ person: pid, sort: "title", offset, limit }), [pid]);
  const sentinel = useSentinel(books.more);
  return (
    <>
      <button className="back" onClick={() => back()}>
        <Icon name="back" size="sm" />
        返回
      </button>
      <div className="ph">
        {p.data ? (
          <h1>
            <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)", width: 48, height: 48, borderRadius: 24, flex: "none" }}>
              <Icon name="person" />
            </span>
            {p.data.name}
          </h1>
        ) : (
          <AvatarTitleSkeleton />
        )}
        <div className="sub">
          {p.data ? [p.data.originalName, p.data.roles.map((r) => ROLES[r] ?? r).join("、"), `${p.data.bookCount} 本`].filter(Boolean).join(" · ") : <Text w={150} />}
        </div>
      </div>
      {p.error ? <ErrorState error={p.error} retry={p.reload} /> : null}
      {books.error ? <ErrorState error={books.error} retry={books.reload} /> : null}
      {!books.items ? (books.error ? null : <BookGridSkeleton />) : !books.items.length ? <Empty icon="person" title="书库里还没有这位作者的书" /> : (
        <div className={`bgrid${books.fresh ? " enter" : ""}`}>
          {books.items.map((it, i) => (
            <WorkCard key={workKey(it)} it={it} i={i} />
          ))}
        </div>
      )}
      <div ref={sentinel} />
    </>
  );
}
