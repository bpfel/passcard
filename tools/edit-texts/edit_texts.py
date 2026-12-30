#!/usr/bin/env python3
"""Proofread all texts of one language in the browser, next to another language.

    python3 tools/edit-texts/edit_texts.py CONTENT_DIR            # http://localhost:8086
    python3 tools/edit-texts/edit_texts.py CONTENT_DIR --show     # list the corrections
    python3 tools/edit-texts/edit_texts.py CONTENT_DIR --write    # put them into the files

Needs Python 3.9 or newer, nothing else. README.md here says what it finds.
"""
import argparse
import hashlib
import json
import os
import re
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HERE = Path(__file__).resolve().parent
ENGINE = HERE.parents[1] / "internal" / "web"
JS = r'"(?:[^"\\\n]|\\.)*"|`(?:[^`\\]|\\.)*`'
YAML = r'"(?:[^"\\\n]|\\.)*"|\'(?:[^\'\n]|\'\')*\'|[^"\',{}\[\]\n][^,{}\n]*?'


# ---- reading and writing one literal, per kind of file

def raw_read(s): return s
def raw_write(old, new): return new


def js_read(s): return re.sub(r"\\(.)", lambda m: "\n" if m[1] == "n" else m[1], s[1:-1])


def js_write(old, new):
    q = old[0]
    return q + new.replace("\\", "\\\\").replace(q, "\\" + q).replace("\n", "\\n") + q


def go_read(s): return json.loads(s)
def go_write(old, new): return json.dumps(new, ensure_ascii=False)


def yaml_read(s):
    if s.startswith('"'):
        return json.loads(s)
    return s[1:-1].replace("''", "'") if s.startswith("'") else s


def yaml_write(old, new):
    plain = not re.search(r"""[:#{}\[\],&*!|>'"%@`]|^[-?\s]|\s$|^$""", new)
    return new if plain and old[0] not in "\"'" else json.dumps(new, ensure_ascii=False)


def html_attr_write(old, new): return new.replace('"', "&quot;")


def txt_read(s): return re.sub(r"\n[ \t]+", " ", s)


# ---- finding texts: each finder yields (start, end, other, text, write, group, what)

def in_yaml(t, lang, other):
    found = []
    for m in re.finditer(r"\{((?: *[a-z]{2}: (?:%s) *,?)+)\}" % YAML, t):
        pair = {k[1]: k for k in re.finditer(r"([a-z]{2}): (%s)(?= *(?:,|$))" % YAML, m[1])}
        if lang in pair and other in pair:
            a, b = pair[lang].span(2)
            found.append((m.start(1) + a, m.start(1) + b, pair[other][2], m.start()))
    block = r"^([ \t]*(?:- )?)(%s): (\S.*)\n([ \t]*)(%s): (\S.*)$" % (("%s|%s" % (lang, other),) * 2)
    for m in re.finditer(block, t, re.M):
        if m[2] != m[5] and m[3][0] not in "|>{" and m[6][0] not in "|>{":
            mine, twin = (3, 6) if m[2] == lang else (6, 3)
            found.append((*m.span(mine), m[twin], m.start()))
    for a, b, twin, at in sorted(found):
        top = re.findall(r"^(\w+):", t[:at + 1], re.M)
        name = re.search(r"(\w+): *$", t[t.rfind("\n", 0, at) + 1:at])
        above = re.findall(r"(\w+):[ \t]*(?:#.*)?\n", t[:at])
        yield a, b, yaml_read(twin), yaml_read(t[a:b]), yaml_write, top[-1] if top else "", name[1] if name else above[-1] if above else ""


def in_js(t, lang, other):
    """t("English", "Deutsch"): a helper that picks one of two languages, the second is not English."""
    mine, twin = (2, 1) if lang != "en" else (1, 2)
    for m in re.finditer(r"\bt\(\s*(%s),\s*(%s)\s*\)" % (JS, JS), t):
        line = t[t.rfind("\n", 0, m.start()) + 1:m.start()]
        part = re.findall(r"^(?:export )?(?:const|let|var|function) (\w+)", t[:m.start()], re.M)
        near = re.findall(r'^ {2}(?:"([\w-]+)"|(\w+)): |\bid: "([\w-]+)"', t[:m.start()], re.M)
        field = re.findall(r"(\w+): (?=\S*$)", line)
        what = " · ".join(dict.fromkeys(x for x in ("".join(near[-1]) if near else "", field[-1] if field else "") if x))
        yield *m.span(mine), js_read(m[twin]), js_read(m[mine]), js_write, part[-1] if part else "", what


