// Markdown for assistant answers → RN elements, with a small parser of its own (no package: the app updates by
// OTA): headings, paragraphs, lists, quotes, rules, code blocks, simple tables, bold / italic / inline code /
// links. Links to in-app paths ([The Three-Body Problem](/books/12), /series/<id>, /persons/<id>, /discover/<source>/<item>, /tasks —
// the web's paths, shared/api-client.ts aiTargetPath) open the app's screen; other links open in the browser.
import { memo, useMemo, type ReactNode } from "react";
import { Linking, Platform, ScrollView, Text, View, type TextStyle } from "react-native";
import { router, type Href } from "expo-router";
import { aiCardRefs } from "@shared/api-client";
import { colors } from "@/lib/theme";

// ---------- in-app links ----------

/** A web-style path the assistant writes → the app's route; null for anything else. */
export function appRoute(href: string): Href | null {
  let m: RegExpMatchArray | null;
  if ((m = href.match(/^\/books?\/(\d+)$/))) return { pathname: "/book/[id]", params: { id: m[1] } };
  if ((m = href.match(/^\/series\/(\d+)$/))) return { pathname: "/series/[id]", params: { id: m[1] } };
  if ((m = href.match(/^\/persons?\/(\d+)$/))) return { pathname: "/person/[id]", params: { id: m[1] } };
  if ((m = href.match(/^\/(?:discover|item)\/([^/\s]+)\/([^/\s]+)$/))) return { pathname: "/item/[sourceId]/[itemId]", params: { sourceId: decodeURIComponent(m[1]), itemId: decodeURIComponent(m[2]) } };
  if ((m = href.match(/^\/collections?\/(\d+)$/))) return { pathname: "/collection/[id]", params: { id: m[1] } };
  if (href === "/tasks") return "/tasks";
  return null;
}

let afterSheet: (() => void) | null = null;
/** ai.tsx calls this when it unmounts: the sheet's dismissal is over. */
export function aiSheetGone() {
  afterSheet?.();
}

/** Open an app page from inside the assistant sheet: the sheet closes first and the page opens on the main stack
 *  once it is down (the sheet unmounted and 380 ms passed; after 1.5 s it opens regardless). */
export function goFromAi(r: Href) {
  if (!router.canGoBack()) return router.push(r);
  let gone = false;
  let waited = false;
  let done = false;
  const go = () => {
    if (done) return;
    done = true;
    afterSheet = null;
    clearTimeout(cap);
    router.push(r);
  };
  afterSheet = () => {
    gone = true;
    if (waited) go();
  };
  setTimeout(() => {
    waited = true;
    if (gone) go();
  }, 380);
  const cap = setTimeout(go, 1500);
  router.back();
}

