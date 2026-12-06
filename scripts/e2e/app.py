#!/usr/bin/env python3
# Expo web app e2e against the real Go server (via Metro's dev proxy): scripts/dev.sh up --app first. Usage: scripts/e2e/app.py [http://127.0.0.1:8081]
# Needs Python Playwright with its Chromium; screenshots go to $BOOKHUB_SHOTS (default /tmp/bookhub-shots).
import json, sys, time, urllib.request, urllib.parse, os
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
        pg.get_by_label("更多").first.click(); pg.get_by_text("分享", exact=True).first.click()
        pg.get_by_text("生成链接并分享").first.wait_for(timeout=5000); pg.wait_for_timeout(600)
        pg.get_by_text("生成链接并分享").first.click(); pg.wait_for_timeout(1500)
        shares = api("GET", "/api/shares", tok=T)
        assert len(shares) == before + 1, "series share created"
        assert shares[0]["kind"] == "series", shares[0]["kind"]
        api("DELETE", f"/api/shares/{shares[0]['id']}", tok=T)
    step("series 分享", series_share)
    # multi-user (docs/MULTIUSER.md): an invited user registers in the app, starts with an empty library, adds a book
    # that is already on the server, sees the quota, and gets no admin-only actions; shots in day and night
    MU = os.environ.get("BOOKHUB_MU_SHOTS", "/tmp/bh-multiuser-shots"); os.makedirs(MU, exist_ok=True)
    stamp = str(int(time.time()))
    mail = f"app-{stamp}@example.com"
    user = {}
    def mu_register():
        code = api("POST", "/api/admin/invites", {"count": 1, "note": "app e2e"}, tok=T)[0]["code"]
        ctx = br.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, color_scheme="light")
        p = ctx.new_page(); user["ctx"], user["pg"] = ctx, p
        p.on("pageerror", lambda e: errs.append(str(e)))
        p.on("dialog", lambda d: d.accept())
        p.goto(APP + "/account"); p.get_by_text("服务器可以连接").first.wait_for(timeout=20000)
        p.get_by_text("注册", exact=True).first.click()
        p.get_by_placeholder("邮箱").fill(mail)
        p.get_by_placeholder("设置密码（至少 8 位）").fill("short")
        p.get_by_placeholder("邀请码").fill(code)
        p.get_by_text("注册并登录").first.click()
        p.get_by_text("密码至少 8 位").first.wait_for(timeout=5000)
        p.get_by_placeholder("设置密码（至少 8 位）").fill("password-e2e")
        p.get_by_placeholder("邀请码").fill("AAAAA-AAAAA")
        p.get_by_text("注册并登录").first.click()
        p.get_by_text("邀请码不存在，请检查后重新输入").first.wait_for(timeout=5000)
        p.wait_for_timeout(500); p.screenshot(path=f"{MU}/app-register-error.png")
        p.get_by_placeholder("邀请码").fill(code)
        p.get_by_text("注册并登录").first.click()
        p.wait_for_function("() => JSON.parse(localStorage.getItem('bookhub.settings') || '{}').token", timeout=15000)
        user["tok"] = json.loads(p.evaluate("localStorage.getItem('bookhub.settings')"))["token"]
        assert api("GET", "/api/books", tok=user["tok"])["total"] == 0, "new user's library is empty"
        p.goto(APP + "/"); p.wait_for_timeout(3000)
        assert p.get_by_text("桃花源记").count() == 0, "home is empty"
        p.screenshot(path=f"{MU}/app-home-empty.png")
    step("multi-user: register with an invite → empty home", mu_register)
    def mu_add():
        p = user["pg"]
        p.goto(APP + "/source/sample?q=" + urllib.parse.quote("桃花")); p.get_by_text("服务器已有").first.wait_for(timeout=20000)
        p.wait_for_timeout(800); p.screenshot(path=f"{MU}/app-source-instore.png")
        p.goto(APP + f"/item/sample/{item['id']}"); p.get_by_text("加入书库").first.wait_for(timeout=20000)
        p.wait_for_timeout(800); p.screenshot(path=f"{MU}/app-item-instore.png")
        p.get_by_text("加入书库").first.click()
        p.get_by_text("已加入书库").first.wait_for(timeout=10000)
        p.get_by_text("在书库中打开").first.wait_for(timeout=5000)
        p.wait_for_timeout(600); p.screenshot(path=f"{MU}/app-item-added.png")
        p.goto(APP + "/"); p.get_by_text("桃花源记").first.wait_for(timeout=15000)
        p.goto(APP + "/me"); p.get_by_text("已用 1 / 200 部作品").first.wait_for(timeout=15000)
        assert p.get_by_text("回收站").count() == 0 and p.get_by_text("管理后台").count() == 0, "admin rows hidden"
        p.wait_for_timeout(600); p.screenshot(path=f"{MU}/app-me-quota.png")
    step("multi-user: 服务器已有 → 加入书库 → on home, quota line", mu_add)
    def mu_menu():
        p = user["pg"]
        bid = [x for x in api("GET", "/api/books", tok=user["tok"])["items"] if "桃花" in x["title"]][0]["id"]
        user["bid"] = bid
        p.goto(APP + f"/book/{bid}"); p.get_by_text("开始阅读").first.wait_for(timeout=15000)
        p.get_by_label("更多").first.click(); p.get_by_text("从书库移除").first.wait_for(timeout=5000)
        for t in ("移到回收站", "编辑信息", "匹配元数据", "重新读取文件信息"):
            assert p.get_by_text(t, exact=True).count() == 0, t + " shown to a user"
        p.wait_for_timeout(500); p.screenshot(path=f"{MU}/app-book-menu-user.png")
        p.get_by_text("从书库移除").first.click()
        p.get_by_text("已从书库移除").first.wait_for(timeout=10000)
        assert api("GET", "/api/me", tok=user["tok"])["quota"]["used"] == 0, "removed"
        p.goto(APP + f"/book/{bid}"); p.wait_for_timeout(3000)
        p.screenshot(path=f"{MU}/app-book-notfound.png")
        assert p.get_by_text("开始阅读").count() == 0, "a removed book does not open"
    step("multi-user: user book menu (从书库移除, no admin actions) → 404 state", mu_menu)
    def mu_night():
        # the same user in night mode: account (register form signed out), item page, me
        api("POST", "/api/me/library", {"bookIds": [user["bid"]]}, tok=user["tok"])
        ctx = br.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, color_scheme="dark")
        p = ctx.new_page(); p.on("pageerror", lambda e: errs.append(str(e)))
        p.goto(APP + "/account"); p.get_by_text("服务器可以连接").first.wait_for(timeout=20000)
        p.get_by_text("注册", exact=True).first.click(); p.wait_for_timeout(600)
        p.screenshot(path=f"{MU}/app-register-night.png")
        p.get_by_text("登录", exact=True).first.click()
        p.get_by_placeholder("用户名或邮箱").fill(mail); p.get_by_placeholder("密码").fill("password-e2e")
        p.get_by_text("登录", exact=True).last.click()
        p.wait_for_function("() => JSON.parse(localStorage.getItem('bookhub.settings') || '{}').token", timeout=15000)
        p.goto(APP + "/me"); p.get_by_text("已用 1 / 200 部作品").first.wait_for(timeout=15000)
        p.wait_for_timeout(600); p.screenshot(path=f"{MU}/app-me-quota-night.png")
        p.goto(APP + f"/item/sample/{item['id']}"); p.get_by_text("在书库中打开").first.wait_for(timeout=20000)
        p.wait_for_timeout(600); p.screenshot(path=f"{MU}/app-item-night.png")
        ctx.close()
    step("multi-user: night theme, login by email", mu_night)
    def mu_admin():
        pg.goto(APP + "/me"); pg.get_by_text("管理后台").first.wait_for(timeout=15000)
        pg.get_by_text("书库：").count()
        pg.wait_for_timeout(600); pg.screenshot(path=f"{MU}/app-me-admin.png")
        pg.goto(APP + f"/book/{bid}"); pg.get_by_text("开始阅读").first.wait_for(timeout=15000)
        pg.get_by_label("更多").first.click(); pg.get_by_text("移到回收站").first.wait_for(timeout=5000)
        assert pg.get_by_text("从书库移除").count() > 0 and pg.get_by_text("编辑信息").count() > 0, "admin menu"
        pg.wait_for_timeout(500); pg.screenshot(path=f"{MU}/app-book-menu-admin.png")
    step("multi-user: admin sees 管理后台 and keeps delete/edit", mu_admin)
    if user.get("tok"):
        uid = [u for u in api("GET", "/api/admin/users", tok=T) if u.get("email") == mail]
        if uid: api("DELETE", f"/api/admin/users/{uid[0]['id']}", tok=T)
    br.close()
print("errors", errs[:8]); print("fails", fails)
sys.exit(1 if fails or errs else 0)
