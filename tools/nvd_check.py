import json
import time
import urllib.request

for cve in ("CVE-2026-129289", "CVE-2026-129496"):
    try:
        url = "https://services.nvd.nist.gov/rest/json/cves/2.0?cveId=" + cve
        data = json.load(urllib.request.urlopen(url, timeout=30))
        v = data["vulnerabilities"][0]["cve"]
        metrics = v.get("metrics", {})
        parts = []
        for key in ("cvssMetricV40", "cvssMetricV31", "cvssMetricV30"):
            if key in metrics:
                d = metrics[key][0]["cvssData"]
                parts.append(f"{key}={d.get('baseScore')}({d.get('baseSeverity')})")
        print(cve, "published", v.get("published"), "|", ", ".join(parts) or "NO_CVSS")
        print("   desc:", v["descriptions"][0]["value"][:120])
    except Exception as exc:  # noqa: BLE001
        print(cve, "ERR", exc)
    time.sleep(7)