def in_html(t, lang, other):
    """<x lang="en">…</x><x lang="de">…</x>, one right after the other."""
    for m in re.finditer(r'<(\w+)([^>]*) lang="([a-z]{2})"([^>]*)>([^<]+)</\1>\s*<(\w+)([^>]*) lang="([a-z]{2})"([^>]*)>([^<]+)</\6>', t):
        if {m[3], m[8]} == {lang, other}:
            mine, twin = (5, 10) if m[3] == lang else (10, 5)
            yield *m.span(mine), m[twin], m[mine], raw_write, "", m[1]


def in_txt(t, lang, other):
    """key.en = … and key.de = …; a line that starts with a space goes on."""
    texts = {(m[1], m[2]): m for m in re.finditer(r"^([\w.-]+)\.([a-z]{2}) = (.*(?:\n[ \t]+\S.*)*)", t, re.M)}
    section = [(m.start(), m[1]) for m in re.finditer(r"^\[(.+)\]", t, re.M)]
    seen = {}
    for m in re.finditer(r"^([\w.-]+)\.([a-z]{2}) = (.*(?:\n[ \t]+\S.*)*)", t, re.M):
        name = ([n for at, n in section if at < m.start()] or [""])[-1]
        seen[name, m[1], m[2]] = m
    for (name, key, code), m in seen.items():
        twin = seen.get((name, key, other))
        if code == lang and twin:
            yield *m.span(3), txt_read(twin[3]), txt_read(m[3]), raw_write, name, key


def in_i18n(t, lang, other):
    """The engine's own words, internal/web/i18n.go."""
    parts = {m[1]: m.start() for m in re.finditer(r'^\t"([a-z]{2})": \{', t, re.M)}
    if lang not in parts or other not in parts:
        return
    entry = re.compile(r'"(\w+)": +("(?:[^"\\\n]|\\.)*")')

    def of(code): return entry.finditer(t, parts[code], t.index("\n\t},", parts[code]))
    twin = {m[1]: go_read(m[2]) for m in of(other)}
    for m in of(lang):
        yield *m.span(2), twin.get(m[1], ""), go_read(m[2]), go_write, "", m[1]


FINDERS = {".yaml": in_yaml, ".yml": in_yaml, ".js": in_js, ".html": in_html, ".txt": in_txt}


class Texts:
    def __init__(self, content, lang, other, engine=False):
        self.content, self.lang, self.other = Path(content).resolve(), lang, other
        self.engine = ENGINE / "i18n.go" if engine else None

    def files(self):
        for p in sorted(self.content.rglob("*"), key=lambda p: (len(p.relative_to(self.content).parts), str(p))):
            hidden = any(x.startswith(".") for x in p.relative_to(self.content).parts)
            if p.is_file() and not p.is_symlink() and p.suffix in FINDERS and not hidden and ".min." not in p.name:
                yield p, str(p.relative_to(self.content)), FINDERS[p.suffix]
        if self.engine:
            yield self.engine, "engine: i18n.go", in_i18n

    def scan(self):
        for path, name, finder in self.files():
            with open(path, encoding="utf-8", newline="") as f:
                t = f.read()
            for a, b, twin, text, write, group, what in finder(t, self.lang, self.other):
                if re.search(r"[^\W\d_]{2}", text) and not re.fullmatch(r"[\w./-]+\.\w{2,5}", text):  # no file names
                    key = hashlib.sha1("\0".join((name, twin, text)).encode()).hexdigest()[:12]
                    yield dict(id=key, path=path, a=a, b=b, old=t[a:b], write=write, file=name,
                               other=twin, text=text, group=name + (" · " + group if group else ""), what=what)

    def items(self):
        """What the page shows. The same pair of texts in one file appears once."""
        out = {}
        for x in self.scan():
            if x["id"] in out:
                out[x["id"]]["n"] += 1
            else:
                out[x["id"]] = {k: x[k] for k in ("id", "file", "other", "text", "group", "what")} | {"n": 1}
        return list(out.values())

    def write(self, changes):
        """changes: {id: new text}. Returns the ids whose text is no longer there."""
        todo, left = {}, set(changes)
        for x in self.scan():
            if x["id"] in changes:
                todo.setdefault(x["path"], []).append((x["a"], x["b"], x["write"](x["old"], changes[x["id"]])))
                left.discard(x["id"])
        for path, parts in todo.items():
            with open(path, encoding="utf-8", newline="") as f:
                t = f.read()
            for a, b, new in sorted(parts, reverse=True):
                t = t[:a] + new + t[b:]
            with open(path, "w", encoding="utf-8", newline="") as f:
                f.write(t)
        return left


