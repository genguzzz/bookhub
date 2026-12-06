#!/usr/bin/env python3
"""End-to-end API check against a running 书库 server seeded by scripts/dev.sh (docs/DEV.md).

Calls every docs/API.md route the web and app use, and runs the main flow:
online source search → download (SSE until done) → ingest → book in library → file streams → progress saved;
then multiple users (docs/MULTIUSER.md): invite → register → empty library → add a store book → quota → admin console.
Mutates the dev database (creates a collection, annotations, a token, an upload, a throwaway user it deletes again;
downloads from the sample sources).

  scripts/api-smoke.py [--base http://127.0.0.1:8090] [--user admin --password bookhub-dev]
                       [--online libgen|zlib|...]   also search+download one real ebook from that source

Exit status 1 when any check fails; each failure prints the route, status and body.
"""
import argparse, json, sys, time, uuid, urllib.request, urllib.error, base64, io, zipfile

p = argparse.ArgumentParser()
p.add_argument("--base", default="http://127.0.0.1:8090")
p.add_argument("--user", default="admin")
p.add_argument("--password", default="bookhub-dev")
p.add_argument("--online", default="", help="source id for a live search + download (uses the network)")
p.add_argument("--query", default="Alice's Adventures in Wonderland")
args = p.parse_args()

opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))  # local server: never through a proxy
TOKEN = None
FAILS = []
OKS = 0


def call(method, path, body=None, *, raw=False, headers=None, expect=(200, 201, 202, 204), auth=True, timeout=60):
    global OKS
    h = dict(headers or {})
    data = None
    if body is not None and not isinstance(body, bytes):
        data = json.dumps(body).encode()
        h["content-type"] = "application/json"
    elif isinstance(body, bytes):
        data = body
    if auth and TOKEN:
        h["authorization"] = f"Bearer {TOKEN}"
    req = urllib.request.Request(args.base + path, data=data, method=method, headers=h)
    try:
        with opener.open(req, timeout=timeout) as r:
            status, payload, rh = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        status, payload, rh = e.code, e.read(), e.headers
    label = f"{method} {path}"
    if status not in expect:
        FAILS.append(f"{label} → {status} {payload[:300].decode('utf-8', 'replace')}")
        print(f"  FAIL {label} → {status}")
        return None
    OKS += 1
    if raw:
        return payload, rh
    if not payload:
        return {}
    try:
        return json.loads(payload)
    except ValueError:
        return payload


def check(cond, what):
    global OKS
    if cond:
        OKS += 1
    else:
        FAILS.append(what)
        print(f"  FAIL {what}")


def wait_task(task_id, timeout=300):
    """Follow /api/events (SSE) until the task finishes; returns the final Task.
    Subscribes first, then reads the task once, so a task that finished in between is not missed."""
    req = urllib.request.Request(args.base + "/api/events", headers={"authorization": f"Bearer {TOKEN}"})
    deadline = time.time() + timeout
    with opener.open(req, timeout=timeout) as r:
        t = call("GET", f"/api/tasks/{task_id}")
        if not t or t["status"] in ("done", "failed", "canceled"):
            return t or {}
        for line in r:
            line = line.decode().rstrip("\n")
            if line.startswith("data:"):
                ev = json.loads(line[5:])
                if ev.get("type") == "task.updated" and ev["task"]["id"] == task_id:
                    task = ev["task"]
                    check(isinstance(task.get("steps"), list), f"task.updated steps is a list (task {task_id})")
                    if task["status"] in ("done", "failed", "canceled"):
                        return task
            if time.time() > deadline:
                break
    return call("GET", f"/api/tasks/{task_id}") or {}


def section(name):
    print(f"== {name}")


# ---- 1. health + auth
section("auth")
call("GET", "/api/health", auth=False)
st = call("GET", "/api/auth/state", auth=False)
check(st and st.get("setupRequired") is False, "auth/state: setup done (run scripts/dev.sh up first)")
login = call("POST", "/api/auth/login", {"username": args.user, "password": args.password, "device": "api-smoke"}, auth=False)
if not login:
    print("cannot log in; stopping"); sys.exit(1)
TOKEN = login["token"]
call("GET", "/api/me")
tok = call("POST", "/api/me/tokens", {"name": "smoke"})
toks = call("GET", "/api/me/tokens")
if tok:
    call("DELETE", f"/api/me/tokens/{tok['info']['id']}")
