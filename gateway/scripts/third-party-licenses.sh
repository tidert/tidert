#!/usr/bin/env bash
# Writes the licence of every Go module linked into the given commands, for the archives and images that ship them.
# usage: third-party-licenses.sh <output file> <module dir>:<package>[:<tags>]...
set -euo pipefail
shopt -s nocaseglob

[ $# -ge 2 ] || { echo "usage: $0 <output file> <module dir>:<package>[:<tags>]..." >&2; exit 2; }
out=$1
shift

list=""
for target in "$@"; do
  IFS=: read -r dir pkg tags <<<"$target"
  found=$(go list -C "$dir" -deps -tags "${tags:-}" \
    -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "$pkg")
  list="$list$found"$'\n'
done
list=$(sort -u <<<"$list")

missing=""
{
  echo "Go modules linked into this distribution, each under its own licence."
  echo "Go standard library: https://go.dev/LICENSE"
  while read -r path version dir; do
    case "$path" in ""|github.com/tidert/tidert/*) continue ;; esac
    printf '\n================================================================\n%s %s\n' "$path" "$version"
    licence=""
    for f in "$dir"/license* "$dir"/licence* "$dir"/copying* "$dir"/unlicense* "$dir"/notice*; do
      [ -f "$f" ] || continue
      case "$(basename "$f")" in [Nn][Oo][Tt][Ii][Cc][Ee]*) ;; *) licence=1 ;; esac
      printf -- '----------------------------------------------------------------\n'
      cat "$f"
      echo
    done
    [ -n "$licence" ] || missing="$missing $path"
  done <<<"$list"

  if [ -n "${CARGO_MANIFEST:-}" ] && [ -f "${CARGO_MANIFEST}" ] && command -v cargo >/dev/null 2>&1 && command -v python3 >/dev/null 2>&1; then
    printf '\n================================================================\nRust crates linked into tide (%s)\n' "${CARGO_MANIFEST}"
    cargo metadata --manifest-path "${CARGO_MANIFEST}" --format-version 1 | python3 -c '
import glob, json, os, sys
meta = json.load(sys.stdin)
root_ids = set(meta.get("workspace_members", []))
pkgs = sorted(meta.get("packages", []), key=lambda p: (p["name"], p["version"]))
for p in pkgs:
    if p["id"] in root_ids or p.get("source") is None:
        continue
    d = os.path.dirname(p["manifest_path"])
    name, ver = p["name"], p["version"]
    print(f"\n================================================================\n{name} {ver}")
    files = []
    for pat in ("LICENSE*", "LICENCE*", "COPYING*", "UNLICENSE*", "NOTICE*", "license*", "licence*", "copying*"):
        files.extend(sorted(glob.glob(os.path.join(d, pat))))
    seen = set()
    wrote = False
    for f in files:
        real = os.path.realpath(f)
        if real in seen or not os.path.isfile(f):
            continue
        seen.add(real)
        print("----------------------------------------------------------------")
        with open(f, "r", encoding="utf-8", errors="replace") as fh:
            print(fh.read().rstrip())
        wrote = True
    lic = p.get("license")
    if not wrote and lic:
        print("----------------------------------------------------------------")
        print(f"SPDX-License-Identifier: {lic}")
'
  fi
} >"$out"

if [ -n "$missing" ]; then
  echo "third-party-licenses: no licence file in:$missing" >&2
  exit 1
fi
