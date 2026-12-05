// A small Markdown renderer for the assistant's answers: headings, paragraphs, lists, quotes, code, tables, rules,
// bold / italic / inline code / links. ```cards blocks become card rows (AiCards). Links that start with "/" open in
// the app (react-router); others open in a new tab. No HTML is ever injected.
import { Fragment, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { aiCardRefs } from "@shared/api-client";
import type { AiCard } from "@shared/api-types";
import { AiCards } from "./Cards";

type Block =
  | { k: "h"; level: number; text: string }
  | { k: "p"; text: string }
  | { k: "list"; ordered: boolean; items: string[] }
  | { k: "quote"; text: string }
  | { k: "code"; lang: string; text: string; open: boolean }
  | { k: "table"; head: string[]; rows: string[][] }
  | { k: "hr" };

function parse(src: string): Block[] {
  const lines = src.replace(/\r/g, "").split("\n");
  const out: Block[] = [];
  let i = 0;
  const cells = (l: string) => l.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
  while (i < lines.length) {
    const l = lines[i];
    const fence = /^\s*```\s*([\w-]*)\s*$/.exec(l);
    if (fence) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) body.push(lines[i++]);
      const open = i >= lines.length;
      i++;
      out.push({ k: "code", lang: fence[1], text: body.join("\n"), open });
      continue;
    }
    if (!l.trim()) {
      i++;
      continue;
    }
    const h = /^(#{1,6})\s+(.*)$/.exec(l);
    if (h) {
      out.push({ k: "h", level: h[1].length, text: h[2] });
      i++;
      continue;
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(l)) {
      out.push({ k: "hr" });
      i++;
      continue;
    }
    if (/^\s*\|.*\|\s*$/.test(l) && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) {
      const head = cells(l);
      const rows: string[][] = [];
      i += 2;
      while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) rows.push(cells(lines[i++]));
      out.push({ k: "table", head, rows });
      continue;
    }
    if (/^\s*>/.test(l)) {
      const body: string[] = [];
      while (i < lines.length && /^\s*>/.test(lines[i])) body.push(lines[i++].replace(/^\s*>\s?/, ""));
      out.push({ k: "quote", text: body.join("\n") });
      continue;
    }
    const li = /^\s*([-*+]|\d+[.)])\s+/;
    if (li.test(l)) {
      const ordered = /^\s*\d/.test(l);
      const items: string[] = [];
      while (i < lines.length && (li.test(lines[i]) || (/^\s{2,}\S/.test(lines[i]) && items.length))) {
        if (li.test(lines[i])) items.push(lines[i].replace(li, ""));
        else items[items.length - 1] += "\n" + lines[i].trim();
        i++;
      }
      out.push({ k: "list", ordered, items });
      continue;
    }
    const body: string[] = [];
    while (i < lines.length && lines[i].trim() && !/^\s*(```|#{1,6}\s|>|[-*+]\s|\d+[.)]\s)/.test(lines[i])) body.push(lines[i++]);
    if (!body.length) body.push(lines[i++]);
    out.push({ k: "p", text: body.join("\n") });
  }
  return out;
}

function Inline({ text }: { text: string }) {
  const nav = useNavigate();
  const out: ReactNode[] = [];
  const re = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*\s][^*]*\*)|(\[[^\]]+\]\([^)\s]+\))/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let n = 0;
  const push = (s: string) => {
    s.split("\n").forEach((part, j) => {
      if (j) out.push(<br key={`b${n++}`} />);
      if (part) out.push(part);
    });
  };
  while ((m = re.exec(text))) {
    push(text.slice(last, m.index));
    const t = m[0];
    if (m[1]) out.push(<code key={n++}>{t.slice(1, -1)}</code>);
    else if (m[2]) out.push(<strong key={n++}><Inline text={t.slice(2, -2)} /></strong>);
    else if (m[3]) out.push(<em key={n++}>{t.slice(1, -1)}</em>);
    else {
      const lm = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(t)!;
      const href = lm[2];
      out.push(
        href.startsWith("/") ? (
          <a key={n++} href={href} onClick={(e) => { e.preventDefault(); nav(href); }}>{lm[1]}</a>
        ) : (
          <a key={n++} href={href} target="_blank" rel="noreferrer noopener">{lm[1]}</a>
        ),
      );
    }
    last = m.index + t.length;
  }
  push(text.slice(last));
  return <>{out}</>;
}

export function Markdown({ text, cards, live }: { text: string; cards: Record<string, AiCard | null>; live?: boolean }) {
  const blocks = parse(text);
  return (
    <div className="ai-md">
      {blocks.map((b, i) => {
        switch (b.k) {
          case "h":
            return b.level <= 2 ? <h3 key={i}><Inline text={b.text} /></h3> : <h4 key={i}><Inline text={b.text} /></h4>;
          case "p":
            return <p key={i}><Inline text={b.text} /></p>;
          case "quote":
            return <blockquote key={i}><Inline text={b.text} /></blockquote>;
          case "hr":
            return <hr key={i} />;
          case "list": {
            const L = b.ordered ? "ol" : "ul";
            return <L key={i}>{b.items.map((t, j) => <li key={j}><Inline text={t} /></li>)}</L>;
          }
          case "table":
            return (
              <div key={i} className="ai-table">
                <table>
                  <thead><tr>{b.head.map((c, j) => <th key={j}><Inline text={c} /></th>)}</tr></thead>
                  <tbody>{b.rows.map((r, j) => <tr key={j}>{r.map((c, k) => <td key={k}><Inline text={c} /></td>)}</tr>)}</tbody>
                </table>
              </div>
            );
          case "code":
            if (b.lang === "cards") {
              // the last line of an open block may still be streaming
              const body = b.open && live ? b.text.split("\n").slice(0, -1).join("\n") : b.text;
              return <AiCards key={i} refs={aiCardRefs(body)} cards={cards} live={live} />;
            }
            return <pre key={i}><code>{b.text}</code></pre>;
        }
        return <Fragment key={i} />;
      })}
    </div>
  );
}
