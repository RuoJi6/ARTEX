---
name: vulndb-query
description: 用已识别的产品与版本查离线候选漏洞库，把版本事实转成可执行的验证假设。拿到 tech 记录后、或规划者派定向验证意图时调用。
---

# vulndb-query（版本 → 候选漏洞）

**作用**：把 `tech: php 8.3.12` 这种事实，转成"该版本命中哪些 CVE、哪些未授权、哪些能验、怎么验"。

**候选 ≠ 漏洞。** 本 skill 只产出**假设**；确认必须靠实际触发并写 `report_finding`。

---

## 一、怎么查

数据在 `data/vulndb/`（`index.json` 是入口，`<product>.json` 是条目）。

```bash
# 单次查询（当前阶段用脚本；lookup_vuln 工具上线后等价）
python data/vulndb/scripts/lookup_check.py 8.3.12 php
python data/vulndb/scripts/lookup_check.py 1.18.0 nginx
```

输出示例：

```json
{
  "product": "php", "version": "8.3.12", "branch": "8.3",
  "coverage_note": "candidate",
  "matched": [
    {"id":"CVE-2026-129289","impact":"smuggling","auth_required":false,
     "check_available":"none","destructive":false,"fixed_in":"8.3.37","data_confidence":"full"}
  ]
}
```

---

## 二、`coverage_note` 五态，每种对应不同动作

| 值 | 含义 | 必须做什么 |
|---|---|---|
| `candidate` | 版本落在受影响区间 | 按第四节的排序逐条验证 |
| `version_unaffected` | 版本高于该分支修复线 | 记一条 `rejected: 版本不受影响` 事实，不再纠缠 |
| `product_not_indexed` | 库中无此产品 | **记一条"库未覆盖"事实**，转 `runtime-fingerprint` 补版本，或走通用探测 |
| `branch_not_indexed` | 产品在库，但该分支无修复线数据 | 标为"已知缺口"，不得当作安全 |
| `unparsable_version` | 版本串不合法 | 回去补精确版本（如 `8.3` → 需要 `8.3.x`） |

**`product_not_indexed` 不是"没洞"，是"我们不知道"。** 必须写进图里，让规划者决定补探还是绕过。

---

## 三、排序（照抄，不要自己发明）

1. `auth_required=false` 且 `impact ∈ {rce_cmd, deser, upload}` —— 最高
2. `auth_required=false` 且 `impact ∈ {sqli, ssrf, smuggling, lfi_traversal}`
3. `auth_required=false` 且 `impact ∈ {creds_exposure, leak_file, leak_backup, misconfig}`
4. `auth_required=true` 的，全部排后面（要先解决认证）
5. **`destructive=true` 的一律垫底**，且默认只做被动判定

同优先级内看 `data_confidence`：`full` > `title`。

---

## 四、候选 → 可执行假设

每条候选转成一个意图，字段必须填满：

```json
{
  "hypothesis": "PHP 8.3.12 < 8.3.37，CVE-2026-115560 会话序列化器不匹配可致 RCE",
  "vuln_class": "rce_cmd",
  "entry_point": "GET /index.php",
  "auth_state": "anon",
  "verify_cmd": "（见 cve.check_hint 或 check_available 对应手法）",
  "expected_evidence": "返回内容中出现命令回显 / 对象存活标记",
  "falsify_if": "返回 400 固定错误页，或改为 3 种编码后仍无差异",
  "est_cost": 3
}
```

`check_available` 决定 `verify_cmd` 怎么写：

| 值 | 验证手段 |
|---|---|
| `template` | 直接用条目里的 `template` 路径跑，命中即 confirmed |
| `semi` | 按 `check_hint` 自写最小探测；**只验到"能触发"就停**，不跑完整链 |
| `none` | 无验证手段 → 写一条 `blocked_reason: "无公开验证手法"` 的事实，**保持可见**，不要删 |

---

## 五、硬规则

| 禁止 | 原因 |
|---|---|
| 把版本匹配结果写成 `report_finding` | 那是假阳性源头；只写 fact |
| 静默跳过 `product_not_indexed` | 会让规划者误判"已清" |
| 对 `destructive=true` 的条目主动触发 | UAF/crash 会打挂 worker，后续测试全断 |
| 一次把 18 条候选全派出去 | 按第三节排序，一次取前 3，其余进待办 |
| 用"版本受影响的概率"当结论 | 只有实测才算 |

---

## 完成定义

一次查询的产物至少包含三选一：

1. 至少一条 `candidate` 转化成的验证意图（含完整五字段）
2. 一条 `version_unaffected` 的否定事实（带版本证据）
3. 一条 `product_not_indexed` / `branch_not_indexed` 的缺口事实

空手而回不算完成。