call("PUT", "/api/me/kosync", {"username": "smoke", "password": "smoke-pass"})
ko = call("GET", "/api/me/kosync")
check(ko and ko.get("username") == "smoke", "kosync account saved")
call("GET", "/api/admin/users")
call("PUT", "/api/me/password", {"old": args.password, "new": args.password})

# ---- 2. libraries
section("libraries")
libs = call("GET", "/api/libraries") or []
check(len(libs) >= 2, "two libraries exist")
ebook_lib = next((l for l in libs if l["kind"] == "ebook"), None)
comic_lib = next((l for l in libs if l["kind"] == "comic"), None)
if ebook_lib:
    call("GET", f"/api/libraries/{ebook_lib['id']}")
    call("PATCH", f"/api/libraries/{ebook_lib['id']}", {"name": ebook_lib["name"]})
    scan = call("POST", f"/api/libraries/{ebook_lib['id']}/scan", {})
    if scan:
        check(wait_task(scan["id"], 60)["status"] == "done", "scan task done")
    call("GET", "/api/fs/dirs?path=" + urllib.request.quote(ebook_lib["rootPath"]))

# ---- 3. catalogue
section("catalogue")
books = call("GET", "/api/books?limit=50") or {"items": []}
check(len(books["items"]) >= 5, f"books listed ({len(books['items'])})")
for q in ("sort=title", "sort=added&order=desc", f"library={ebook_lib['id'] if ebook_lib else 1}", "format=epub", "status=unread"):
    call("GET", f"/api/books?{q}")
home = call("GET", "/api/home")
check(home and "continueReading" in home, "home has continueReading")
for q in ("狂人日记", "kuangren", "krrj", "libai", "Alice"):
    r = call("GET", "/api/search?q=" + urllib.request.quote(q))
    check(r and len(r.get("books", [])) > 0, f"search {q!r} finds books")
series = call("GET", "/api/series") or {"items": []}
if series["items"]:
    s = series["items"][0]
    sd = call("GET", f"/api/series/{s['id']}")
    call("PATCH", f"/api/series/{s['id']}", {"description": (sd or {}).get("description") or ""})
persons = call("GET", "/api/persons?role=author") or {"items": []}
if persons["items"]:
    call("GET", f"/api/persons/{persons['items'][0]['id']}")
call("GET", "/api/tags")
call("GET", "/api/metadata/providers")

epub = next((b for b in books["items"] if "epub" in b.get("formats", [])), None)
book = call("GET", f"/api/books/{epub['id']}") if epub else None
if book:
    bid = book["id"]
    f0 = book["files"][0]
    body, h = call("GET", f"/api/files/{f0['id']}/content", raw=True, headers={"range": "bytes=0-3"}, expect=(206,)) or (b"", {})
    check(body == b"PK\x03\x04", "file content range returns the zip header")
    call("GET", f"/api/files/{f0['id']}/download", raw=True)
    if book.get("cover"):
        call("GET", book["cover"]["url"] + "&w=320", raw=True)
    call("PATCH", f"/api/books/{bid}", {"tags": ["smoke"]})
    # progress: newest updatedAt wins
    now = time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime())
    loc = {"type": "cfi", "cfi": "epubcfi(/6/4!/4/2/1:0)", "fraction": 0.25}
    pr = call("PUT", f"/api/books/{bid}/progress", {"fileId": f0["id"], "locator": loc, "percentage": 0.25, "device": "api-smoke", "updatedAt": now})
    check(pr and pr.get("accepted") is True, "progress accepted")
    old = call("PUT", f"/api/books/{bid}/progress", {"fileId": f0["id"], "locator": loc, "percentage": 0.1, "device": "api-smoke", "updatedAt": "2020-01-01T00:00:00Z"})
    check(old and old.get("accepted") is False, "older progress rejected")
    g = call("GET", f"/api/books/{bid}/progress")
    check(g and abs(g["percentage"] - 0.25) < 1e-6, "progress read back")
    call("POST", f"/api/books/{bid}/finished", {"finished": True})
    call("DELETE", f"/api/books/{bid}/progress")
    # annotations
    an = call("POST", f"/api/books/{bid}/annotations", {"fileId": f0["id"], "kind": "highlight", "locator": loc, "text": "smoke", "note": None, "color": "yellow", "style": "highlight", "chapter": None})
    call("GET", f"/api/books/{bid}/annotations")
    if an:
        call("PATCH", f"/api/annotations/{an['id']}", {"note": "note"})
        call("GET", "/api/annotations")
        call("DELETE", f"/api/annotations/{an['id']}")
    # reader settings
    rs = call("GET", "/api/me/reader-settings")
    check(rs is not None and "global" in rs, "reader-settings has global")
    call("GET", f"/api/books/{bid}/reader-settings")
    call("PUT", f"/api/books/{bid}/reader-settings", {"fontSize": 20})
    call("DELETE", f"/api/books/{bid}/reader-settings")
    # metadata search (network; provider errors are per provider, the call itself must succeed)
    call("POST", f"/api/books/{bid}/metadata/search", {"providers": ["openlibrary"]}, timeout=90)
    # trash round trip
    call("DELETE", f"/api/books/{bid}")
    call("GET", "/api/trash")
    call("POST", f"/api/trash/{bid}/restore")