class Corrections:
    def __init__(self, path):
        self.path, self.lock = Path(path), threading.Lock()

    def load(self):
        return json.loads(self.path.read_text("utf-8")) if self.path.exists() else {}

    def save(self, x):
        with self.lock:
            all_ = self.load()
            all_[x["id"]] = {k: x.get(k) for k in ("new", "note", "read", "other", "text", "group", "what")}
            tmp = self.path.with_name(self.path.name + ".tmp")
            tmp.write_text(json.dumps(all_, ensure_ascii=False, indent=1), "utf-8")
            os.replace(tmp, self.path)


def serve(texts, corrections, port):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *a): pass

        def out(self, body, kind="application/json", code=200):
            self.send_response(code)
            for k, v in {"Content-Type": kind, "Cache-Control": "no-store", "Content-Length": str(len(body))}.items():
                self.send_header(k, v)
            self.end_headers()
            self.wfile.write(body)

        def local(self):       # no other website may read or write through the browser
            return self.headers.get("Host") in ("localhost:%d" % port, "127.0.0.1:%d" % port)

        def do_GET(self):
            if not self.local():
                self.out(b"{}", code=403)
            elif self.path == "/":
                self.out((HERE / "index.html").read_bytes(), "text/html; charset=utf-8")
            elif self.path == "/data":
                self.out(json.dumps(dict(items=texts.items(), saved=corrections.load(), lang=texts.lang, other=texts.other)).encode())
            else:
                self.out(b"{}", code=404)

        def do_POST(self):
            size = int(self.headers.get("Content-Length") or 0)
            if not self.local() or self.path != "/save" or self.headers.get("Content-Type") != "application/json" or size > 1 << 20:
                return self.out(b"{}", code=403)
            corrections.save(json.loads(self.rfile.read(size)))
            self.out(b"{}")

    print("Open http://localhost:%d (Ctrl+C stops). Corrections: %s" % (port, corrections.path))
    try:
        ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
    except KeyboardInterrupt:
        pass


def main():
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    p.add_argument("content", help="the content directory, with profile.yaml")
    p.add_argument("--lang", default="de", help="the language to edit (default: de)")
    p.add_argument("--other", default="en", help="the language shown beside it (default: en)")
    p.add_argument("--engine", action="store_true", help="also passcard's own words (internal/web/i18n.go)")
    p.add_argument("--file", help="where corrections are kept (default: corrections.json beside the content directory)")
    p.add_argument("--port", type=int, default=8086)
    p.add_argument("--show", action="store_true", help="list the corrections and notes")
    p.add_argument("--write", action="store_true", help="put the corrections into the files")
    a = p.parse_args()
    if not (Path(a.content) / "profile.yaml").exists():
        p.error("no profile.yaml in " + a.content)
    texts = Texts(a.content, a.lang, a.other, a.engine)
    c = Corrections(a.file or texts.content.parent / "corrections.json")
    if not (a.show or a.write):
        return serve(texts, c, a.port)
    saved = c.load()
    changes = {k: v["new"] for k, v in saved.items() if v["new"] != v["text"]}
    for k, v in saved.items():
        if k in changes or v["note"]:
            print("[%s · %s]\n  %s   %s\n  WAS  %s" % (v["group"], v["what"], a.other.upper(), v["other"], v["text"]))
            if k in changes:
                print("  NOW  " + v["new"])
            if v["note"]:
                print("  NOTE " + v["note"])
    if a.write and saved:
        left = texts.write(changes)
        for k in left:
            print("NOT FOUND, not written: " + saved[k]["text"])
        done = c.path.with_name(c.path.stem + time.strftime("-%Y%m%d-%H%M%S.json"))
        os.replace(c.path, done)
        print("%d written, %d not found. The corrections are now in %s" % (len(changes) - len(left), len(left), done))
        return 1 if left else 0
    print("%d corrections" % len(changes))


if __name__ == "__main__":
    sys.exit(main())
