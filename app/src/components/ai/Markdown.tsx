// Markdown for assistant answers: markdown-it (pure JS, the parser mediahub uses) → RN elements: headings, paragraphs,
// nested lists, quotes, rules, code blocks, tables (sideways scroll), inline styles. Links to in-app paths ([The Three-Body Problem](/books/12), /series/<id>, /persons/<id>, /discover/<source>/<item>, /tasks —
// the web's paths, shared/api-client.ts aiTargetPath) open the app's screen; other links open in the browser.
import { memo, useMemo, type ReactNode } from "react";
import { Platform, ScrollView, Text, View, type TextStyle } from "react-native";
import { router, type Href } from "expo-router";
import * as WebBrowser from "expo-web-browser";
import MarkdownIt from "markdown-it";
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
  else if (/^https?:\/\//.test(href)) void WebBrowser.openBrowserAsync(href); // in-app browser: the chat stays where it is
}

// ---------- styles ----------

const mono = Platform.select({ ios: "Menlo", default: "monospace" });
const S = {
  get p() { return { fontSize: 16, lineHeight: 24, color: colors.text, marginVertical: 4 } as TextStyle; },
  get h1() { return { fontSize: 18, lineHeight: 25, fontWeight: "700", color: colors.text, marginTop: 12, marginBottom: 4 } as TextStyle; },
  get h4() { return { fontSize: 16, lineHeight: 23, fontWeight: "700", color: colors.text, marginTop: 10, marginBottom: 2 } as TextStyle; },
  get code() { return { fontFamily: mono, fontSize: 14, backgroundColor: colors.cardMuted, color: colors.text } as TextStyle; },
  get link() { return { color: colors.primary, textDecorationLine: "underline" } as TextStyle; },
  get cell() { return { fontSize: 13, lineHeight: 18, color: colors.text } as TextStyle; },
  get chip() { return { color: colors.primary, fontWeight: "600" } as TextStyle; },
};

// ---------- parsing (markdown-it tokens → a tree) ----------

const md = new MarkdownIt({ html: false, linkify: true, breaks: true });
type Token = ReturnType<typeof md.parse>[number];

interface Node {
  type: string;
  tag: string;
  attrs: Record<string, string>;
  content: string;
  info: string;
  children: Node[];
}

function tree(tokens: Token[]): Node[] {
  const root: Node = { type: "root", tag: "", attrs: {}, content: "", info: "", children: [] };
  const stack = [root];
  for (const t of tokens) {
    const top = stack[stack.length - 1];
    if (t.nesting === -1) {
      if (stack.length > 1) stack.pop();
      continue;
    }
    const node: Node = {
      type: t.nesting === 1 ? t.type.replace(/_open$/, "") : t.type,
      tag: t.tag,
      attrs: Object.fromEntries(t.attrs ?? []),
      content: t.content,
      info: t.info,
      children: t.type === "inline" && t.children ? tree(t.children) : [],
    };
    top.children.push(node);
    if (t.nesting === 1) stack.push(node);
  }
  return root.children;
}

/** Puts the typing caret after the last inline content. */
function addCaret(nodes: Node[]): boolean {
  for (let i = nodes.length - 1; i >= 0; i--) {
    const n = nodes[i];
    if (n.type === "inline") {
      n.children.push({ type: "caret", tag: "", attrs: {}, content: "", info: "", children: [] });
      return true;
    }
    if (n.children.length && addCaret(n.children)) return true;
  }
  return false;
}

// ---------- rendering ----------

function inline(nodes: Node[], key = "i"): ReactNode[] {
  return nodes.map((n, i) => {
    const k = `${key}.${i}`;
    switch (n.type) {
      case "text":
      case "html_inline":
        return n.content;
      case "softbreak":
      case "hardbreak":
        return "\n";
      case "code_inline":
        return <Text key={k} style={S.code}>{` ${n.content} `}</Text>;
      case "strong":
        return <Text key={k} style={{ fontWeight: "700" }}>{inline(n.children, k)}</Text>;
      case "em":
        return <Text key={k} style={{ fontStyle: "italic" }}>{inline(n.children, k)}</Text>;
      case "s":
        return <Text key={k} style={{ textDecorationLine: "line-through" }}>{inline(n.children, k)}</Text>;
      case "link": {
        const href = n.attrs.href ?? "";
        if (appRoute(href))
          return (
            <Text key={k} style={S.chip} onPress={() => openLink(href)} suppressHighlighting={false}>
              {" "}{inline(n.children, k)} ›{" "}
            </Text>
          );
        return <Text key={k} style={S.link} onPress={() => openLink(href)}>{inline(n.children, k)}</Text>;
      }
      case "image":
        return n.content || n.attrs.alt || "";
      case "caret":
        return <Text key={k} style={{ color: colors.primary }}>▍</Text>;
      default:
        return n.children.length ? <Text key={k}>{inline(n.children, k)}</Text> : n.content;
    }
  });
}

