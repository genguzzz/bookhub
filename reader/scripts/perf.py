#!/usr/bin/env python3
"""Reader performance check (docs/READER.md §7): time to first page, page-turn frame times and text sharpness.

Loads a built reader.html the way the app does (top-level page, window.ReactNativeWebView channel), in Playwright
Chromium at an iPhone-like viewport (390x844, deviceScaleFactor 3, touch).

  python3 reader/scripts/perf.py [--dist reader/dist] [--book <path under data/sample>] [--throttle 4] [--out /tmp/bh-perf]

Measures
  open   time from `open` to the first page on screen, book over http (cold) and from a file:// URL (cached copy)
  turns  per turn mode: rAF frame intervals during tap turns and a finger drag, CPU throttled (--throttle)
  crisp  screenshot after a turn at rest vs. a reference render of the same page opened directly (pixel diff)
"""
import argparse
import functools
import http.server
import json
import os
import statistics
import sys
import threading
import time
from pathlib import Path

from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[2]


class Handler(http.server.SimpleHTTPRequestHandler):
    routes: dict = {}

    def translate_path(self, path):
        from urllib.parse import unquote, urlsplit
        p = unquote(urlsplit(path).path)
        for prefix, base in self.routes.items():
            if p.startswith(prefix):
                return str(Path(base) / p[len(prefix):].lstrip("/"))
        return "/nonexistent"

    def log_message(self, *a):
        pass


def serve(routes):
    Handler.routes = routes
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_address[1]}"


INIT = """
window.__bh = { msgs: [], t: {} };
window.ReactNativeWebView = { postMessage(s) { const m = JSON.parse(s); m.at = performance.now(); window.__bh.msgs.push(m); } };
window.__bhPost = (m) => {
  window.__bh.t.open = performance.now(); window.__bh.t.shown = null;
  // first page on screen: the frame in which the loading cover is gone (same rule for every reader version)
  const poll = (t) => { if (document.querySelector('.cover.hide')) window.__bh.t.shown = t; else requestAnimationFrame(poll); };
  requestAnimationFrame(poll);
  window.postMessage(JSON.stringify(Object.assign({ v: 1 }, m)), '*');
};
window.__frames = null;
window.__recStart = () => { window.__frames = []; const loop = (t) => { if (!window.__frames) return; window.__frames.push(t); requestAnimationFrame(loop); }; requestAnimationFrame(loop); };
window.__recStop = () => { const f = window.__frames || []; window.__frames = null; return f; };
"""

SETTINGS = {}  # the reader fills in defaults


def open_msg(url, fmt, mode, locator=None):
    s = dict(SETTINGS)
    s["turnMode"] = mode
    s["followSystem"] = False
    s["theme"] = "day"
    return {
        "type": "open",
        "book": {"bookId": 1, "fileId": 1, "title": "perf", "format": fmt, "engine": "foliate", "url": url, "direction": "ltr"},
        "settings": s,
        "annotations": [],
        "locator": locator,
        "device": {"platform": "ios", "safeArea": {"top": 0, "bottom": 0, "left": 0, "right": 0}, "systemDark": False},
    }


def wait_first_page(page, timeout=30):
    """First page on screen: the loading overlay is gone and the book view has laid out (the reader's own mark when
    available)."""
    t0 = time.time()
    while time.time() - t0 < timeout:
        r = page.evaluate("""() => {
          const m = performance.getEntriesByName('bh:first-page')[0];
          const err = document.querySelector('.error, .err');
          const loading = document.querySelector('.loading.show, .loading:not(.hide)');
          const msgs = window.__bh.msgs;
          const loaded = msgs.find(x => x.type === 'loaded');
          const error = msgs.find(x => x.type === 'error');
          return { mark: window.__bh.t.shown, loaded: null, error: error ? error.message : null,
                   open: window.__bh.t.open, timing: loaded ? loaded.timing || null : null };
        }""")
        if r["error"]:
            raise RuntimeError(r["error"])
        if r["mark"] is not None:
            time.sleep(0.15)
            r["timing"] = page.evaluate("() => { const l = window.__bh.msgs.find(x => x.type === 'loaded'); return l ? l.timing || null : null }")
            return r
        time.sleep(0.01)
    raise TimeoutError("first page not shown")


