// Cards of a ```cards block: consecutive cards of one shape form a row (covers, round avatars) or a list (rows).
// A ref whose card has not arrived yet shows a placeholder while the answer streams; null = not drawable, skipped.
import { useState } from "react";
import { useNavigate } from "react-router";
import { aiTargetPath } from "@shared/api-client";
import type { AiCard } from "@shared/api-types";
import { Icon } from "@/ui/icons";
import { closeIfNarrow } from "./panel";

type Item = { ref: string; note: string; card: AiCard | undefined };

function Img({ src, round }: { src?: string; round?: boolean }) {
  const [ok, setOk] = useState(false);
  const [bad, setBad] = useState(false);
  return (
    <div className={`ai-img${round ? " round" : ""}`}>
      {src && !bad ? <img src={src} alt="" loading="lazy" className={ok ? "ready" : ""} onLoad={() => setOk(true)} onError={() => setBad(true)} /> : <Icon name={round ? "person" : "books"} />}
    </div>
  );
}

function CardView({ it }: { it: Item }) {
  const nav = useNavigate();
  const c = it.card;
  if (!c) {
    return (
      <div className="ai-card sh-cover">
        <div className="skeleton" style={{ aspectRatio: "2/3", borderRadius: 8 }} />
        <div className="skeleton" style={{ height: 12, width: "80%", marginTop: 6 }} />
      </div>
    );
  }
  const go = () => {
    nav(aiTargetPath(c.target));
    closeIfNarrow();
  };
  const badge = c.badge ? <span className={`ai-badge ${c.badge.tone}`}>{c.badge.text}</span> : null;
  if (c.shape === "row") {
    return (
      <button className="ai-card sh-row" onClick={go}>
        <Icon name={c.target.kind === "task" ? "tasks" : "books"} size="sm" />
        <div className="grow">
          <div className="t">{c.title}</div>
          {c.sub ? <div className="s">{c.sub}</div> : null}
        </div>
        {badge}
        <Icon name="chevron" size="sm" />
      </button>
    );
  }
  return (
    <button className={`ai-card sh-${c.shape}`} onClick={go} title={c.title}>
      <div className="pic">
        <Img src={c.image} round={c.shape === "avatar"} />
        {badge}
      </div>
      <div className="t">{c.title}</div>
      {c.sub ? <div className="s">{c.sub}</div> : null}
      {it.note ? <div className="n">{it.note}</div> : null}
    </button>
  );
}

export function AiCards({ refs, cards, live }: { refs: { ref: string; note: string }[]; cards: Record<string, AiCard | null>; live?: boolean }) {
  const items: Item[] = [];
  for (const r of refs) {
    const c = cards[r.ref];
    if (c === null) continue;
    if (c === undefined && !live) continue;
    items.push({ ...r, card: c ?? undefined });
  }
  // consecutive cards of one shape together
  const groups: { shape: string; items: Item[] }[] = [];
  for (const it of items) {
    const shape = it.card?.shape ?? "cover";
    const g = groups[groups.length - 1];
    if (g && g.shape === shape) g.items.push(it);
    else groups.push({ shape, items: [it] });
  }
  return (
    <>
      {groups.map((g, i) => (
        <div key={i} className={`ai-cards sh-${g.shape}`}>
          {g.items.map((it) => <CardView key={it.ref} it={it} />)}
        </div>
      ))}
    </>
  );
}