const inlineOf = (n: Node) => (n.children[0]?.type === "inline" ? n.children[0].children : n.children);

function Table({ node }: { node: Node }) {
  const rows: { cells: Node[]; head: boolean }[] = [];
  for (const sec of node.children) for (const tr of sec.children) rows.push({ cells: tr.children, head: sec.type === "thead" });
  const cols = Math.max(0, ...rows.map((r) => r.cells.length));
  // column by column so every column takes its widest cell; cells never wrap
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginVertical: 8 }}>
      <View style={{ flexDirection: "row", borderLeftWidth: 1, borderTopWidth: 1, borderColor: colors.border }}>
        {Array.from({ length: cols }, (_, c) => (
          <View key={c}>
            {rows.map((r, ri) => {
              const cell = r.cells[c];
              const align = cell?.attrs.style?.includes("right") ? "right" : cell?.attrs.style?.includes("center") ? "center" : "left";
              return (
                <View key={ri} style={{ paddingHorizontal: 8, paddingVertical: 4, borderRightWidth: 1, borderBottomWidth: 1, borderColor: colors.border, backgroundColor: r.head ? colors.card : undefined }}>
                  <Text numberOfLines={1} style={[S.cell, { textAlign: align }, r.head && { fontWeight: "600" }]}>{cell ? inline(inlineOf(cell), `t${ri}.${c}`) : " "}</Text>
                </View>
              );
            })}
          </View>
        ))}
      </View>
    </ScrollView>
  );
}

function blocks(nodes: Node[], tight = false, key = "b"): ReactNode[] {
  return nodes.map((n, i) => {
    const k = `${key}.${i}`;
    switch (n.type) {
      case "paragraph":
        return <Text key={k} selectable style={[S.p, tight && { marginVertical: 1 }]}>{inline(inlineOf(n), k)}</Text>;
      case "inline":
        return <Text key={k} style={S.p}>{inline(n.children, k)}</Text>;
      case "heading":
        return <Text key={k} style={["h1", "h2", "h3"].includes(n.tag) ? S.h1 : S.h4}>{inline(inlineOf(n), k)}</Text>;
      case "bullet_list":
      case "ordered_list": {
        const start = Number(n.attrs.start ?? 1);
        return (
          <View key={k} style={{ marginVertical: 4 }}>
            {n.children.map((li, j) => (
              <View key={j} style={{ flexDirection: "row", marginVertical: 2 }}>
                <Text style={[S.p, { marginVertical: 1, width: n.type === "ordered_list" ? 22 : 16, color: colors.textSoft }]}>{n.type === "ordered_list" ? `${start + j}.` : "•"}</Text>
                <View style={{ flex: 1 }}>{blocks(li.children, true, `${k}.${j}`)}</View>
              </View>
            ))}
          </View>
        );
      }
      case "blockquote":
        return <View key={k} style={{ marginVertical: 6, paddingLeft: 10, borderLeftWidth: 3, borderColor: colors.border, opacity: 0.85 }}>{blocks(n.children, tight, k)}</View>;
      case "fence":
      case "code_block":
        return (
          <ScrollView key={k} horizontal showsHorizontalScrollIndicator={false} style={{ marginVertical: 6, borderRadius: 8, backgroundColor: colors.card }} contentContainerStyle={{ padding: 10 }}>
            <Text selectable style={{ fontFamily: mono, fontSize: 13, lineHeight: 18, color: colors.textSoft }}>{n.content.replace(/\n$/, "")}</Text>
          </ScrollView>
        );
      case "hr":
        return <View key={k} style={{ height: 1, backgroundColor: colors.border, marginVertical: 12 }} />;
      case "table":
        return <Table key={k} node={n} />;
      default:
        return n.children.length ? <View key={k}>{blocks(n.children, tight, k)}</View> : null;
    }
  });
}

export const Markdown = memo(function Markdown({ text, caret }: { text: string; caret?: boolean }) {
  const nodes = useMemo(() => {
    const t = tree(md.parse(text, {}));
    if (caret) addCaret(t);
    return t;
  }, [text, caret]);
  return <View>{blocks(nodes)}</View>;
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
