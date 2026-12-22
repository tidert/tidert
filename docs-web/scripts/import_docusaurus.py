import os
import re
import sys

SRC = os.path.abspath(sys.argv[1])
DST = os.path.abspath(sys.argv[2])
ONLY = set(sys.argv[3:])
TABS = {"gateway", "api", "reference"}
CALLOUT = {"note": "info", "info": "info", "tip": "idea", "warning": "warn", "caution": "warn", "danger": "error"}
KEEP = ("title", "description", "sidebar_label")


def front(text):
    if not text.startswith("---\n"):
        return {}, text
    end = text.index("\n---\n", 4)
    meta = {}
    for line in text[4:end].splitlines():
        m = re.match(r"^([A-Za-z_]+):\s*(.*)$", line)
        if m:
            meta[m.group(1)] = m.group(2).strip()
    return meta, text[end + 5:]


def target(rel, meta):
    d, name = os.path.split(rel)
    stem = re.sub(r"^\d+[-_.]", "", os.path.splitext(name)[0])
    slug = meta.get("slug", "").strip("\"'")
    if slug == "/" or (slug.endswith("/") and slug.strip("/") == d) or stem in ("index", "README"):
        stem = "index"
    else:
        stem = meta.get("id", stem).strip("\"'")
    top = d.split("/")[0] if d else ""
    base = d if top in TABS else os.path.join("(runtime)", d)
    return os.path.normpath(os.path.join(base, stem + ".mdx"))


def admonitions(body):
    out, stack = [], []
    for line in body.split("\n"):
        m = re.match(r"^:::([a-z]+)\s*(.*)$", line)
        if m and m.group(1) in CALLOUT:
            title = m.group(2).strip()
            attr = f' title="{title}"' if title else ""
            out.append(f'<Callout type="{CALLOUT[m.group(1)]}"{attr}>')
            out.append("")
            stack.append(1)
        elif line.strip() == ":::" and stack:
            stack.pop()
            out.append("")
            out.append("</Callout>")
        else:
            out.append(line)
    return "\n".join(out)


def lead(body, meta):
    body = body.lstrip("\n")
    body = re.sub(r"^# [^\n]*\n+", "", body, count=1)
    if "description" in meta:
        return body, meta
    para, _, rest = body.partition("\n\n")
    flat = " ".join(para.split())
    if flat and len(flat) <= 300 and not re.match(r"^[`|!<>#\-*\d\[]", flat):
        meta["description"] = flat
        return rest.lstrip("\n"), meta
    return body, meta


def yaml(v):
    v = v.strip()
    if v[:1] in "\"'":
        return v
    return '"' + v.replace("\\", "\\\\").replace('"', '\\"') + '"'


files = {}
for root, _, names in os.walk(SRC):
    for n in names:
        if n.endswith((".md", ".mdx")):
            rel = os.path.relpath(os.path.join(root, n), SRC)
            meta, _ = front(open(os.path.join(root, n)).read())
            files[rel] = target(rel, meta)

for rel, out in files.items():
    if ONLY and rel not in ONLY:
        continue
    meta, body = front(open(os.path.join(SRC, rel)).read())
    body, meta = lead(body, meta)
    body = admonitions(body)

    def link(m):
        href = m.group(2)
        path, _, anchor = href.partition("#")
        if re.match(r"^[a-z]+:|^/", path) or not path.endswith((".md", ".mdx")):
            return m.group(0)
        src = os.path.normpath(os.path.join(os.path.dirname(rel), path))
        if src not in files:
            return m.group(0)
        new = os.path.relpath(files[src], os.path.dirname(out))
        if not new.startswith("."):
            new = "./" + new
        return f"{m.group(1)}({new}{'#' + anchor if anchor else ''})"

    body = re.sub(r"(\[[^\]]*\])\(([^)\s]+)\)", link, body)
    head = "\n".join(f"{k}: {yaml(meta[k])}" for k in KEEP if k in meta)
    dest = os.path.join(DST, out)
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    open(dest, "w").write(f"---\n{head}\n---\n\n{body.rstrip()}\n")
    print(rel, "->", out)