comic = call("GET", f"/api/books?library={comic_lib['id']}" if comic_lib else "/api/books?format=cbz") or {"items": []}
if comic["items"]:
    cb = call("GET", f"/api/books/{comic['items'][0]['id']}")
    fp = call("GET", f"/api/files/{cb['files'][0]['id']}/pages")
    check(fp and fp["count"] > 0, "comic pages listed")
    body, h = call("GET", f"/api/files/{cb['files'][0]['id']}/pages/0?w=320", raw=True) or (b"", {})
    check(len(body) > 100, "comic page image served")

# ---- 4. collections
section("collections")
col = call("POST", "/api/collections", {"name": "smoke-" + uuid.uuid4().hex[:6], "kind": "manual"})
if col and epub:
    call("POST", f"/api/collections/{col['id']}/items", {"bookIds": [epub["id"]]})
    call("GET", f"/api/books?collection={col['id']}")
    call("PUT", f"/api/collections/{col['id']}/order", {"bookIds": [epub["id"]]})
    call("DELETE", f"/api/collections/{col['id']}/items", {"bookIds": [epub["id"]]})
    call("PATCH", f"/api/collections/{col['id']}", {"name": col["name"] + "x"})
    call("DELETE", f"/api/collections/{col['id']}")
smart = call("POST", "/api/collections", {"name": "smart-" + uuid.uuid4().hex[:6], "kind": "smart", "rule": {"all": [{"field": "format", "op": "is", "value": "epub"}]}})
if smart:
    r = call("GET", f"/api/books?collection={smart['id']}")
    check(r and r["items"], "smart collection matches epubs")
    call("DELETE", f"/api/collections/{smart['id']}")
call("GET", "/api/collections")

section("shares")
if epub:
    sh = call("POST", "/api/shares", {"kind": "book", "targetId": epub["id"], "expiresIn": 3600, "allowDownload": False, "password": "pw"})
    if sh:
        base = f"/api/public/shares/{sh['token']}"
        call("GET", base, auth=False, expect=(403,))
        ps = call("GET", base, auth=False, headers={"x-share-password": "pw"})
        check(ps and ps.get("book") and ps["book"]["files"], "public share has the book and its files")
        if ps and ps.get("book") and ps["book"]["files"]:
            f = ps["book"]["files"][0]
            call("GET", f["url"], raw=True, auth=False, headers={"range": "bytes=0-15"}, expect=(206,))
            call("GET", f["url"] + "&download=1", raw=True, auth=False, expect=(403,))
        page, _ = call("GET", f"/s/{sh['token']}", raw=True, auth=False) or (b"", None)
        check(b'og:title' in page, "share page has Open Graph tags")
        check(any(x["id"] == sh["id"] for x in call("GET", "/api/shares") or []), "share listed")
        call("PATCH", f"/api/shares/{sh['id']}", {"expiresIn": 0, "password": ""})
        call("GET", base, auth=False)
        call("DELETE", f"/api/shares/{sh['id']}")
        call("GET", base, auth=False, expect=(410,))

