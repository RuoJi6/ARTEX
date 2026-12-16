#!/usr/bin/env python3
"""
extract_route_map.py <JSDIR> <OUTDIR>

Scan downloaded JS chunks for routeMap / routeLink style objects:
  KEY:{name:"...",link:"/path"}

Writes route_map.json — used by build_perm_tree.py to resolve alias refs.
"""
import re, json, os, sys


def safe_child_path(base_dir, name):
    if not name or '\x00' in name or os.path.sep in name or (os.path.altsep and os.path.altsep in name) or name in ('.', '..'):
        raise ValueError(f"unsafe path segment: {name!r}")
    base_real = os.path.realpath(base_dir)
    target = os.path.realpath(os.path.join(base_real, name))
    if os.path.commonpath([base_real, target]) != base_real:
        raise ValueError(f"path escapes {base_real}: {name!r}")
    return target


def main():
    if len(sys.argv) < 3:
        print("usage: extract_route_map.py <JSDIR> <OUTDIR>")
        sys.exit(1)
    jsdir = os.path.realpath(sys.argv[1])
    outdir = os.path.realpath(sys.argv[2])
    os.makedirs(outdir, exist_ok=True)

    best = {}
    best_file = None
    pat = re.compile(r'([A-Z_][A-Z0-9_]*):\{name:"([^"]*)",link:"([^"]+)"')

    for name in os.listdir(jsdir):
        if not name.endswith('.js'):
            continue
        try:
            fp = safe_child_path(jsdir, name)
        except ValueError:
            continue
        if not os.path.isfile(fp):
            continue
        try:
            with open(fp, encoding='utf-8', errors='ignore') as fh:
                txt = fh.read()
        except Exception:
            continue
        hits = pat.findall(txt)
        if len(hits) > len(best):
            best = {k: {'name': n, 'link': l} for k, n, l in hits}
            best_file = fp

    if not best:
        print('[!] no routeMap pattern found — widen regex or grep manually')
        sys.exit(1)

    out = safe_child_path(outdir, 'route_map.json')
    with open(out, 'w', encoding='utf-8') as fh:
        json.dump(best, fh, ensure_ascii=False, indent=2)
    print(f'[+] {len(best)} routes from {os.path.basename(best_file)} -> {out}')

if __name__ == '__main__':
    main()
