// Book styles for reflowable text (docs/READER.md §4): Readium CSS (vendor/readium-css) around the book's own CSS,
// driven by Readium's user-setting variables on each section's root, plus a short bookhub layer.
//   before (ahead of the book's CSS)  readium-before: per-language base fonts, widows/orphans, break and media
//                                     safeguards — the fallbacks the book's own styles override
//   default (unstyled sections only)  readium-default(-cjk): HTML5 suggested rendering, indent per script
//   after (behind the book's CSS)     readium-after (user settings) + the bookhub layer below
// With "keep the book's style" on, no user-setting variable is set: the book's fonts, spacing, indent and alignment stay, and
// only the text size, the theme colours and the margins (the paginator's) are the reader's. With it off, the
// reader's typography goes in through Readium's variables, chosen per script (CJK or Latin, data-bh-script).
import type { ReaderSettings } from "@shared/reader-protocol";
import readiumAfter from "../../vendor/readium-css/readium-after.css?raw";
import readiumBefore from "../../vendor/readium-css/readium-before.css?raw";
import readiumDefault from "../../vendor/readium-css/readium-default.css?raw";
import readiumDefaultCjk from "../../vendor/readium-css/readium-default-cjk.css?raw";
import type { EngineContext } from "../engine";
import { FONT_STACKS, LATIN_STACKS } from "../themes";

type Colors = EngineContext["colors"];
export type Script = "cjk" | "latin";

/** The [before, after] style pair for the paginator (foliate-js setStyles). */
export function bookStyles(s: ReaderSettings): [string, string] {
  return [readiumBefore + LATIN_HYPHENS, readiumAfter + bookhubLayer(s)];
}

/** Latin text is hyphenated by default, as Kindle, Apple Books and KOReader do: books mostly justify, and justified
 * text on a phone-width column without hyphenation opens wide gaps between words. A rendering default, not the
 * book's design: it sits ahead of the book's CSS at the lowest specificity, so a book that sets `hyphens` itself
 * wins (headings, captions and code stay unhyphenated: readium-before). The reader's own typography sets it through
 * --USER__bodyHyphens instead (hyphenated only when justified). */
const LATIN_HYPHENS = `
:where(html[data-bh-script="latin"]) body { -webkit-hyphens: auto; hyphens: auto; -webkit-hyphenate-limit-before: 3;
  -webkit-hyphenate-limit-after: 2; hyphenate-limit-chars: 6 3 2; }
`;

/** The bookhub layer. Rules that must beat Readium's `!important` user settings sit in a cascade layer: an
 * `!important` declaration in a layer wins over an unlayered one, whatever the selectors' specificity. */
function bookhubLayer(s: ReaderSettings): string {
  const px = `${s.fontSize}px`;
  return `
:root { --RS__textColor: var(--bh-fg); --RS__backgroundColor: transparent; --RS__linkColor: var(--bh-link);
  --RS__visitedColor: var(--bh-link); --RS__selectionBackgroundColor: var(--bh-sel); }
html { font-size: ${px} !important; -webkit-text-size-adjust: 100%; text-size-adjust: 100%; }
body { font-size: ${px} !important; margin-left: 0 !important; margin-right: 0 !important; padding-left: 0 !important;
  padding-right: 0 !important; overflow-wrap: break-word; font-variant-emoji: text; }
figure, div:has(> img, > svg) { break-inside: avoid; }
aside[epub|type~="footnote"], aside[epub|type~="endnote"] { display: none; }
@layer bookhub {
  [data-bh-align="center"] { text-align: center !important; text-indent: 0 !important; }
  [data-bh-align="end"] { text-align: end !important; text-indent: 0 !important; }
  /* a paragraph rule (the book's or the reader's) indents paragraphs inside list items, cells and captions too,
     which opens a gap after the list number: never wanted, so in either mode */
  :is(li, td, th, dd, figcaption, caption) p { text-indent: 0 !important; }
  :root[data-bh-script="latin"][style*="--USER__paraIndent"] :is(h1, h2, h3, h4, h5, h6, hr, [data-bh-align]) + p,
  :root[data-bh-script="latin"][style*="--USER__paraIndent"] :is(h1, h2, h3, h4, h5, h6) + div > p:first-child {
    text-indent: 0 !important; }
  /* blockquotes a conversion used as paragraphs (markStructure; Calibre MOBI: every paragraph a blockquote with a
     left margin only) are paragraphs, not quotes: no side margins in either mode, so the text block stays centred;
     with the reader's typography they also get its paragraph spacing and indent */
  [data-bh-para] { margin-left: 0 !important; margin-right: 0 !important; padding-left: 0 !important;
    padding-right: 0 !important; border: 0 !important; }
  :root[style*="--USER__paraIndent"] [data-bh-para] { margin-top: 0 !important; margin-bottom: var(--USER__paraSpacing, 0) !important;
    text-indent: var(--USER__paraIndent) !important; }
}
`;
}