def new_page(browser, throttle=1):
    ctx = browser.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=3, has_touch=True, is_mobile=True)
    ctx.add_init_script(INIT)
    page = ctx.new_page()
    cdp = ctx.new_cdp_session(page)
    if throttle > 1:
        cdp.send("Emulation.setCPUThrottlingRate", {"rate": throttle})
    return ctx, page, cdp


def load_reader(page, reader_url):
    page.goto(reader_url)
    page.wait_for_function("() => window.__bh.msgs.some(m => m.type === 'ready')")


def open_book(page, url, fmt, mode, locator=None):
    page.evaluate("m => window.__bhPost(m)", open_msg(url, fmt, mode, locator))
    r = wait_first_page(page)
    page.wait_for_timeout(50)
    return r


def stats(frames):
    d = [b - a for a, b in zip(frames, frames[1:])]
    if not d:
        return {"frames": 0}
    d.sort()
    return {
        "frames": len(d),
        "mean": round(statistics.mean(d), 1),
        "p95": round(d[int(len(d) * 0.95) - 1 if len(d) > 1 else 0], 1),
        "max": round(d[-1], 1),
        "over25": sum(1 for x in d if x > 25),
    }


def tap_turns(page, n=4):
    page.evaluate("() => window.__recStart()")
    for _ in range(n):
        page.evaluate("() => window.postMessage(JSON.stringify({v:1,type:'turn',dir:'next'}), '*')")
        page.wait_for_timeout(900)
    return page.evaluate("() => window.__recStop()")


def drag_turn(page, cdp, forward=True, steps=24):
    y = 600
    x0, x1 = (330, 40) if forward else (60, 350)
    page.evaluate("() => window.__recStart()")
    cdp.send("Input.dispatchTouchEvent", {"type": "touchStart", "touchPoints": [{"x": x0, "y": y}]})
    for i in range(1, steps + 1):
        x = x0 + (x1 - x0) * i / steps
        cdp.send("Input.dispatchTouchEvent", {"type": "touchMove", "touchPoints": [{"x": x, "y": y - i}]})
        page.wait_for_timeout(16)
    cdp.send("Input.dispatchTouchEvent", {"type": "touchEnd", "touchPoints": []})
    page.wait_for_timeout(900)
    return page.evaluate("() => window.__recStop()")


def relocates(page):
    return page.evaluate("() => window.__bh.msgs.filter(m => m.type === 'relocate').length")


