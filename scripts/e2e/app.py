#!/usr/bin/env python3
# Expo web app e2e against the real Go server (via Metro's dev proxy): scripts/dev.sh up --app first. Usage: scripts/e2e/app.py [http://127.0.0.1:8081]
# Needs Python Playwright with its Chromium; screenshots go to $BOOKHUB_SHOTS (default /tmp/bookhub-shots).
import json, sys, urllib.request, urllib.parse, os
from playwright.sync_api import sync_playwright
APP = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8081"  # Metro also proxies /api to the server
SHOT = os.environ.get("BOOKHUB_SHOTS", "/tmp/bookhub-shots"); os.makedirs(SHOT, exist_ok=True)
o = urllib.request.build_opener(urllib.request.ProxyHandler({}))
def api(m, p, b=None, tok=None):
    r = urllib.request.Request(APP+p, data=json.dumps(b).encode() if b is not None else None, method=m, headers={"content-type":"application/json", **({"authorization":"Bearer "+tok} if tok else {})})
    x = o.open(r, timeout=60).read(); return json.loads(x) if x else {}
T = api("POST", "/api/auth/login", {"username":"admin","password":"bookhub-dev","device":"app-e2e"})["token"]
for it in api("GET", "/api/sources/sample/search?q="+urllib.parse.quote("桃花"), tok=T)["items"]:
    if it.get("inLibrary"): api("DELETE", f"/api/books/{it['inLibrary']['bookId']}?files=true", tok=T)
item = [i for i in api("GET", "/api/sources/sample/search?q="+urllib.parse.quote("桃花"), tok=T)["items"] if "epub" in i["formats"]][0]
api("DELETE", "/api/tasks?state=finished", tok=T)
errs, fails = [], []
def step(name, fn):
    try:
        fn(); print("ok  ", name, flush=True)
    except Exception as e:
        fails.append(name); print("FAIL", name, str(e).splitlines()[0][:200], flush=True)
        pg.screenshot(path=f"{SHOT}/app-fail-{len(fails)}.png")