/** Readium's user-setting variables for one section: none with "keep the book's style" on, the reader's typography otherwise. */
function userVars(s: ReaderSettings, script: Script): Record<string, string> {
  if (s.publisherStyles) return {};
  const latin = script === "latin";
  // CJK glyphs fill the em box; Latin text has a smaller x-height, so the same line height looks far looser:
  // Latin sections get a proportionally tighter one (1.8 → 1.52, 1.5 → 1.33), as Apple Books and KOReader do
  const lh = latin ? Math.max(1.2, Math.round((1 + (s.lineHeight - 1) * 0.65) * 100) / 100) : s.lineHeight;
  const v: Record<string, string> = {
    "--USER__fontFamily": (latin ? LATIN_STACKS : FONT_STACKS)[s.fontFamily],
    "--USER__lineHeight": String(lh),
    "--USER__paraSpacing": `${s.paragraphSpacing}em`,
    "--USER__paraIndent": s.textIndent ? (latin ? "1.5em" : "2em") : "0",
    "--USER__textAlign": s.textAlign,
  };
  // Latin text keeps the font's own letter spacing (tracking breaks kerning and ligatures) and is hyphenated when
  // justified, so justification does not open gaps between words on a phone-width column
  if (latin) v["--USER__bodyHyphens"] = s.textAlign === "justify" ? "auto" : "manual";
  else v["--USER__letterSpacing"] = `${s.letterSpacing}em`;
  return v;
}

const USER_VARS = ["--USER__fontFamily", "--USER__lineHeight", "--USER__paraSpacing", "--USER__paraIndent", "--USER__textAlign",
  "--USER__bodyHyphens", "--USER__letterSpacing"];

/** Sets a section's user-setting variables (before the paginator lays it out). */
export function applyUserSettings(doc: Document, s: ReaderSettings, script: Script) {
  const st = doc.documentElement.style;
  const v = userVars(s, script);
  for (const k of USER_VARS) {
    if (v[k] === undefined) st.removeProperty(k);
    else st.setProperty(k, v[k]);
  }
}

/** The theme on a section's root, as custom properties: switching themes repaints without laying the book out.
 * Light themes keep the book's own colours (the theme sets only the defaults, Readium's --RS__ variables); dark
 * themes set Readium's --USER__ colours, which recolour all text, links and borders and clear backgrounds.
 * Sections stay transparent: the page colour is the reader's `.page` behind them (ui/style.css --page-bg). */
export function paintDoc(doc: Document, c: Colors) {
  const st = doc.documentElement.style;
  st.setProperty("--bh-fg", c.fg);
  st.setProperty("--bh-link", c.link);
  st.setProperty("--bh-sel", c.dark ? "rgba(120,160,255,.35)" : "rgba(60,120,255,.22)");
  st.setProperty("color-scheme", c.dark ? "dark" : "light");
  for (const [k, v] of [["--USER__textColor", c.fg], ["--USER__backgroundColor", "transparent"], ["--USER__linkColor", c.link]]) {
    if (c.dark) st.setProperty(k, v);
    else st.removeProperty(k);
  }
}

/** A section with no styles of its own (TXT conversions, old MOBI) gets Readium's default stylesheet for its script,
 * between the before styles and the after styles. Runs once, when the section loads. */
export function addDefaults(doc: Document, script: Script) {
  const head = doc.head;
  if (!head) return;
  // foliate-js puts its own style elements first and last in the head (and may have filled them already)
  const own = new Set([head.firstElementChild, head.lastElementChild]);
  const styled = !!doc.querySelector('link[rel~="stylesheet" i]') ||
    Array.from(doc.querySelectorAll("style")).some((el) => !own.has(el) && (el.textContent ?? "").trim() !== "");
  if (styled) return;
  const el = doc.createElement("style");
  el.textContent = script === "latin" ? readiumDefault : readiumDefaultCjk;
  // after foliate's "before" style element, which it puts first in the head
  head.insertBefore(el, head.firstElementChild?.nextSibling ?? null);
}

/** Footnote back-links are often a bare ↩ (U+21A9) or ↪: with no text glyph in the font, iOS draws the colour
 * emoji. The text presentation selector (U+FE0E) asks for the text glyph. */
export function textArrows(doc: Document) {
  for (const a of Array.from(doc.querySelectorAll("a"))) {
    const t = a.textContent ?? "";
    if (t.length > 2 || !/[↩↪]/.test(t) || t.includes("︎")) continue;
    const walker = doc.createTreeWalker(a, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) n.nodeValue = (n.nodeValue ?? "").replace(/([↩↪])(?!︎)/g, "$1︎");
  }
}
