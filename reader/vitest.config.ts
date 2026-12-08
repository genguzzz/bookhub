import { defineConfig } from "vitest/config";
import { fileURLToPath } from "node:url";

export default defineConfig({
  resolve: { alias: { "@shared": fileURLToPath(new URL("../shared", import.meta.url)) } },
  // css: the book styles import Readium CSS as text (?raw), which vitest otherwise replaces with ""
  test: { include: ["test/**/*.test.ts"], environment: "node", css: true },
});
