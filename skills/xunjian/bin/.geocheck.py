#!/usr/bin/env python3
"""Quick red-line GeoIP check: exit 1 if CN/HK/MO"""
import sys, json, urllib.request
ip_or_host = sys.argv[1]
try:
    with urllib.request.urlopen(f"https://ipinfo.io/{ip_or_host}/json", timeout=8) as r:
        d = json.loads(r.read())
    country = (d.get("country") or "").upper()
    org = (d.get("org") or "").lower()
    if country in ("CN","HK","MO"):
        print(f"[SKIP-CN/HK/MO] {ip_or_host} country={country} org={d.get('org')} hostname={d.get('hostname')}")
        sys.exit(1)
    if any(k in org for k in ("china unicom","china telecom","china mobile","chinatelecom","cernet","hangzhou","alibaba-cloud cn","tencent.cn","huawei.cn","baidu.cn")):
        print(f"[SKIP-CN-ORG] {ip_or_host} org={d.get('org')}")
        sys.exit(1)
    print(f"[OK] {ip_or_host} cc={country} org={d.get('org')} host={d.get('hostname','')}")
    sys.exit(0)
except Exception as e:
    print(f"[WARN] {ip_or_host} lookup failed: {e}; failing CLOSED for red-line safety")
    sys.exit(2)