def last_locator(page):
    return page.evaluate("() => { const r = window.__bh.msgs.filter(m => m.type === 'relocate'); return r.length ? r[r.length-1].locator : null }")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dist", default=str(ROOT / "reader/dist"))
    ap.add_argument("--book", default="library-books/Lu Xun/The Real Story of Ah-Q and Other Tales of China_ The Complete Fiction of Lu Xun.epub")
    ap.add_argument("--throttle", type=float, default=4)
    ap.add_argument("--modes", default="slide,cover,curl,none")
    ap.add_argument("--out", default="/tmp/bh-perf")
    ap.add_argument("--label", default="run")
    a = ap.parse_args()
    out = Path(a.out)
    out.mkdir(parents=True, exist_ok=True)

    srv, base = serve({"/reader/": a.dist, "/sample/": str(ROOT / "data/sample")})
    book_path = ROOT / "data/sample" / a.book
    from urllib.parse import quote
    http_url = f"{base}/sample/{quote(a.book)}"
    file_url = book_path.as_uri()
    fmt = book_path.suffix.lstrip(".").lower()
    result = {"label": a.label, "book": a.book, "bundle_bytes": os.path.getsize(Path(a.dist) / "reader.html")}

    with sync_playwright() as p:
        browser = p.chromium.launch(args=["--allow-file-access-from-files"])
        # ---- open ----
        opens = {}
        for kind, url, page_url in (("http", http_url, f"{base}/reader/reader.html"),
                                    ("file", file_url, (Path(a.dist) / "reader.html").as_uri())):
            times = []
            for i in range(3):
                ctx, page, cdp = new_page(browser, a.throttle)
                t0 = time.time()
                load_reader(page, page_url)
                ready_ms = (time.time() - t0) * 1000
                try:
                    r = open_book(page, url, fmt, "slide")
                    first = r["mark"] - r["open"]
                    times.append({"ready_ms": round(ready_ms), "first_page_ms": round(first), "timing": r["timing"]})
                except Exception as e:  # noqa: BLE001
                    times.append({"error": str(e)[:200]})
                ctx.close()
            opens[kind] = times
        result["open"] = opens

        # ---- turns ----
        turns = {}
        for mode in a.modes.split(","):
            ctx, page, cdp = new_page(browser, 1)
            load_reader(page, f"{base}/reader/reader.html")
            open_book(page, http_url, fmt, mode)
            page.wait_for_timeout(1500)  # let deferred work (mirror view, preloads) finish
            cdp.send("Emulation.setCPUThrottlingRate", {"rate": a.throttle})
            n0 = relocates(page)
            tap = stats(tap_turns(page))
            n1 = relocates(page)
            drag = stats(drag_turn(page, cdp, True))
            n2 = relocates(page)
            back = stats(drag_turn(page, cdp, False))
            n3 = relocates(page)
            tap["turned"], drag["turned"], back["turned"] = n1 - n0, n2 - n1, n3 - n2
            cdp.send("Emulation.setCPUThrottlingRate", {"rate": 1})
            # ---- crisp: rest after a turn vs. a direct render of the same page ----
            page.evaluate("() => window.postMessage(JSON.stringify({v:1,type:'turn',dir:'next'}), '*')")
            page.wait_for_timeout(1200)
            loc = last_locator(page)
            residue = page.evaluate("""() => [...document.querySelectorAll('.page')].map(e => ({ cls: e.className,
              transform: e.style.transform, clip: e.style.clipPath, willChange: e.style.willChange, vis: getComputedStyle(e).visibility }))""")
            shot_turn = out / f"{a.label}-{mode}-after-turn.png"
            page.screenshot(path=str(shot_turn))
            ctx.close()
            ctx2, page2, _ = new_page(browser, 1)
            load_reader(page2, f"{base}/reader/reader.html")
            open_book(page2, http_url, fmt, mode, loc)
            page2.wait_for_timeout(1200)
            shot_ref = out / f"{a.label}-{mode}-reference.png"
            page2.screenshot(path=str(shot_ref))
            ctx2.close()
            turns[mode] = {"tap": tap, "drag_fwd": drag, "drag_back": back, "diff": image_diff(shot_turn, shot_ref), "rest": residue}
        result["turns"] = turns
        browser.close()
    srv.shutdown()
    print(json.dumps(result, ensure_ascii=False, indent=1))
    (out / f"{a.label}.json").write_text(json.dumps(result, ensure_ascii=False, indent=1))


def image_diff(a, b):
    """Share of pixels that differ by more than 8/255 in any channel, and the mean absolute difference."""
    try:
        from PIL import Image, ImageChops
    except ImportError:
        return None
    ia = Image.open(a).convert("RGB")
    ib = Image.open(b).convert("RGB")
    if ia.size != ib.size:
        return {"size_mismatch": [ia.size, ib.size]}
    d = ImageChops.difference(ia, ib)
    px = list(d.getdata())
    n = len(px)
    big = sum(1 for p in px if max(p) > 8)
    return {"pixels_differ": round(big / n, 5), "mean_abs": round(sum(sum(p) for p in px) / (3 * n), 3)}


if __name__ == "__main__":
    sys.exit(main())
