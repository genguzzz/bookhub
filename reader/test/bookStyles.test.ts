import { DEFAULT_READER_SETTINGS } from "@shared/reader-protocol";
import { describe, expect, it } from "vitest";
import { applyUserSettings, bookStyles } from "../src/text/bookStyles";

/** A section root whose inline style is a plain map (what applyUserSettings writes). */
function fakeDoc() {
  const props = new Map<string, string>();
  const style = { setProperty: (k: string, v: string) => props.set(k, v), removeProperty: (k: string) => props.delete(k) };
  return { doc: { documentElement: { style } } as unknown as Document, props };
}

describe("book styles", () => {
  it("leaves the book's typography alone while the book's own styles are kept", () => {
    const { doc, props } = fakeDoc();
    applyUserSettings(doc, { ...DEFAULT_READER_SETTINGS, publisherStyles: false }, "cjk");
    expect(props.size).toBeGreaterThan(0);
    applyUserSettings(doc, { ...DEFAULT_READER_SETTINGS, publisherStyles: true }, "cjk");
    expect(props.size).toBe(0);
  });

  it("sets the reader's typography per script", () => {
    const s = { ...DEFAULT_READER_SETTINGS, publisherStyles: false, lineHeight: 1.8, textAlign: "justify" as const };
    const cjk = fakeDoc();
    applyUserSettings(cjk.doc, s, "cjk");
    expect(cjk.props.get("--USER__paraIndent")).toBe("2em");
    expect(cjk.props.get("--USER__letterSpacing")).toBe(`${s.letterSpacing}em`);
    expect(cjk.props.has("--USER__bodyHyphens")).toBe(false);
    expect(cjk.props.get("--USER__lineHeight")).toBe("1.8");
    const latin = fakeDoc();
    applyUserSettings(latin.doc, s, "latin");
    expect(latin.props.get("--USER__paraIndent")).toBe("1.5em");
    expect(latin.props.has("--USER__letterSpacing")).toBe(false);
    expect(latin.props.get("--USER__bodyHyphens")).toBe("auto");
    expect(latin.props.get("--USER__lineHeight")).toBe("1.52");
    expect(latin.props.get("--USER__fontFamily")).toMatch(/^-apple-system/);
  });

  it("puts Readium around the book and the text size behind it", () => {
    const [before, after] = bookStyles({ ...DEFAULT_READER_SETTINGS, fontSize: 21 });
    expect(before).toContain("Readium CSS");
    expect(before).toMatch(/:where\(html\[data-bh-script="latin"\]\) body \{ -webkit-hyphens: auto/);
    expect(after).toContain("--USER__paraIndent");
    expect(after).toContain("font-size: 21px !important");
    expect(after).not.toContain("column-width");
  });
});
