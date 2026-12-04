import { describe, expect, it } from "vitest";
import { DEFAULT_READER_SETTINGS, isHostMessage, isReaderMessage } from "@shared/reader-protocol";
import { effectiveTheme } from "../src/themes";

describe("protocol guards", () => {
  it("accepts versioned messages only", () => {
    expect(isReaderMessage({ v: 1, type: "ready", version: "x" })).toBe(true);
    expect(isHostMessage({ v: 1, type: "close" })).toBe(true);
    expect(isReaderMessage({ v: 2, type: "ready" })).toBe(false);
    expect(isReaderMessage({ type: "ready" })).toBe(false);
    expect(isReaderMessage("ready")).toBe(false);
    expect(isReaderMessage(null)).toBe(false);
  });
});

describe("themes", () => {
  it("follows the system with the day and night choices", () => {
    const s = { ...DEFAULT_READER_SETTINGS, followSystem: true, dayTheme: "sepia" as const, nightTheme: "black" as const };
    expect(effectiveTheme(s, false)).toBe("sepia");
    expect(effectiveTheme(s, true)).toBe("black");
    expect(effectiveTheme({ ...s, followSystem: false, theme: "night" }, false)).toBe("night");
  });
});