# ---- 5. sources → download → ingest → library → read → progress
section("sources")
srcs = call("GET", "/api/sources") or []
check([s["id"] for s in srcs][:3] == ["zlib", "annas", "libgen"], "source registry order")
call("GET", "/api/sources/sample")
call("GET", "/api/sources/mangadex/explore")
sc = call("GET", "/api/sources/sample-comic/search?q=") or {"items": []}
check(sc["items"] and all(i.get("sourceId") == "sample-comic" for i in sc["items"]), "sample-comic: items carry sourceId")
# Find sources from a recommendation index (network: Douban Books subject 2567698, The Three-Body Problem): groups = enabled download sources of the kind
idx = {s["id"] for s in srcs if s["caps"].get("index")}
check(idx and all(not s["caps"]["download"] for s in srcs if s["id"] in idx), "index sources: caps.index, no download")
top = call("GET", "/api/sources/douban/explore/top250", timeout=120)
check(top and top["items"] and top["items"][0].get("rank") == 1 and top["items"][0].get("rating"), "douban top250: rank + rating")
fr = call("GET", "/api/sources/douban/items/2567698/find", timeout=120)
if fr:
    gids = [g["sourceId"] for g in fr["groups"]]
    check("sample" in gids and not idx & set(gids), "find: groups are the download sources (sample included)")
    check(fr["query"] == fr["queries"][0] and fr["kind"] == "ebook" and fr["authors"], "find: default query, kind, authors")


def download_flow(source_id, query, want_format=None, timeout=600):
    res = call("GET", f"/api/sources/{source_id}/search?q=" + urllib.request.quote(query), timeout=120)
    items = (res or {}).get("items", [])
    check(items, f"{source_id}: search {query!r} returns items")
    # clients build /item/{sourceId}/{itemId} from these: an empty sourceId opened "page not found" on the phone
    check(all(i.get("sourceId") == source_id for i in items), f"{source_id}: search items carry sourceId")
    for it in items:
        if want_format and want_format not in it.get("formats", []):
            continue
        if it.get("inLibrary"):
            continue
        det = call("GET", f"/api/sources/{source_id}/items/{urllib.request.quote(it['id'], safe='')}", timeout=120)
        if not det or not det.get("variants"):
            continue
        var = next((v for v in det["variants"] if not want_format or v["format"] == want_format), None)
        if not var:
            continue
        t = call("POST", "/api/downloads", {"sourceId": source_id, "itemId": it["id"], "variantId": var["id"], "title": it["title"]})
        if not t:
            return None
        t = wait_task(t["id"], timeout)
        check(t["status"] == "done", f"{source_id}: download task done ({t['status']} {t.get('error')})")
        return t
    check(False, f"{source_id}: no downloadable item for {query!r}")
    return None


prev = call("GET", "/api/sources/sample/search?q=" + urllib.request.quote("桃花")) or {"items": []}
for it in prev["items"]:
    if it.get("inLibrary"):  # downloaded by an earlier run: delete it (files too) so the flow runs again
        call("DELETE", f"/api/books/{it['inLibrary']['bookId']}?files=true")
t = download_flow("sample", "桃花", "epub")
new_ids = (t or {}).get("result", {}) or {}
new_ids = new_ids.get("bookIds") or []
if new_ids:
    nb = call("GET", f"/api/books/{new_ids[0]}")
    check(nb and nb.get("files"), "downloaded book is in the library with a file")
    if nb:
        body, _ = call("GET", f"/api/files/{nb['files'][0]['id']}/content", raw=True) or (b"", {})
        check(body[:2] == b"PK", "downloaded file streams")
        now = time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime())
        pr = call("PUT", f"/api/books/{nb['id']}/progress", {"fileId": nb["files"][0]["id"], "locator": {"type": "cfi", "cfi": "epubcfi(/6/2!/4/2/1:0)", "fraction": 0.5}, "percentage": 0.5, "device": "api-smoke", "updatedAt": now})
        check(pr and pr["accepted"], "progress saved on the downloaded book")
        h = call("GET", "/api/home")
        check(h and any(b["id"] == nb["id"] for b in h["continueReading"]), "downloaded book shows in 继续阅读")
        sr = call("GET", "/api/sources/sample/search?q=" + urllib.request.quote("桃花"))
        check(sr and any(i.get("inLibrary") for i in sr["items"]), "search result marked inLibrary after download")

# duplicate → waits in the pending-import queue; fake epub → fails at verification with retry action
bad = call("GET", "/api/sources/sample/search?q=not-a-book")
if bad and bad["items"]:
    det = call("GET", f"/api/sources/sample/items/{bad['items'][0]['id']}")
    t = call("POST", "/api/downloads", {"sourceId": "sample", "itemId": bad["items"][0]["id"], "variantId": det["variants"][0]["id"]})
    t = wait_task(t["id"], 60) if t else {}
    check(t.get("status") == "failed" and (t.get("error") or {}).get("action"), "fake EPUB fails at 校验 with an action")
    if t.get("id"):
        call("DELETE", f"/api/tasks/{t['id']}")