export function openLink(href: string) {
  const r = appRoute(href);
  if (r) goFromAi(r);
  else if (/^https?:\/\//.test(href)) void Linking.openURL(href);
}

// ---------- styles ----------

const mono = Platform.select({ ios: "Menlo", default: "monospace" });
const S = {
  get p() { return { fontSize: 16, lineHeight: 24, color: colors.text, marginVertical: 4 } as TextStyle; },
  get h1() { return { fontSize: 18, lineHeight: 25, fontWeight: "700", color: colors.text, marginTop: 12, marginBottom: 4 } as TextStyle; },
  get h4() { return { fontSize: 16, lineHeight: 23, fontWeight: "700", color: colors.text, marginTop: 10, marginBottom: 2 } as TextStyle; },
  get code() { return { fontFamily: mono, fontSize: 14, backgroundColor: colors.cardMuted, color: colors.text } as TextStyle; },
  get link() { return { color: colors.primary, textDecorationLine: "underline" } as TextStyle; },
  get chip() { return { color: colors.primary, fontWeight: "600" } as TextStyle; },
};

// ---------- inline ----------

const INLINE = /(\*\*([^*]+?)\*\*|__([^_]+?)__|`([^`]+)`|\[([^\]]+)\]\(([^)\s]+)\)|(?<![\w*])\*([^*\s][^*]*?)\*(?!\w)|https?:\/\/[^\s<>()（）]+[^\s<>()（）.,;:!?，。；：！？、])/;

function inline(src: string, key: string): ReactNode[] {
  const out: ReactNode[] = [];
  let rest = src;
  let i = 0;
  while (rest) {
    const m = INLINE.exec(rest);
    if (!m) {
      out.push(rest);
      break;
    }
    if (m.index > 0) out.push(rest.slice(0, m.index));
    const k = `${key}.${i++}`;
    if (m[2] != null || m[3] != null) out.push(<Text key={k} style={{ fontWeight: "700" }}>{inline(m[2] ?? m[3], k)}</Text>);
    else if (m[4] != null) out.push(<Text key={k} style={S.code}>{` ${m[4]} `}</Text>);
    else if (m[5] != null) {
      const href = m[6];
      out.push(appRoute(href)
        ? <Text key={k} style={S.chip} onPress={() => openLink(href)}>{inline(m[5], k)} ›</Text>
        : <Text key={k} style={S.link} onPress={() => openLink(href)}>{inline(m[5], k)}</Text>);
    } else if (m[7] != null) out.push(<Text key={k} style={{ fontStyle: "italic" }}>{inline(m[7], k)}</Text>);
    else out.push(<Text key={k} style={S.link} onPress={() => openLink(m[0])}>{m[0]}</Text>);
    rest = rest.slice(m.index + m[0].length);
  }
  return out;
}

// ---------- blocks ----------

type Block =
  | { k: "p"; text: string }
  | { k: "h"; level: number; text: string }
  | { k: "list"; ordered: boolean; start: number; items: string[] }
  | { k: "quote"; text: string }
  | { k: "code"; text: string }
  | { k: "hr" }
  | { k: "table"; rows: string[][] };

const LIST = /^\s*([-*+]|\d+[.)])\s+(.*)$/;

function parse(src: string): Block[] {
  const lines = src.replace(/\r/g, "").split("\n");
  const out: Block[] = [];
  let para: string[] = [];
  const flush = () => {
    if (para.join("").trim()) out.push({ k: "p", text: para.join("\n").trim() });
    para = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    const t = l.trim();
    if (t.startsWith("```")) {
      flush();
      const body: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) body.push(lines[i++]);
      out.push({ k: "code", text: body.join("\n") });
      continue;
    }
    if (!t) {
      flush();
      continue;
    }
    let m: RegExpMatchArray | null;
    if ((m = t.match(/^(#{1,6})\s+(.*)$/))) {
      flush();
      out.push({ k: "h", level: m[1].length, text: m[2] });
    } else if (/^(-{3,}|\*{3,}|_{3,})$/.test(t)) {
      flush();
      out.push({ k: "hr" });
    } else if (t.startsWith(">")) {
      flush();
      const q: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith(">")) q.push(lines[i++].trim().replace(/^>\s?/, ""));
      i--;
      out.push({ k: "quote", text: q.join("\n") });
    } else if (t.startsWith("|") && i + 1 < lines.length && /^\|?\s*:?-{2,}/.test(lines[i + 1].trim())) {
      flush();
      const rows: string[][] = [];
      const cells = (s: string) => s.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
      rows.push(cells(t));
      i += 2;
      while (i < lines.length && lines[i].trim().startsWith("|")) rows.push(cells(lines[i++]));
      i--;
      out.push({ k: "table", rows });
    } else if ((m = l.match(LIST))) {
      flush();
      const ordered = /\d/.test(m[1]);
      const items: string[] = [];
      const start = ordered ? parseInt(m[1], 10) : 1;
      while (i < lines.length) {
        const x = lines[i].match(LIST);
        if (x && /\d/.test(x[1]) === ordered) items.push(x[2]);
        else if (lines[i].trim() && /^\s{2,}/.test(lines[i]) && items.length) items[items.length - 1] += "\n" + lines[i].trim();
        else break;
        i++;
      }
      i--;
      out.push({ k: "list", ordered, start, items });
    } else para.push(l);
  }
  flush();
  return out;
}

