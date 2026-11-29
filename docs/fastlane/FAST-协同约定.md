# FAST 协同约定（双窗口并行时用）

> 现状：一个窗口在改 Go 代码（B1/B2：surface 状态机、gaps_top 注入），一个窗口在管数据/文档/提示词。
> 这份文件是两边都要遵守的最小约定。**注意 `/docs/` 在 .gitignore 里，本文件不会进版本控制——靠文件系统共享。**

---

## 一、文件所有权（谁改谁负责，别越界）

| 范围 | 归属 | 说明 |
|---|---|---|
| `db/**`、`agent/**`、`server/**`、`internal/**` | **代码窗口独占** | 含 `schema.sql`、工具注册、`graphOverviewData` |
| `skills/**` | 数据窗口 | 代码窗口只读 |
| `data/vulndb/**` | 数据窗口 | `internal/vulndb/` 是它的 embed 副本，由代码窗口同步 |
| `tools/*.py`、`tools/*.ps1` | 数据窗口 | 验收脚本、提示词工具 |
| `agent_prompts` 表（运行库） | **数据窗口独占** | 代码窗口不要 `reset` / `PUT` 提示词 |
| 容器重启、构建 | 代码窗口 | 数据窗口只在验收时只读探测 |

---

## 二、代码窗口每轮的动作

1. **构建前**：`git stash list` 确认没有别人的未提交改动被卷进去
2. **构建后重启**：立刻通知数据窗口（或直接让对方跑验收）
3. **不要 `git add -A`**：上次 `52d8a1f` 把 4 个 skills + 4 个 tools + `internal/vulndb` 一起卷进了"拆除授权门"的提交，历史已不可读
4. **不要对 planner / worker 点"恢复默认"**：会覆盖 DB 里的 FAST 提示词；真要同步默认值，先让数据窗口导出对比

---

## 三、数据窗口每轮的动作

1. 代码窗口重启后跑：`python tools/fastlane_verify.py`
2. 预期通过数只会**单调上升**；掉项就是回归，立刻反馈
3. 改提示词前先 `.\tools\prompts_snapshot.ps1`，改完对比版本号
4. 不碰 `db/` `agent/` `server/` 下任何文件

---

## 四、验收门槛（B 阶段算完成的条件）

| 项 | 判据 | 当前 |
|---|---|---|
| `lookup_vuln` 可用 | `/api/tools` 含该名 | ✅ |
| surface 进二进制 | `strings /app/artex \| grep -c gaps_top` > 0 | ❌ 0 |
| 概览含矩阵 | `graph_overview` 返回 `surface.by_state` / `tech_matrix` | 待验 |
| 假设卡校验 | `add_intent` 带 `vuln_class` 缺 `falsify_if` → 报错 | 待验 |
| verdict 回写 | `record_fact(verdict=rejected, surface_cell_id)` → 格子 state=negative | 待验 |
| 提示词不回退 | 验收脚本的 `planner·未回退` 项保持 OK | ✅ |
| 代码默认值同步 | `plannerDefaultTmpl` / `workerDefaultTmpl` 含 FAST 语义 | 待办 |

---

## 五、端到端验证（surface 落地后做一次）

1. 新建一个**小范围**任务（单站点、单目标，别用 4 号那种大任务）
2. 观察前 20 轮：
   - `tech:` 事实 ≥1 条
   - `lookup_vuln` 调用 ≥1 次
   - `rejected: CVE-…` 事实 ≥1 条，且对应格子 `state=negative`
   - 目录爆破/fuzz 类意图占比明显低于改造前
3. 结果写回本文件"验收记录"小节

---

## 六、验收记录

| 时间 | 二进制 | 通过/失败 | 备注 |
|---|---|---|---|
| 2026-11-30 03:05 | 02:59:19 | 14 / 1 | surface 未构建；提示词 v3/v6 保持 FAST 语义；新表已建 |
| 2026-11-30 03:22 | 03:18:43 | 15 / 0 | 修正验收脚本（容器无 strings，改 grep -a）；surface 已进二进制 |
| 2026-11-30 03:54 | 03:18:43 | 端到端通过 | 任务 389 靶场：19 分钟、5 意图、2 漏洞；见下 |

### 端到端首跑（任务 389 · 靶场）