with sync_playwright() as pw:
    br = pw.chromium.launch(args=["--no-proxy-server","--disable-dev-shm-usage"])
    pg = br.new_page(viewport={"width": 393, "height": 852}, device_scale_factor=2)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    pg.on("console", lambda m: m.type == "error" and errs.append(m.text[:200]))
    def login():
        # no login gate: signed out, the home page shows "Go to settings to sign in" → Me → Account & server
        pg.goto(APP + "/"); pg.get_by_text("去设置登录").first.wait_for(timeout=20000)
        pg.screenshot(path=f"{SHOT}/app-signed-out.png")
        pg.get_by_text("去设置登录").first.click()
        pg.get_by_text("服务器可以连接").first.wait_for(timeout=15000)
        pg.screenshot(path=f"{SHOT}/app-account.png")
        pg.get_by_placeholder("用户名").fill("admin")
        pg.get_by_placeholder("密码").fill("bookhub-dev")
        pg.get_by_text("登录", exact=True).last.click()
        pg.get_by_text("最近添加").first.wait_for(timeout=20000)
        pg.wait_for_timeout(1500); pg.screenshot(path=f"{SHOT}/app-home.png")
    step("login → 首页", login)
    def download():
        pg.goto(APP + f"/item/sample/{item['id']}"); pg.wait_for_timeout(3000)
        pg.get_by_role("button", name="下载", exact=True).first.click()
        pg.get_by_text("已入库").first.wait_for(timeout=30000)
        pg.wait_for_timeout(800); pg.screenshot(path=f"{SHOT}/app-download.png")
    step("source item → 下载 → 已入库 (SSE)", download)
    bid = None
    def openbook():
        global bid
        srch = api("GET", "/api/sources/sample/search?q="+urllib.parse.quote("桃花"), tok=T)
        bid = [i for i in srch["items"] if i.get("inLibrary")][0]["inLibrary"]["bookId"]
        pg.goto(APP + f"/book/{bid}"); pg.get_by_text("开始阅读").first.wait_for(timeout=15000)
        pg.screenshot(path=f"{SHOT}/app-book.png")
        pg.get_by_text("开始阅读").first.click()
        pg.wait_for_timeout(6000)
        pg.screenshot(path=f"{SHOT}/app-reader.png")
    step("book page → 开始阅读 → reader", openbook)
    def readalice():
        b = [x for x in api("GET", "/api/books?limit=50", tok=T)["items"] if "Wonderland" in x["title"]][0]
        api("DELETE", f"/api/books/{b['id']}/progress", tok=T)
        pg.goto(APP + f"/read/{b['id']}"); pg.wait_for_timeout(7000)
        for _ in range(5):
            pg.mouse.click(370, 430); pg.wait_for_timeout(800)
        pg.wait_for_timeout(3000)
        pg.screenshot(path=f"{SHOT}/app-reader-alice.png")
        p = api("GET", f"/api/books/{b['id']}/progress", tok=T)
        print("     progress", p and (round(p["percentage"], 3), p["device"]))
        assert p and 0 < p["percentage"] < 1, "progress not saved"
    step("reader page turns → progress saved", readalice)
    def comic():
        b = [x for x in api("GET", "/api/books?limit=50", tok=T)["items"] if x["kind"] == "comic"][0]
        pg.goto(APP + f"/read/{b['id']}"); pg.wait_for_timeout(6000)
        pg.screenshot(path=f"{SHOT}/app-comic.png")
    step("comic reader", comic)
    def tabs():
        for path, text in (("/discover", "电子书"), ("/tasks", "进行中"), ("/me", "外观"), ("/libraries-tab", None)):
            if text is None: continue
            pg.goto(APP + path); pg.get_by_text(text).first.wait_for(timeout=15000)
            pg.wait_for_timeout(1200); pg.screenshot(path=f"{SHOT}/app{path.replace('/','-')}.png")
    step("tabs 发现/任务/我的", tabs)
    def search():
        pg.goto(APP + "/search"); pg.wait_for_timeout(2500)
        pg.locator("input").first.fill("libai"); pg.keyboard.press("Enter"); pg.wait_for_timeout(2500)
        pg.screenshot(path=f"{SHOT}/app-search.png")
        pg.get_by_text("李白诗选").first.wait_for(timeout=10000)
    step("library search (pinyin)", search)
    def share():
        # More → Share → Create (on web the link is copied), then Me → Manage shares lists it
        before = len(api("GET", "/api/shares", tok=T))
        pg.goto(APP + f"/book/{bid}"); pg.get_by_text("开始阅读").first.wait_for(timeout=15000)
        pg.get_by_label("更多").first.click(); pg.get_by_text("分享", exact=True).first.click()
        pg.get_by_text("生成链接并分享").first.wait_for(timeout=5000); pg.wait_for_timeout(600)
        pg.screenshot(path=f"{SHOT}/app-share-sheet.png")
        pg.get_by_text("生成链接并分享").first.click(); pg.wait_for_timeout(1500)
        shares = api("GET", "/api/shares", tok=T)
        assert len(shares) == before + 1, "share created"
        pg.goto(APP + "/shares"); pg.get_by_text("桃花源记").first.wait_for(timeout=10000)
        pg.wait_for_timeout(800); pg.screenshot(path=f"{SHOT}/app-shares.png")
        api("DELETE", f"/api/shares/{shares[0]['id']}", tok=T)
    step("book 更多 → 分享 → 分享管理", share)
    def series_share():
        # a whole work (series) is shareable too, and its page groups chapters by volume
        s = api("GET", "/api/series?limit=20", tok=T)["items"]
        sid = next(x["id"] for x in s if x["bookCount"] > 1)
        before = len(api("GET", "/api/shares", tok=T))
        pg.goto(APP + f"/series/{sid}"); pg.get_by_text("关联作品").first.wait_for(timeout=15000)
        pg.wait_for_timeout(800); pg.screenshot(path=f"{SHOT}/app-series.png")
        pg.get_by_label("分享系列").first.click()
        pg.get_by_text("生成链接并分享").first.wait_for(timeout=5000); pg.wait_for_timeout(600)
        pg.get_by_text("生成链接并分享").first.click(); pg.wait_for_timeout(1500)
        shares = api("GET", "/api/shares", tok=T)
        assert len(shares) == before + 1, "series share created"
        assert shares[0]["kind"] == "series", shares[0]["kind"]
        api("DELETE", f"/api/shares/{shares[0]['id']}", tok=T)
    step("series 分享", series_share)
    br.close()
print("errors", errs[:8]); print("fails", fails)
sys.exit(1 if fails or errs else 0)
