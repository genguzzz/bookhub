// 作者 / 译者: the person's books.
import { useNavigate, useParams } from "react-router";
import { api } from "@/api";
import { useLoad, usePaged, useSentinel } from "@/lib/hooks";
import { BookCard } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { ErrorState, GridSkeleton } from "@/ui/kit";

const ROLES: Record<string, string> = { author: "作者", translator: "译者", illustrator: "绘者", editor: "编者" };

export function PersonPage() {
  const { id } = useParams();
  const pid = Number(id);
  const nav = useNavigate();
  const p = useLoad(() => api.person(pid), [pid]);
  const books = usePaged((offset, limit) => api.books({ person: pid, sort: "title", offset, limit }), [pid]);
  const sentinel = useSentinel(books.more);
  return (
    <>
      <button className="back" onClick={() => nav(-1)}>
        <Icon name="back" size="sm" />
        返回
      </button>
      <div className="ph">
        <h1>
          <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)", width: 48, height: 48, borderRadius: 24 }}>
            <Icon name="person" />
          </span>
          {p.data?.name ?? "…"}
        </h1>
        {p.data ? (
          <div className="sub">
            {[p.data.originalName, p.data.roles.map((r) => ROLES[r] ?? r).join("、"), `${p.data.bookCount} 本`].filter(Boolean).join(" · ")}
          </div>
        ) : null}
      </div>
      {p.error ? <ErrorState error={p.error} retry={p.reload} /> : null}
      {books.error ? <ErrorState error={books.error} retry={books.reload} /> : null}
      {!books.items ? <GridSkeleton /> : (
        <div className="bgrid">
          {books.items.map((b, i) => (
            <BookCard key={b.id} b={b} i={i} />
          ))}
        </div>
      )}
      <div ref={sentinel} />
    </>
  );
}