```
时长      03:34:55 → 03:54:06   19 分 11 秒
意图      5（done 2 / stopped 2 / 1 起点）
事实      2 + 起点
漏洞      2  confirmed
surface   2 exploited（leak_backup / auth_bypass）· 2 testing（卡住，见缺陷 2）
Bash      21 次，全部为定点 curl —— 零目录爆破、零参数 fuzz
goal      met
```

| 验收项 | 结果 |
|---|---|
| 版本被识别 | ✅ PHP 8.3.12（经 /phpinfo.php 与响应头） |
| `lookup_vuln` 被调用 | ✅ 2 次：php 8.3.12 → `candidate`；apache httpd 2.4.62 → `product_not_indexed` |
| 缺口显式返回 | ✅ apache 返回"未收录，不要据此判断为没有漏洞" |
| 数据面未被饿死 | ✅ 未授权导出 + 配置/备份泄露 **两条都命中**，且先于版本路完成 |
| 爆破占比 | ✅ 0 |
| 版本候选产生 verdict | ❌ 版本路意图被 stopped，未见 `rejected: CVE-…` |
| `tech:` 事实 | ❌ 没有按格式落库（版本只出现在意图 summary 里） |

### 两个已知缺陷（待 B 阶段修）

1. **`tech:` 事实格式契约未落地**
   worker 把版本写进了意图 summary，没有 `record_fact` 成 `tech: php 8.3.12 (证据)`。
   后果：`graph_overview.tech_matrix` 为空，planner 的"版本优先"实际是靠意图文字实现的，
   不是靠结构化矩阵。修法：`record_fact` 里按正则从 summary/detail 抽 `产品 版本`，
   或 `add_intent` 增加 `tech` 字段由代码落库。

2. **意图终止后格子卡在 `testing`**
   3949（/admin 弱口令）与 3951（版本定向）state=stopped，对应 surface 格子仍是 `testing`。
   **复查结论：这不是 bug。** `surfaceIsGapState` 对 `testing` 的处理是「没有活着的意图
   就仍是缺口」，gaps_top 里会带「此前派过但没回写结论，可回收」，格子能被重新领走。
   保留现状，不改状态机。

### 修复 1 的验证（2026-11-30 04:10）

```
分支    fix/fastlane-tech-matrix → main（fast-forward，249ccd3）
改动    surfaceTechMatrix 增加 intentNodes 入参；
        fact 扫 summary+detail、intent 扫 summary；
        新增闭集兜底 surfaceTechLooseRe（证据标「文本推断」）
单测    TestSurfaceTechMatrixLooseFallback（正向 2 条 + 反向「第3页共2条记录」不误判）
靶场    任务 390 首轮 → exp477-planner.jsonl
          旧二进制 exp476： "tech_matrix":[]
          新二进制 exp477： "tech_matrix":[{"product":"php","version":"8.3.12",
                            "layer":"runtime","assets":[1506],"candidates":4}, …]
```



---

## 七、Git 协作踩坑记录（重要）

### 1. 刚从 .gitignore 放行的路径，`git add` 会静默跳过

`/data/` → `/data/*` + `!/data/vulndb/` 改完之后，`git add data/vulndb` **返回 0 但什么都没加**，必须：

```bash
git add -f data/vulndb docs/fastlane
```

不加 `-f` 的结果是：文件在 `git status` 里显示为 `??`，`git add` 却不报错也不生效，最后提交里只有一部分文件——`php.json` 就是这样被漏掉过一次。

### 2. 两边同时 commit 会互相吞文件

实测序列：

```
52d8a1f   ← 我们的 skills/tools/vulndb 被卷进"拆除授权门"
b8f8285   ← 含 .gitignore / CHANGELOG / data/vulndb / tools/fastlane_verify.py
c348661   ← 只剩 CHANGELOG，data/vulndb 又不见了
```

同一个工作区两边各自 `git add` + `commit`（或 `--amend`），索引会互相覆盖，文件随机丢。

**约定**：

1. 一方在做 git 操作时，另一方只读不写
2. 提交用**显式路径**，不要 `git commit -a` / `git add -A`：

```bash
# 代码窗口：只提交自己的改动
git commit -- agent/ db/ server/ internal/ && git push

# 数据窗口：只提交 FAST 资产
git commit -- .gitignore CHANGELOG.md data/vulndb docs/fastlane tools/
```

3. 提交后互相跑一次校验：`git ls-files data/vulndb docs/fastlane | wc -l` 预期 10 个文件（5 数据 + 4 文档 + 1 工具）

