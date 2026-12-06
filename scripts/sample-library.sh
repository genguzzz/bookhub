#!/usr/bin/env bash
# Builds a small offline test library under data/sample (no downloads, ~1 MB):
#   data/sample/library-books/   ebook library root: EPUBs (Chinese + English, one with series metadata), a PDF
#   data/sample/library-comics/  comic library root: a 2-volume CBZ series with ComicInfo.xml
#   data/sample/books/           files offered by the `sample` source (search → download → import tests)
#   data/sample/comics/          a comic with chapters of page images for the `sample` source
# Texts are public domain (Tao Yuanming, Lu Xun 1918, Li Bai, Lewis Carroll 1865). Re-running replaces data/sample.
# Usage: scripts/sample-library.sh [data-dir]   (default: ./data next to the repo root)
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DATA="${1:-$ROOT/data}"
OUT="$DATA/sample"
rm -rf "$OUT"
mkdir -p "$OUT"
python3 -I - "$OUT" <<'PY'
import os, sys, struct, zlib, zipfile, uuid, datetime

out = sys.argv[1]

# ---------- images (pure Python PNG) ----------
def png(w, h, rows):
    raw = b"".join(b"\x00" + r for r in rows)
    def chunk(t, d):
        c = t + d
        return struct.pack(">I", len(d)) + c + struct.pack(">I", zlib.crc32(c) & 0xFFFFFFFF)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")