# comic chapters
cs = call("GET", "/api/sources/sample-comic/search?q=")
if cs and cs["items"]:
    it = cs["items"][0]
    det = call("GET", f"/api/sources/sample-comic/items/{it['id']}")
    chs = (det or {}).get("chapters") or []
    check(chs, "sample comic has chapters")
    if chs:
        pg = call("GET", f"/api/sources/sample-comic/items/{it['id']}/chapters/{chs[0]['id']}/pages")
        check(pg and pg["pages"], "online chapter pages listed")
        if pg and pg["pages"]:
            u = pg["pages"][0]["url"]
            call("GET", u[len(args.base):] if u.startswith("http") else u, raw=True)
        todo = [c["id"] for c in chs if not c.get("downloaded")][:2]
        if todo:
            t = call("POST", "/api/downloads", {"sourceId": "sample-comic", "itemId": it["id"], "chapterIds": todo})
            t = wait_task(t["id"], 120) if t else {}
            check(t.get("status") == "done", f"comic chapter download done ({t.get('status')} {t.get('error')})")
            sid = (t.get("result") or {}).get("seriesId")
            if sid:
                call("POST", f"/api/series/{sid}/check-updates")

if args.online:
    section(f"online: {args.online}")
    call("GET", f"/api/sources/{args.online}")
    download_flow(args.online, args.query, "epub", timeout=900)

# ---- 6. tasks + ingest
section("tasks + ingest")
call("GET", "/api/tasks?state=active")
call("GET", "/api/tasks?state=recent")
buf = io.BytesIO()
with zipfile.ZipFile(buf, "w") as z:
    z.writestr("hello.txt", "not a book")
boundary = "smoke" + uuid.uuid4().hex
fname = f"smoke-{uuid.uuid4().hex[:6]}.txt"
txt = ("第一章 开始\n\n" + "这是一段用于测试上传的文字。\n" * 50).encode()
mp = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{fname}\"\r\nContent-Type: text/plain\r\n\r\n").encode() + txt + f"\r\n--{boundary}--\r\n".encode()
up = call("POST", "/api/ingest/upload", mp, headers={"content-type": f"multipart/form-data; boundary={boundary}"})
call("GET", "/api/ingest?status=pending")
if up:
    item = up[0]
    if item.get("taskId"):  # target library has autoImport: the import already started
        check(wait_task(item["taskId"], 60).get("status") == "done", "upload → auto import done")
    else:
        call("PATCH", f"/api/ingest/{item['id']}", {"title": "冒烟测试"})
        t = call("POST", f"/api/ingest/{item['id']}/approve", {})
        if t:
            check(wait_task(t["id"], 60).get("status") == "done", "ingest approve → import done")
# an unsupported file comes back as a failed item; reject deletes it
mp = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"junk.bin\"\r\n\r\n").encode() + b"\x00junk" + f"\r\n--{boundary}--\r\n".encode()
bad = call("POST", "/api/ingest/upload", mp, headers={"content-type": f"multipart/form-data; boundary={boundary}"})
if bad:
    check(bad[0]["status"] == "failed", "unsupported upload → failed item")
    call("POST", f"/api/ingest/{bad[0]['id']}/reject")
call("DELETE", "/api/tasks?state=finished")