function render(blocks: Block[], caret: boolean): ReactNode[] {
  const tail = caret ? <Text key="caret" style={{ color: colors.primary }}>▍</Text> : null;
  return blocks.map((b, i) => {
    const k = `b${i}`;
    const end = i === blocks.length - 1 ? tail : null;
    switch (b.k) {
      case "p":
        return <Text key={k} selectable style={S.p}>{inline(b.text, k)}{end}</Text>;
      case "h":
        return <Text key={k} style={b.level <= 3 ? S.h1 : S.h4}>{inline(b.text, k)}{end}</Text>;
      case "list":
        return (
          <View key={k} style={{ marginVertical: 3 }}>
            {b.items.map((it, j) => (
              <View key={j} style={{ flexDirection: "row", marginVertical: 2 }}>
                <Text style={[S.p, { marginVertical: 0, width: b.ordered ? 24 : 16, color: colors.textSoft }]}>{b.ordered ? `${b.start + j}.` : "•"}</Text>
                <Text selectable style={[S.p, { flex: 1, marginVertical: 0 }]}>{inline(it, `${k}.${j}`)}{j === b.items.length - 1 ? end : null}</Text>
              </View>
            ))}
          </View>
        );
      case "quote":
        return (
          <View key={k} style={{ marginVertical: 6, paddingLeft: 10, borderLeftWidth: 3, borderColor: colors.border }}>
            <Text selectable style={[S.p, { color: colors.textSoft }]}>{inline(b.text, k)}{end}</Text>
          </View>
        );
      case "code":
        return (
          <ScrollView key={k} horizontal showsHorizontalScrollIndicator={false} style={{ marginVertical: 6, borderRadius: 8, backgroundColor: colors.card }} contentContainerStyle={{ padding: 10 }}>
            <Text selectable style={{ fontFamily: mono, fontSize: 13, lineHeight: 18, color: colors.textSoft }}>{b.text}</Text>
          </ScrollView>
        );
      case "hr":
        return <View key={k} style={{ height: 1, backgroundColor: colors.border, marginVertical: 12 }} />;
      case "table": {
        const cols = Math.max(...b.rows.map((r) => r.length));
        return (
          <ScrollView key={k} horizontal showsHorizontalScrollIndicator={false} style={{ marginVertical: 8 }}>
            <View style={{ flexDirection: "row", borderLeftWidth: 1, borderTopWidth: 1, borderColor: colors.border }}>
              {Array.from({ length: cols }, (_, c) => (
                <View key={c}>
                  {b.rows.map((r, ri) => (
                    <View key={ri} style={{ paddingHorizontal: 8, paddingVertical: 5, borderRightWidth: 1, borderBottomWidth: 1, borderColor: colors.border, backgroundColor: ri === 0 ? colors.card : undefined }}>
                      <Text numberOfLines={1} style={{ fontSize: 13, color: colors.text, fontWeight: ri === 0 ? "600" : "400" }}>{inline(r[c] ?? " ", `${k}.${ri}.${c}`)}</Text>
                    </View>
                  ))}
                </View>
              ))}
            </View>
          </ScrollView>
        );
      }
    }
  });
}

export const Markdown = memo(function Markdown({ text, caret }: { text: string; caret?: boolean }) {
  const blocks = useMemo(() => parse(text), [text]);
  return <View>{render(blocks, !!caret)}</View>;
});

// ---------- ```cards blocks inside an answer ----------

export type Segment = { k: "md"; text: string; key: string } | { k: "cards"; refs: { ref: string; note: string }[]; open: boolean; key: string };

/** Splits an answer into Markdown and ```cards blocks. While streaming, an unclosed block's last line may be cut,
 *  so only its finished lines count. */
export function segments(src: string, live: boolean): Segment[] {
  const out: Segment[] = [];
  const lines = src.split("\n");
  let md: string[] = [];
  const flush = () => {
    if (md.join("").trim()) out.push({ k: "md", text: md.join("\n"), key: `m${out.length}` });
    md = [];
  };
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].trim() !== "```cards") {
      md.push(lines[i]);
      continue;
    }
    let j = i + 1;
    while (j < lines.length && lines[j].trim() !== "```") j++;
    const closed = j < lines.length;
    let body = lines.slice(i + 1, j);
    if (!closed && live) body = body.slice(0, -1);
    flush();
    out.push({ k: "cards", refs: aiCardRefs(body.join("\n")), open: !closed && live, key: `c${out.length}` });
    i = closed ? j : lines.length;
  }
  flush();
  return out;
}