def page_image(w, h, hue, n, label_bars=True):
    """A comic-like page: tinted background, panel borders, n bars marking the page number."""
    bg = bytes(hue)
    ink = bytes((30, 30, 40))
    rows = []
    panel_h = h // 3
    for y in range(h):
        in_border = y % panel_h < 6 or y > h - 7
        if in_border:
            rows.append(ink * w)
            continue
        row = bytearray(bg * w)
        row[0:18] = ink * 6
        row[-18:] = ink * 6
        # page number as n vertical bars in the first panel
        if label_bars and 40 < y < panel_h - 40:
            for i in range(n):
                x0 = 40 + i * 36
                row[x0 * 3:(x0 + 20) * 3] = ink * 20
        # a "speech bubble" in the middle panel
        if panel_h + 60 < y < panel_h + 160:
            row[(w // 3) * 3:(2 * w // 3) * 3] = b"\xff\xff\xff" * (2 * w // 3 - w // 3)
        rows.append(bytes(row))
    return png(w, h, rows)

def cover_image(hue):
    return page_image(400, 600, hue, 0, label_bars=False)

# ---------- EPUB ----------
def epub(path, title, author, lang, chapters, series=None, series_index=None, cover_hue=(200, 170, 120), description=""):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    uid = "urn:uuid:" + str(uuid.uuid5(uuid.NAMESPACE_URL, title))
    with zipfile.ZipFile(path, "w") as z:
        z.writestr(zipfile.ZipInfo("mimetype"), "application/epub+zip", compress_type=zipfile.ZIP_STORED)
        z.writestr("META-INF/container.xml", '<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
        z.writestr("OEBPS/cover.png", cover_image(cover_hue))
        manifest = ['<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>',
                    '<item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/>',
                    '<item id="css" href="style.css" media-type="text/css"/>']
        spine, nav = [], []
        for i, (ctitle, paras) in enumerate(chapters, 1):
            body = "".join(f"<p>{p}</p>" for p in paras)
            z.writestr(f"OEBPS/c{i}.xhtml", f'<?xml version="1.0" encoding="utf-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xml:lang="{lang}"><head><title>{ctitle}</title><link rel="stylesheet" href="style.css"/></head><body><h2>{ctitle}</h2>{body}</body></html>')
            manifest.append(f'<item id="c{i}" href="c{i}.xhtml" media-type="application/xhtml+xml"/>')
            spine.append(f'<itemref idref="c{i}"/>')
            nav.append(f'<li><a href="c{i}.xhtml">{ctitle}</a></li>')
        z.writestr("OEBPS/style.css", "p{text-indent:2em;margin:0 0 .6em}h2{text-align:center}")
        z.writestr("OEBPS/nav.xhtml", f'<?xml version="1.0" encoding="utf-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>目录</title></head><body><nav epub:type="toc"><h1>目录</h1><ol>{"".join(nav)}</ol></nav></body></html>')
        meta_series = ""
        if series:
            meta_series = f'<meta name="calibre:series" content="{series}"/><meta name="calibre:series_index" content="{series_index}"/><meta property="belongs-to-collection" id="s">{series}</meta><meta refines="#s" property="group-position">{series_index}</meta>'
        now = datetime.datetime(2026, 1, 1).strftime("%Y-%m-%dT%H:%M:%SZ")
        z.writestr("OEBPS/content.opf", f'''<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="uid">{uid}</dc:identifier><dc:title>{title}</dc:title><dc:creator>{author}</dc:creator>
<dc:language>{lang}</dc:language><dc:publisher>书库样例</dc:publisher><dc:description>{description}</dc:description>
<dc:subject>样例</dc:subject><meta property="dcterms:modified">{now}</meta><meta name="cover" content="cover"/>{meta_series}
</metadata>
<manifest>{"".join(manifest)}</manifest>
<spine>{"".join(spine)}</spine>
</package>''')

TAOHUA = [
    "晋太元中，武陵人捕鱼为业。缘溪行，忘路之远近。忽逢桃花林，夹岸数百步，中无杂树，芳草鲜美，落英缤纷。渔人甚异之，复前行，欲穷其林。",
    "林尽水源，便得一山，山有小口，仿佛若有光。便舍船，从口入。初极狭，才通人。复行数十步，豁然开朗。土地平旷，屋舍俨然，有良田、美池、桑竹之属。阡陌交通，鸡犬相闻。其中往来种作，男女衣着，悉如外人。黄发垂髫，并怡然自乐。",
    "见渔人，乃大惊，问所从来。具答之。便要还家，设酒杀鸡作食。村中闻有此人，咸来问讯。自云先世避秦时乱，率妻子邑人来此绝境，不复出焉，遂与外人间隔。问今是何世，乃不知有汉，无论魏晋。",
    "此人一一为具言所闻，皆叹惋。余人各复延至其家，皆出酒食。停数日，辞去。此中人语云：“不足为外人道也。”",
    "既出，得其船，便扶向路，处处志之。及郡下，诣太守，说如此。太守即遣人随其往，寻向所志，遂迷，不复得路。南阳刘子骥，高尚士也，闻之，欣然规往。未果，寻病终。后遂无问津者。",
]
KUANGREN = [
    "今天晚上，很好的月光。我不见他，已是三十多年；今天见了，精神分外爽快。才知道以前的三十多年，全是发昏；然而须十分小心。不然，那赵家的狗，何以看我两眼呢？我怕得有理。",
    "今天全没月光，我知道不妙。早上小心出门，赵贵翁的眼色便怪：似乎怕我，似乎想害我。还有七八个人，交头接耳的议论我，又怕我看见。一路上的人，都是如此。",
    "凡事总须研究，才会明白。古来时常吃人，我也还记得，可是不甚清楚。我翻开历史一查，这历史没有年代，歪歪斜斜的每叶上都写着“仁义道德”几个字。我横竖睡不着，仔细看了半夜，才从字缝里看出字来，满本都写着两个字是“吃人”！",
    "没有吃过人的孩子，或者还有？救救孩子……",
]
LIBAI = [
    ("静夜思", ["床前明月光，疑是地上霜。", "举头望明月，低头思故乡。"]),
    ("早发白帝城", ["朝辞白帝彩云间，千里江陵一日还。", "两岸猿声啼不住，轻舟已过万重山。"]),
    ("望庐山瀑布", ["日照香炉生紫烟，遥看瀑布挂前川。", "飞流直下三千尺，疑是银河落九天。"]),
    ("赠汪伦", ["李白乘舟将欲行，忽闻岸上踏歌声。", "桃花潭水深千尺，不及汪伦送我情。"]),
]
ALICE = [
    ("Down the Rabbit-Hole", [
        "Alice was beginning to get very tired of sitting by her sister on the bank, and of having nothing to do: once or twice she had peeped into the book her sister was reading, but it had no pictures or conversations in it, “and what is the use of a book,” thought Alice “without pictures or conversations?”",
        "So she was considering in her own mind (as well as she could, for the hot day made her feel very sleepy and stupid), whether the pleasure of making a daisy-chain would be worth the trouble of getting up and picking the daisies, when suddenly a White Rabbit with pink eyes ran close by her.",
        "There was nothing so very remarkable in that; nor did Alice think it so very much out of the way to hear the Rabbit say to itself, “Oh dear! Oh dear! I shall be late!”",
    ] * 6),
    ("The Pool of Tears", [
        "“Curiouser and curiouser!” cried Alice (she was so much surprised, that for the moment she quite forgot how to speak good English); “now I’m opening out like the largest telescope that ever was! Good-bye, feet!”",
        "Poor Alice! It was as much as she could do, lying down on one side, to look through into the garden with one eye; but to get through was more hopeless than ever: she sat down and began to cry again.",
    ] * 8),
]

lib = os.path.join(out, "library-books")
epub(os.path.join(lib, "鲁迅", "狂人日记.epub"), "狂人日记", "鲁迅", "zh",
     [(f"第{n}节", KUANGREN[i:i + 2] * 6) for n, i in zip("一二三", (0, 1, 2))], description="鲁迅 1918 年发表的白话短篇小说（节选）。", cover_hue=(225, 205, 170))
epub(os.path.join(lib, "李白", "李白诗选 第一卷.epub"), "李白诗选 第一卷", "李白", "zh",
     LIBAI[:2], series="李白诗选", series_index=1, cover_hue=(170, 200, 220))
epub(os.path.join(lib, "李白", "李白诗选 第二卷.epub"), "李白诗选 第二卷", "李白", "zh",
     LIBAI[2:], series="李白诗选", series_index=2, cover_hue=(150, 185, 215))
epub(os.path.join(lib, "Lewis Carroll", "Alice's Adventures in Wonderland.epub"), "Alice's Adventures in Wonderland", "Lewis Carroll", "en",
     ALICE, description="Chapters I–II (excerpt).", cover_hue=(210, 180, 200))

# ---------- PDF (3 pages, Helvetica) ----------
def pdf(path, title, pages):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    objs = []
    def add(s):
        objs.append(s)
        return len(objs)
    font = add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
    pages_id = len(objs) + 1 + 2 * len(pages) + 1  # placeholder, fixed below
    kids = []
    content_ids = []
    for i, lines in enumerate(pages):
        text = "BT /F1 14 Tf 72 760 Td 18 TL " + " ".join(f"({l.replace('(', '[').replace(')', ']')}) '" for l in lines) + " ET"
        content_ids.append(add(f"<< /Length {len(text)} >>\nstream\n{text}\nendstream"))
    pages_id = len(objs) + len(pages) + 1
    for cid in content_ids:
        kids.append(add(f"<< /Type /Page /Parent {pages_id} 0 R /MediaBox [0 0 612 792] /Contents {cid} 0 R /Resources << /Font << /F1 {font} 0 R >> >> >>"))
    assert add(f"<< /Type /Pages /Kids [{' '.join(f'{k} 0 R' for k in kids)}] /Count {len(kids)} >>") == pages_id
    catalog = add(f"<< /Type /Catalog /Pages {pages_id} 0 R >>")
    info = add(f"<< /Title ({title}) /Author (Lewis Carroll) >>")
    body = b"%PDF-1.4\n"
    offsets = []
    for i, o in enumerate(objs, 1):
        offsets.append(len(body))
        body += f"{i} 0 obj\n{o}\nendobj\n".encode("latin-1")
    xref = len(body)
    body += f"xref\n0 {len(objs) + 1}\n0000000000 65535 f \n".encode()
    for off in offsets:
        body += f"{off:010d} 00000 n \n".encode()
    body += f"trailer\n<< /Size {len(objs) + 1} /Root {catalog} 0 R /Info {info} 0 R >>\nstartxref\n{xref}\n%%EOF\n".encode()
    open(path, "wb").write(body)

def wrap(text, n=80):
    words, line, out_ = text.split(), "", []
    for w in words:
        if len(line) + len(w) + 1 > n:
            out_.append(line)
            line = w
        else:
            line = (line + " " + w).strip()
    out_.append(line)
    return out_

alice_lines = [l for p in ALICE[0][1][:3] for l in wrap(p.replace("“", '"').replace("”", '"').replace("’", "'"))]
pdf(os.path.join(lib, "Lewis Carroll", "Alice (PDF sample).pdf"), "Alice (PDF sample)",
    [["Chapter I. Down the Rabbit-Hole", ""] + alice_lines, ["Page two", ""] + alice_lines[::-1], ["Page three", "", "The end of the sample."]])

# ---------- CBZ comics ----------
def comicinfo(series, number, title, pages, writer="书库样例", lang="zh", manga="No"):
    return f'''<?xml version="1.0" encoding="utf-8"?>
<ComicInfo xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">
  <Title>{title}</Title><Series>{series}</Series><Number>{number}</Number><Writer>{writer}</Writer>
  <LanguageISO>{lang}</LanguageISO><PageCount>{pages}</PageCount><Manga>{manga}</Manga><Summary>生成的测试漫画。</Summary>
</ComicInfo>'''

def cbz(path, series, number, title, npages, hue):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with zipfile.ZipFile(path, "w", zipfile.ZIP_STORED) as z:
        z.writestr("ComicInfo.xml", comicinfo(series, number, title, npages))
        for p in range(1, npages + 1):
            shade = tuple(max(0, c - p * 6) for c in hue)
            z.writestr(f"{p:03d}.png", page_image(600, 900, shade, p))

clib = os.path.join(out, "library-comics", "示例漫画")
cbz(os.path.join(clib, "示例漫画 - 1.cbz"), "示例漫画", 1, "第一卷", 6, (235, 220, 190))
cbz(os.path.join(clib, "示例漫画 - 2.cbz"), "示例漫画", 2, "第二卷", 5, (200, 225, 235))
# a wide double-page spread for double-page mode tests
with zipfile.ZipFile(os.path.join(clib, "示例漫画 - 3.cbz"), "w", zipfile.ZIP_STORED) as z:
    z.writestr("ComicInfo.xml", comicinfo("示例漫画", 3, "第三卷（含跨页）", 3, manga="YesAndRightToLeft"))
    z.writestr("001.png", page_image(600, 900, (230, 200, 200), 1))
    z.writestr("002.png", page_image(1200, 900, (200, 230, 200), 2))
    z.writestr("003.png", page_image(600, 900, (200, 200, 230), 3))

# ---------- files offered by the `sample` source ----------
src = os.path.join(out, "books")
epub(os.path.join(src, "桃花源记.epub"), "桃花源记", "陶渊明", "zh", [("桃花源记", TAOHUA)], description="东晋陶渊明的散文。", cover_hue=(240, 190, 190))
pdf(os.path.join(src, "Alice excerpt.pdf"), "Alice excerpt", [["Alice excerpt", ""] + alice_lines])
open(os.path.join(src, "not-a-book.epub"), "w").write("<html><body>今日下载次数已用完</body></html>")  # verify-step failure test

comic_src = os.path.join(out, "comics", "星海漫游")
for ch in (1, 2, 3):
    d = os.path.join(comic_src, f"第{ch}话")
    os.makedirs(d, exist_ok=True)
    for p in range(1, 5):
        open(os.path.join(d, f"{p:03d}.png"), "wb").write(page_image(600, 900, (180 + ch * 15, 200, 230 - ch * 10), p))

for dp, _, fs in os.walk(out):
    for f in sorted(fs):
        fp = os.path.join(dp, f)
        print(f"{os.path.getsize(fp):>8}  {os.path.relpath(fp, out)}")
PY
echo "sample library: $OUT"
