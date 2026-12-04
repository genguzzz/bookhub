# foliate-js (vendored)

- Source: https://github.com/readest/foliate-js (Readest's fork of johnfactotum/foliate-js)
- Commit: `74f36c98ffc9b5c3139628091e26bc4aafabdb1a` (2026-12-04)
- Vendored: 2026-12-04
- License: MIT (`LICENSE`, kept unchanged). Bundled third-party code: `vendor/zip.js` (zip.js, BSD-3-Clause),
  `vendor/fflate.js` (fflate, MIT).

## What was copied

The library modules only: `view.js`, `paginator.js`, `fixed-layout.js`, `epub.js`, `epubcfi.js`, `mobi.js`,
`fb2.js`, `comic-book.js`, `overlayer.js`, `progress.js`, `search.js`, `section-chunks.js`, `text-walker.js`,
`tts.js`, `footnotes.js`, `dict.js`, `quote-image.js`, `uri-template.js`, `pdf.js`, `vendor/zip.js`,
`vendor/fflate.js`, `LICENSE`, `README.md`.

Not copied: the demo app (`reader.html`, `reader.js`, `ui/`), `opds.js`, tests, build files and `vendor/pdfjs/`
(12 MB; the reader uses the `pdfjs-dist` package, loaded lazily, see docs/READER.md §1).

## Local patches

One: `view.js` `#locate` also reports `startFraction`, the book fraction where the page on screen starts
(upstream `fraction` is where it ends, so a first page of a short book reads as 30–90 %), and
`sectionPage: { fraction, size }` (in-section start and page size) for the page counter. Marked
`bookhub patch`; re-apply it when updating. Everything else is byte-for-byte the upstream files at the
commit above. Two imports are replaced at build
time by `reader/vite.config.ts` (`foliateStubs`), without touching the files:

- `./pdf.js` imported by `view.js` → a stub; PDFs open in our PDF engine, never through `makeBook`.
- `construct-style-sheets-polyfill` imported by `fixed-layout.js` → empty; every supported engine
  (Safari/WKWebView 16.4+, Chrome 73+) has constructable stylesheets.

## Updating

Copy the same file list from a newer commit, update the commit and date above, run `npm test` and the manual
checks in docs/READER.md §7 (open an EPUB, a MOBI/AZW3, an FB2, turn pages in every mode, highlight, search).
