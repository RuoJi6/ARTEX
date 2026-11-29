# 数据溯源（provenance）

> 回答一个问题：`data/vulndb/php.json` 里每个字段是从哪来的，哪些是查到的、哪些是我判断的。
> 采集时间：**2026-11-29 21:0x–22:2x（Asia/Shanghai）**

---

## 一、来源清单（三类，全部可复现）

### 1. NVD REST API（机器可读，直接查询）

```
https://services.nvd.nist.gov/rest/json/cves/2.0?cveId=CVE-2026-129289
```

| CVE | 查询结果 | 获取时间 |
|---|---|---|
| CVE-2026-129289 | published `2026-11-19T15:17:27Z`，`cvssMetricV40 = 9.2 CRITICAL`，描述 "PHP-FPM request smuggling through an unread HTTP request body…" | 2026-11-29 22:2x |
| CVE-2026-129496 | published `2026-11-19T15:17:28Z`，`cvssMetricV40 = 9.2 CRITICAL`，描述 "Timezone cache use-after-free can lead to remote code execution. In non-thread-safe builds…" | 2026-11-29 22:2x |
| CVE-2026-109618 | published `2026-10-21T14:17:09Z`，score `9.8` | 2026-11-29 21:0x |

复核脚本：[tools/nvd_check.py](../tools/nvd_check.py)（`python tools/nvd_check.py`）

> 注意：NVD 免费接口限流约 5 次/30 秒，批量查询要加延时，否则会拿到空结果（我第一轮就踩到，`nvd=miss` 其实是 429）。

### 2. nuclei-templates 仓库（HTTP HEAD 探测模板是否存在）

```
https://raw.githubusercontent.com/projectdiscovery/nuclei-templates/main/http/cves/2026/CVE-XXXX-XXXXXX.yaml
```

| CVE | HTTP 状态 | 结论 |
|---|---|---|
| CVE-2026-109618 | `200` | 有模板 → `check_available: template` |
| CVE-2026-109619 | `200` | 有模板 |
| CVE-2026-129289 | `404` | 无模板 → `none` |
| CVE-2026-129496 | `404` | 无模板 → `none` |
| CVE-2026-115560 | `404` | 无模板 → `semi`（据公告可推导验证思路） |

第三方交叉印证：`cve.tools` 页面亦标注 "Neither Nuclei nor OpenVAS has one for this CVE yet"。

> `check_available` 是**时效性字段**：今天没有模板，下周可能就有了。这也是必须做增量采集的原因。

### 3. 厂商与应急公告（web_search 返回的正文）

