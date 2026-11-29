#!/usr/bin/env python3
"""vulndb 自检：验证数据可解析、版本区间判定正确、三级可见性字段完整。

用法:
  python data/vulndb/scripts/lookup_check.py 8.3.12
  python data/vulndb/scripts/lookup_check.py 8.3.40 php

退出码: 0 全部通过 / 1 有用例失败
"""
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REQUIRED = ("id", "title", "layer", "auth_required", "impact",
            "check_available", "destructive", "refs")


def parse_version(v: str):
    m = re.match(r"^(\d+)\.(\d+)\.(\d+)", v.strip())
    return tuple(int(x) for x in m.groups()) if m else None


def load_index():
    return json.loads((ROOT / "index.json").read_text(encoding="utf-8"))


def resolve(name: str):
    """产品名或别名 -> (product, data)"""
    idx = load_index()
    key = name.strip().lower()
    for product, meta in idx["products"].items():
        if key == product or key in [a.lower() for a in meta.get("aliases", [])]:
            return product, json.loads((ROOT / meta["file"]).read_text(encoding="utf-8"))
    return None, None


def lookup(name: str, version: str):
    product, data = resolve(name)
    if not data:
        return {"coverage_note": "product_not_indexed", "product": name}
    ver = parse_version(version)
    if not ver:
        return {"coverage_note": "unparsable_version", "product": product, "version": version}
    branch = f"{ver[0]}.{ver[1]}"
    matrix = data.get("version_matrix") or {}
    # 未被跟踪的分支（例如 PHP 8.1 / 8.0 / 7.4）必须显式报缺口。
    # 返回 version_unaffected 会把老版本静默豁免，是假阴性的来源。
    if branch not in matrix:
        return {
            "product": product,
            "version": version,
            "branch": branch,
            "coverage_note": "branch_not_indexed",
            "tracked_branches": data.get("tracked_branches") or sorted(matrix),
            "note": data.get("untracked_branches_note", ""),
        }
    hits = []
    for cve in data["cves"]:
        fixed = (cve.get("fixed_in") or {}).get(branch)
        if fixed is None:
            continue  # 该分支无修复线信息，跳过而不是误判
        if ver < parse_version(fixed):
            hits.append({
                "id": cve["id"],
                "impact": cve["impact"],
                "auth_required": cve["auth_required"],
                "check_available": cve["check_available"],
                "destructive": cve["destructive"],
                "fixed_in": fixed,
                "data_confidence": cve.get("data_confidence"),
            })
    return {
        "product": product,
        "version": version,
        "branch": branch,
        "coverage_note": "candidate" if hits else "version_unaffected",
        "matched": sorted(hits, key=lambda h: (h["auth_required"], h["destructive"])),
    }


def self_test():
    fails = []

    def check(desc, cond):
        print(("  PASS  " if cond else "  FAIL  ") + desc)
        if not cond:
            fails.append(desc)

    # 1. 数据结构完整性
    idx = load_index()
    for product, meta in idx["products"].items():
        data = json.loads((ROOT / meta["file"]).read_text(encoding="utf-8"))
        for cve in data["cves"]:
            missing = [k for k in REQUIRED if k not in cve]
            check(f"{cve.get('id')} 字段完整 {missing or ''}", not missing)
            check(f"{cve.get('id')} check_available 合法", cve.get("check_available") in ("template", "semi", "none"))

    # 2. 版本判定
    r = lookup("php", "8.3.12")
    check("8.3.12 受影响", r["coverage_note"] == "candidate")
    check("8.3.12 命中 129289", any(h["id"] == "CVE-2026-129289" for h in r["matched"]))

    r = lookup("php", "8.3.40")
    check("8.3.40 不受影响", r["coverage_note"] == "version_unaffected")

    r = lookup("php-fpm", "8.3.12")
    check("别名 php-fpm 可解析", r.get("product") == "php")

    r = lookup("php", "8.1.2")
    check("8.1 分支返回 branch_not_indexed（不得静默豁免）",
          r["coverage_note"] == "branch_not_indexed")

    # 3. 未入库产品必须显式返回，不能静默空
    r = lookup("weblogic", "12.2.1.4")
    check("未入库产品返回 product_not_indexed", r["coverage_note"] == "product_not_indexed")

    return fails


if __name__ == "__main__":
    if len(sys.argv) >= 3:
        print(json.dumps(lookup(sys.argv[2], sys.argv[1]), ensure_ascii=False, indent=2))
        sys.exit(0)
    print("vulndb 自检:")
    failed = self_test()
    print(f"\n结果: {'全部通过' if not failed else str(len(failed)) + ' 项失败'}")
    sys.exit(0 if not failed else 1)
