# vulndb —— 离线候选漏洞库

`lookup_vuln(product, version)` 的数据源。**只存元数据 + 最小验证线索，不存 exploit 代码。**

## 目录

```
data/vulndb/
  README.md            本文件（schema 约定）
  index.json           产品 → 文件映射 + 别名索引（lookup_vuln 的入口）
  <product>.json       单产品条目，如 php.json / thinkphp.json
  scripts/harvest.py   nuclei 模板 → 索引的采集脚本（阶段 A 外围任务）
```

## 三层模型

漏洞按**作用层**分类，因为匹配方式完全不同：

| layer | 含义 | 匹配依据 | 例 |
|---|---|---|---|
| `os` | 内核 / 发行版 | 内核版本号 | PwnKit、Dirty Pipe |
| `runtime` | 语言运行时 | **运行时版本区间** | PHP 8.3.37、Log4j2 |
| `app` | CMS / 框架 / 中间件 | 产品名 + 版本 | ThinkPHP 5.0.23 |

> 只建模 `app` 会漏掉"前两天刚火"的整类漏洞（PHP 内核批次就是典型）。

## 单产品文件结构

```jsonc
{
  "schema": 1,
  "product": "php",
  "layer": "runtime",
  "vendor": "php",
  "aliases": ["php-fpm", "mod_php", "php-cgi", "frankenphp"],
  "version_matrix": {                     // 修复版本线，用于"是否受影响"判定
    "8.2": {"fixed_in": "8.2.36"},
    "8.3": {"fixed_in": "8.3.37"},
    "8.4": {"fixed_in": "8.4.28"},
    "8.5": {"fixed_in": "8.5.13"}
  },
  "cves": [ /* 见下 */ ]
}
```

## 单条 CVE 结构

```jsonc
{
  "id": "CVE-2026-129289",
  "title": "PHP-FPM 未读完请求体导致 HTTP 请求走私",
  "layer": "runtime",
  "affected": "PHP < 8.2.36 / 8.3.* < 8.3.37 / 8.4.* < 8.4.28 / 8.5.* < 8.5.13",
  "fixed_in": {"8.2": "8.2.36", "8.3": "8.3.37", "8.4": "8.4.28", "8.5": "8.5.13"},
  "cvss": {"v4": 9.2},
  "auth_required": false,
  "impact": "smuggling",
  "preconditions": ["PHP-FPM 复用 FastCGI 连接", "应用读取 php://input 但未读到底"],
  "check_available": "none",          // template | semi | none
  "destructive": false,               // true 会打挂 worker，默认不自动派单
  "check_hint": "双请求 + 超时差探测……",
  "refs": ["https://nvd.nist.gov/vuln/detail/CVE-2026-129289"],
  "first_seen": "2026-11-19"
}
```

### 字段约定

- **`check_available`**：三级可见性，决定 ARTex 的动作
  - `template` —— 有公开模板可直接跑 → 派定向验证意图
  - `semi` —— 只有公告/描述 → worker 按 `check_hint` 自写 check
  - `none` —— 已知风险、缺验证手段 → **仍在矩阵中可见**，标记"待研究"，不允许被当作"已清"
- **`destructive`**：UAF / crash / 内存破坏类验证会中断目标进程 → `true` 时默认只做被动版本判定
- **`impact`**：取值须落在 surface 的 `vuln_class` 闭集内：
  `sqli, nosql, ssti, xxe, ssrf, rce_cmd, deser, upload, lfi_traversal, xss, csrf, idor, auth_bypass, jwt, misconfig, leak_file, leak_backup, creds_exposure, weak_pwd, privesc_local, container_escape, smuggling`
- **`auth_required`**：`false` 表示未授权可触发，优先级最高

## 采集规则

1. 只取 `http/cves/**/*.yaml` 的 `info` 块 + `http[].raw` 最小请求，不搬完整 exploit
2. 丢弃 `severity in (info, low)` 与 `metadata.max-request > 8` 的条目（验证成本高于收益）
3. `refs` 必须保留出处，便于人工复核
4. KEV（在野利用）标记来自模板 `tags: kev` 或 CISA KEV 列表 → 优先级 ×1.5

## 覆盖率自检

`lookup_vuln` 被调用时应返回 `coverage_note`：

- 产品在库、版本高于所有 `fixed_in` → `"version_unaffected"`
- 产品在库、版本受影响 → `"candidate"`
- 产品不在库 → 显式返回 `"product_not_indexed"`，**不允许静默返回空**

最后一条是硬要求：静默空结果会被 planner 误读成"没洞"。
