#!/usr/bin/env python3
# Web UI e2e against the Go-served build: login → "Find books" sample source → download → book → reader → progress.
# Needs Python Playwright with its Chromium (pip install playwright && playwright install chromium); see docs/DEV.md.
# Usage: scripts/e2e/web.py [base]   base = http://127.0.0.1:8090 (Go-served build) or http://127.0.0.1:5173 (vite dev); API calls go to base too
import json, os, sys, time, urllib.request, urllib.parse
from playwright.sync_api import sync_playwright
BASE = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8090"
SHOT = os.environ.get("BOOKHUB_SHOTS", "/tmp/bookhub-shots")
os.makedirs(SHOT, exist_ok=True)
o = urllib.request.build_opener(urllib.request.ProxyHandler({}))
def api(m, p, b=None, tok=None):
    r = urllib.request.Request(BASE+p, data=json.dumps(b).encode() if b is not None else None, method=m, headers={"content-type":"application/json", **({"authorization":"Bearer "+tok} if tok else {})})
    x = o.open(r, timeout=60).read(); return json.loads(x) if x else {}
T = api("POST", "/api/auth/login", {"username":"admin","password":"bookhub-dev","device":"web-e2e"})["token"]
# make the sample "Peach Blossom Spring" downloadable again
for it in api("GET", "/api/sources/sample/search?q="+urllib.parse.quote("桃花"), tok=T)["items"]:
    if it.get("inLibrary"): api("DELETE", f"/api/books/{it['inLibrary']['bookId']}?files=true", tok=T)
item = [i for i in api("GET", "/api/sources/sample/search?q="+urllib.parse.quote("桃花"), tok=T)["items"] if "epub" in i["formats"]][0]
errors = []
with sync_playwright() as pw:
    br = pw.chromium.launch(args=["--no-proxy-server","--disable-dev-shm-usage"])
    pg = br.new_page(viewport={"width": 1280, "height": 860})
    pg.on("console", lambda m: m.type == "error" and errors.append(m.text))
    pg.on("pageerror", lambda e: errors.append(str(e)))
    pg.goto(BASE + "/login")
    pg.locator("input").nth(0).fill("admin"); pg.locator("input").nth(1).fill("bookhub-dev")
    pg.get_by_role("button", name="登录", exact=True).click()
    pg.wait_for_url(lambda u: "/login" not in u, timeout=15000)
    pg.wait_for_timeout(1200); pg.screenshot(path=f"{SHOT}/web-home.png")
    pg.goto(BASE + f"/discover/sample/{item['id']}")
    pg.get_by_role("button", name="下载", exact=True).first.click()
    open_btn = pg.get_by_role("button", name="查看", exact=True)
    open_btn.first.wait_for(timeout=20000)
    pg.screenshot(path=f"{SHOT}/web-download-done.png")
    open_btn.first.click()
    pg.wait_for_url("**/books/**", timeout=10000)
    bid = int(pg.url.rstrip("/").split("/")[-1])
    pg.wait_for_timeout(800); pg.screenshot(path=f"{SHOT}/web-book.png")
    pg.get_by_role("button", name="开始阅读").or_(pg.get_by_role("link", name="开始阅读")).first.click()
    pg.wait_for_url("**/read/**", timeout=10000)
    frame = pg.frame_locator("iframe")
    pg.wait_for_timeout(4000)
    for _ in range(3):
        pg.mouse.click(1180, 430); pg.wait_for_timeout(900)
    pg.screenshot(path=f"{SHOT}/web-reader.png")
    pg.wait_for_timeout(3500)
    prog = api("GET", f"/api/books/{bid}/progress", tok=T)
    print("progress", prog and (prog.get("percentage"), prog.get("device"), prog.get("locator")))
    # search page (library + pinyin)
    pg.goto(BASE + "/search?q=taohua"); pg.wait_for_timeout(1500); pg.screenshot(path=f"{SHOT}/web-search.png")
    pg.goto(BASE + "/tasks"); pg.wait_for_timeout(1000); pg.screenshot(path=f"{SHOT}/web-tasks.png")
    br.close()
print("errors", errors[:10])
assert prog and prog["device"] == "网页", "progress not saved by the web reader"
assert not errors, "browser errors"
print("web e2e passed")