# ---- 7. multiple users: invite, register, personal library, quota, admin console
section("multi-user")
inv = call("POST", "/api/admin/invites", {"count": 1, "quota": 1, "note": "api-smoke"}) or [{}]
code = inv[0].get("code", "")
check(len(code) == 11 and code[5] == "-", "invite code shaped XXXXX-XXXXX")
email = f"smoke-{uuid.uuid4().hex[:8]}@example.com"
reg = call("POST", "/api/auth/register", {"email": email, "password": "smoke-pass-1", "inviteCode": code.lower(), "device": "api-smoke"}, auth=False)
call("POST", "/api/auth/register", {"email": "x" + email, "password": "smoke-pass-1", "inviteCode": code}, auth=False, expect=(400,))
store = call("GET", "/api/books?limit=5&sort=title") or {"items": []}
ADMIN_TOKEN = TOKEN
if reg:
    TOKEN = reg["token"]
    me = call("GET", "/api/me") or {}
    check(me.get("email") == email and me.get("quota") == {"limit": 1, "used": 0}, f"new user: email and quota ({me.get('quota')})")
    check((call("GET", "/api/books") or {}).get("total") == 0, "new user: empty library")
    check(not (call("GET", "/api/home") or {}).get("recent"), "new user: empty home")
    call("GET", "/api/admin/users", expect=(403,))
    if len(store["items"]) >= 2:
        a, b = store["items"][0]["id"], store["items"][1]["id"]
        call("GET", f"/api/books/{a}", expect=(404,))
        call("GET", f"/api/books/{a}/reading", expect=(404,))
        added = call("POST", "/api/me/library", {"bookIds": [a]}) or {}
        check(added.get("added") == 1 and added.get("quota", {}).get("used") == 1, f"add a store book ({added})")
        call("GET", f"/api/books/{a}")
        # editing the shared store is admin-only, even for a member of the book
        call("PATCH", f"/api/books/{a}", {"title": "x"}, expect=(403,))
        call("POST", f"/api/books/{a}/metadata/search", {}, expect=(403,))
        call("POST", f"/api/books/{a}/refresh", expect=(403,))
        call("DELETE", f"/api/books/{a}/cover", expect=(403,))
        call("POST", "/api/me/library", {"bookIds": [b]}, expect=(409,))
        rm = call("DELETE", f"/api/me/library/books/{a}") or {}
        check(rm.get("removed") == 1 and rm.get("quota", {}).get("used") == 0, "remove from library")
    # a sample item already on the server: inStore, and "downloading" it adds it at once
    sr = call("GET", "/api/sources/sample/search?q=" + urllib.request.quote("桃花")) or {"items": []}
    hit = next((i for i in sr["items"] if i.get("inStore")), None)
    check(hit is not None and not hit.get("inLibrary"), "store item marked inStore for the new user")
    if hit:
        det = call("GET", f"/api/sources/sample/items/{hit['id']}") or {}
        t = call("POST", "/api/downloads", {"sourceId": "sample", "itemId": hit["id"], "variantId": det["variants"][0]["id"], "title": hit["title"]}) or {}
        check(t.get("status") == "done" and [s["label"] for s in t.get("steps", [])] == ["已在服务器，已加入书库"], f"store download is instant ({t.get('status')})")
        sr = call("GET", "/api/sources/sample/search?q=" + urllib.request.quote("桃花")) or {"items": []}
        check(any(i.get("inLibrary") for i in sr["items"]), "after it: inLibrary")
        check((call("GET", "/api/me") or {}).get("quota", {}).get("used") == 1, "quota counts the added work")
    TOKEN = ADMIN_TOKEN
    users = call("GET", "/api/admin/users") or []
    u = next((x for x in users if x.get("email") == email), None)
    check(u and u["invite"] and u["invite"]["code"] == code and "stats" in u, "admin sees the user with invite and stats")
    st = call("GET", "/api/admin/stats") or {}
    check(st.get("users", 0) >= 2 and len(st.get("daily", [])) == 30, "admin stats")
    invs = call("GET", "/api/admin/invites") or []
    check(any(i["code"] == code and i["status"] == "used" and i["users"] for i in invs), "invite used, lists its user")
    call("DELETE", f"/api/admin/invites/{inv[0]['id']}", expect=(409,))
    if u:
        call("PATCH", f"/api/admin/users/{u['id']}", {"quota": None})
        call("PATCH", f"/api/admin/users/{u['id']}", {"disabled": True})
        call("POST", "/api/auth/login", {"username": email, "password": "smoke-pass-1"}, auth=False, expect=(403,))
        call("DELETE", f"/api/admin/users/{u['id']}")
spare = call("POST", "/api/admin/invites", {"count": 1}) or [{}]
if spare[0].get("id"):
    call("PATCH", f"/api/admin/invites/{spare[0]['id']}", {"disabled": True})
    call("DELETE", f"/api/admin/invites/{spare[0]['id']}")

# ---- 8. system, OPDS, KOSync
section("system / opds / kosync")
call("GET", "/api/system")
basic = base64.b64encode(f"{args.user}:{args.password}".encode()).decode()
call("GET", "/opds", raw=True, auth=False, headers={"authorization": f"Basic {basic}"})
call("GET", "/opds", raw=True, auth=False, headers={"authorization": "Basic " + base64.b64encode(b"x:y").decode()}, expect=(401,))
call("GET", "/reader/reader.html", raw=True, auth=False)
call("GET", "/", raw=True, auth=False)
call("POST", "/api/auth/logout")

print(f"\n{OKS} checks passed, {len(FAILS)} failed")
for f in FAILS:
    print("  -", f)
sys.exit(1 if FAILS else 0)