| 来源 | 提供了什么 |
|---|---|
| [IPA alert20261120](https://www.ipa.go.jp/security/security-alert/2026/alert20261120.html) | 2026-11-19 发布 8.2.36 / 8.3.37 / 8.4.28 / 8.5.13 |
| [CIS Advisory 2026-137](https://www.cisecurity.org/advisory/multiple-vulnerabilities-in-php-could-allow-for-remote-code-execution_2026-137) | 最严重可未授权 RCE；129496 描述 |
| [Field Effect — phpAfterShell](https://fieldeffect.com/blog/phpaftershell) | 本批共 **18 个漏洞，7 个 critical**；批次别名 |
| [cve.org / 129496](https://www.cve.org/CVERecord?id=CVE-2026-129496)、[Ubuntu](https://ubuntu.com/security/CVE-2026-129496) | 影响区间原文：`<8.2.36, 8.3.* <8.3.37…`；NTS 构建、启动期错误日志前置条件 |
| [CIRCL RLSA-2026:100821](https://vulnerability.circl.lu/vuln/RLSA-2026:100821) | CVE-2026-115560 / CVE-2026-126714 的标题与一句话描述 |
| [JPCERT at260033](https://www.jpcert.or.jp/at/2026/at260033.html)、[ThaiCERT](https://www.thaicert.or.th/2026/10/22/) | PHP2Shell（109618/109619）命名与受影响部署形态（FPM / mod_php / php-cgi / FrankenPHP / LiteSpeed） |

---

## 二、字段级溯源

| 字段 | 来源 | 性质 | 置信度 |
|---|---|---|---|
| `id`（CVE 编号） | NVD + 公告 | 查证 | 高 |
| `fixed_in` 四条版本线 | IPA 公告 + cve.org | 查证 | 高 |
| `affected` 区间文本 | cve.org / ubuntu 原文 | 查证 | 高 |
| `cvss` | NVD API 实测（v4.0 9.2） | 查证 | 高 |
| `check_available` | nuclei 仓库 HEAD 实测 | 查证（有时效） | 高 |
| `title` | 公告标题翻译 | 转述 | 高 |
| `impact`（映射到 vuln_class 闭集） | 我按描述归类 | **判断** | 中 |
| `preconditions` | 从公告描述抽取 | **抽取** | 中 |
| `destructive` | 我判断（UAF 会崩 worker） | **判断** | 中 |
| `check_hint` | **我自己写的验证思路**，非任何来源 | **原创** | 低—必须实测校准 |
| `data_confidence` | 我标注（full / title） | 元标注 | — |

**一句话**：编号、版本线、CVSS、有无模板是硬数据；`impact`/`preconditions`/`destructive` 是判断；`check_hint` 是我编的施工建议，打之前要在目标上校准。

---

## 三、没有用模型记忆

这批 CVE 超出我的训练范围。所有 `php.json` 里的具体编号、版本号、分数，都来自上面三类实时查询；我没有凭印象补任何一条。

唯一属于"我的知识"的部分：
- `impact` 到 `vuln_class` 的映射规则
- `check_hint` 里的探测手法（请求走私用双请求时序差、会话序列化看 handler 等）

这两类在表里已标为"判断/原创"。

---

## 四、未核实项（明确缺口）

| 缺口 | 影响 |
|---|---|
| 18 个 CVE 只收了 **6 个** | 其余 12 个连编号都没有，需增量采集补齐 |
| CVE-2026-115560 / 126714 只有**标题级**信息 | `data_confidence: title`，无版本细分、无 PoC |
| CVE-2026-109619 版本区间未确认 | `fixed_in` 为空 |
| CVE-2026-109618 具体受影响版本未确认 | 只有部署形态描述 |
| 7.x / 8.0 / 8.1 分支无修复线数据 | 已用 `branch_not_indexed` 显式挡住，不静默豁免 |

---

## 五、复核方式（任何人都能重跑）

```bash
# 1. NVD 元数据
python tools/nvd_check.py

# 2. 模板是否存在
curl -sI -o /dev/null -w '%{http_code}\n' \
  https://raw.githubusercontent.com/projectdiscovery/nuclei-templates/main/http/cves/2026/CVE-2026-129289.yaml

# 3. 库内自检（19 项）
python data/vulndb/scripts/lookup_check.py

# 4. 单条原始出处
jq '.cves[] | select(.id=="CVE-2026-129289") | .refs' data/vulndb/php.json
```

---

## 六、给采集脚本的要求

`harvest.py`（待写）必须给每条记录落 provenance，schema 建议：

```jsonc
"sources": [
  {"url": "https://nvd.nist.gov/vuln/detail/CVE-2026-129289",
   "kind": "nvd",
   "retrieved_at": "2026-11-29T22:20:00+08:00",
   "fields": ["cvss", "published", "description"]},
  {"url": "https://raw.githubusercontent.com/projectdiscovery/nuclei-templates/main/http/cves/2026/CVE-2026-129289.yaml",
   "kind": "template",
   "retrieved_at": "2026-11-29T21:05:00+08:00",
   "fields": ["check_available", "template"]}
]
```

同时把 `check_available` 标为**可过期字段**，增量任务每天重探一次模板存在性。
