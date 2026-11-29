# 阶段 B 开工简报（新窗口从这里开始）

> 这份文件是**自包含**的：新窗口没有上一轮对话，所有需要的信息都在这里。
> 先读本文件，再按 §4 的顺序改代码。**不要重新讨论方案**，方案已定稿在 [攻击效率优化方案.md](攻击效率优化方案.md)。

---

## 0. ⚠️ 先读这条：不要让你的测试打到线上库

**已经发生过一次**：2026-11-29 22:23 前后，线上实例 `planner` 的 `agent_prompts` 记录被整行删除（`current_prompt_id` 变 NULL，版本数归 0），恰好是另一个窗口在做阶段 B 改造的时间点。已从快照恢复，但版本历史丢了。

**硬规则**：

| 场景 | 必须用 |
|---|---|
| `go test ./db/ ./agent/` | **`artex_test` 库**（已建好，空库即可，`db.Open()` 会自动应用 schema） |
| 手工 psql 改数据 | 先 `\c artex_test`，别在 `artex` 上执行任何写操作 |
| 想验证 schema 变更 | 在 `artex_test` 上重启一个实例，别直接重启线上容器 |

```bash
# 正确的测试命令（注意末尾是 artex_test）
docker run --rm --network artex_default -v E:\project\ARTEX:/src -w /src \
  -e GOTOOLCHAIN=auto -e GOPATH=/tmp/gopath \
  -e ARTEX_PG_DSN='postgres://artex:PASSWORD@artex-postgres-1:5432/artex_test?sslmode=disable' \
  golang:1.25.1-bookworm sh -c "go test ./db/ ./agent/ -count=1"
```

**改动前先快照，改动后对比**：

```powershell
.\tools\prompts_snapshot.ps1                       # 存到 data/prompts/snapshots/
.\tools\prompts_snapshot.ps1 -Restore data\prompts\snapshots\<file>.txt -Agent planner
```

> `ResetPromptToDefault` 是**追加新版本**，不会删行。所以出现"0 行"只有两种可能：直接 SQL 删除，或测试 fixture 删了 builtin agent 的提示词。两种情况都靠上面的隔离避免。

---

## 1. 一句话任务

本次改造代号 **FAST（快车道）**：**F**ingerprint → **A**ssess → **S**trike → **T**rack。
给 ARTex 加四件"必须每轮可见"的引擎能力：**攻击面状态机、版本矩阵注入、`lookup_vuln` 工具、假设卡校验**。
目标是把"399 条事实 0 漏洞"的盲探，变成"按格子定向验证"。

> 命名约定：分支 `feat/fastlane`；新包/新常量用 `fastlane` 前缀；文档里简称"FAST 车道"。

---

## 2. 背景速览（30 秒）

- ARTex 是多 agent 渗透系统：`planner`（频繁唤醒、只派意图）→ `worker`（领一条意图、干完写回图）
- 图节点：`goal / intent / fact / finding / hint / digest`（见 `db/db.go` 的 `Kind*` 常量）
- 4 号任务实测：433 轮、399 条 fact、**0 finding**；176/399 落在公开未授权面，仅 5 条涉及登录后
- 根因：版本信息无结构化落点、攻击面无格子粒度、意图无否证结构

**阶段 A 已完成**（不要重做）：
- `data/vulndb/` 数据层 + 自检脚本
- 4 个技能：`runtime-fingerprint` / `vulndb-query` / `php-runtime-exploit` / `data-sink-hunt`
- planner 提示词 v2、worker 提示词 v3（已应用到 DB，含"4.0 调度顺序"与"定向优先"段）
- worker 技能可见性已挂载 5 个技能

---

## 3. 环境事实（先记住，能省一小时）

| 事实 | 值 |
|---|---|
| 本机 Go | **没有**，不在 PATH |
| 构建方式 | `docker run --rm -v E:\project\ARTEX:/src -w /src -v artex-go-cache:/tmp/gopath -e GOTOOLCHAIN=auto -e GOPATH=/tmp/gopath -e GOCACHE=/tmp/gopath/cache golang:1.25.1-bookworm sh -c "go build ./..."`（本地已有该镜像；go.mod 要求 1.26.10，靠 GOTOOLCHAIN 自动拉工具链） |
| 构建基线 | **已验证 `BUILD_OK`**（2026-11-29，当前 HEAD 可编译）；`artex-go-cache` 卷已预热，后续构建不再重复下载依赖 |
| ARTex 实例 | `http://127.0.0.1:8787`（**不是 80**，80 是别的服务） |
| 容器 | `artex-artex-1`（服务名 `artex`），`./data` 与 `./skills` 挂载进 `/app` |
| 数据库 | `docker exec -i artex-postgres-1 sh -c 'psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB"'` |
| 测试库 | **`artex_test`**（同实例、已存在）。`go test` 只准连它，禁止连 `artex`（§6） |
| schema 机制 | `db/schema.sql`（`go:embed`，**每次启动都执行**，必须保持幂等：`IF NOT EXISTS` / `CREATE OR REPLACE`） |
| 鉴权 | HS256 JWT，cookie `artex_token`，密钥 `/app/jwt.key`；`tools/apply_a3.py` 里有现成的签发与调用封装 |
| 重启才生效 | 提示词与工具装配在 `server.go:271 wireAgentAugment` 启动块里完成 |

---

## 4. 四个任务的详细规格

### B1｜攻击面状态机（最底层，先做）

**新增节点类型**：`db/db.go` 加 `KindSurface = "surface"`

**节点 payload**：

```go
type SurfaceCell struct {
    AssetID    int64  `json:"asset_id"`
    EntryPoint string `json:"entry_point"` // 规范化: "GET /api/user/info?id="
    VulnClass  string `json:"vuln_class"`  // 闭集，见下
    AuthState  string `json:"auth_state"`  // anon | user | admin
    State      string `json:"state"`       // untested|testing|negative|suspected|exploited|blocked
    EvidenceID int64  `json:"evidence_node_id"`
    Tries      int    `json:"tries"`
}
```

**VulnClass 闭集**（必须固定，否则矩阵不可穷举）：

```
sqli, nosql, ssti, xxe, ssrf, rce_cmd, deser, upload, lfi_traversal,
xss, csrf, idor, auth_bypass, jwt, misconfig, leak_file, leak_backup,
creds_exposure, weak_pwd, privesc_local, container_escape, smuggling
```

**唯一键**：`(exploration_id, asset_id, entry_point, vuln_class, auth_state)`

**存储层**：新建 `db/surface.go`，提供
- `UpsertSurfaceCell(expID int64, cell SurfaceCell) (id int64, err error)` —— 按唯一键 upsert，`tries` 自增
- `ListSurfaceCells(expID int64, state string, limit int) ([]Node, error)`
- `SurfaceStats(expID int64) (byState map[string]int, total int, err error)`

参考 `db/findings.go`、`db/task_scope.go` 的既有写法与错误处理风格；节点写入参考 `db/exploration.go`（若不存在，按 `tasks.go` 里节点的通用插入函数来）。

**表**：优先复用 `exploration_nodes`（kind=surface），**不要**新建表——这样自动获得血缘、折叠（`agent/coldgraph.go`）与概览聚合能力。若折叠逻辑会误吞 surface 节点，在 `coldgraph.go` 里把 surface 加入"不折叠"白名单。

**验收**：
- `go test ./db/ -run Surface` 通过
- 连续 upsert 同一 (asset, entry, class, auth) 两次 → `tries=2`，节点数仍为 1

---

### B2｜概览注入 `tech_matrix` + `surface.gaps_top`

**改动点**：`agent/tools.go` 的 `graphOverviewData()`（约 360-557 行）

在 `out["coverage"]` 之后追加：

```go
out["surface"] = map[string]any{
    "cells_total": n,
    "by_state":    map[string]int{...},
    "gaps_top":    []Gap{},   // 按 EV 降序，≤8 条
}
out["tech_matrix"] = []TechRow{} // {product, version, layer, assets, candidates}
```

**`Gap` 结构**：

```go
type Gap struct {
    CellID int64  `json:"cell_id"`
    Asset  int64  `json:"asset_id"`
    Entry  string `json:"entry_point"`
    Class  string `json:"vuln_class"`
    Auth   string `json:"auth_state"`
    EV     float64 `json:"ev"`
    Why    string  `json:"why"`
}
```

**EV 打分（代码算，不让 LLM 打分）**：

```
EV = P(success) × Impact / Cost
P:   版本命中候选 0.7 | 参数已知且有回显 0.5 | 需先拿凭证 0.25 | 纯枚举 0.15 | 需绕 WAF 0.1
Impact: rce/privesc/data_read 1.0 | sqli/ssrf/deser 0.9 | lfi 0.8 | idor/auth_bypass 0.7 | info_leak 0.4
Cost: est_cost(1..8)，缺省 3
```

**`tech_matrix` 来源**：扫描本任务 fact 的 summary，正则 `^tech:\s*(.+?)\s+([\d.]+)\s*\(`，按 product 聚合资产；`candidates` 数由 B3 的 vulndb 索引给出（B3 未完成时先填 0）。

**验收**：
- 新增单测：构造 3 个 fact（含一条 `tech: php 8.3.12 (X-Powered-By)`）+ 2 个 surface 节点，断言 `tech_matrix` 有 php 行、`gaps_top` 按 EV 降序且 ≤8
- `GET /api/...` 或直接调 `graphOverviewData` 的单测即可，不必起服务

---

### B3｜`lookup_vuln` 原生工具

**数据**：`data/vulndb/index.json` + `<product>.json`（已就绪，schema 见 `data/vulndb/README.md`）
**打包**：用 `go:embed`（注意 `data/` 是运行时工作区，**建议复制一份到 `internal/vulndb/` 下 embed**，避免依赖运行时目录）

**工具签名**：

```
lookup_vuln(product: string, version: string) -> {
  coverage_note: "candidate" | "version_unaffected" | "product_not_indexed" | "branch_not_indexed" | "unparsable_version",
  matched: [{id, impact, auth_required, check_available, destructive, fixed_in, data_confidence, check_hint}],
  tracked_branches: [...]
}
```

**行为硬要求**：
- `product_not_indexed` / `branch_not_indexed` **必须显式返回**，不得静默空数组
- 排序：`auth_required=false` 在前 → impact 高在前 → `destructive=true` 垫底
- 一次最多返回 6 条

**注册**：`agent/tools.go` 的工具集 + `agent/toolcatalog.go`（`toolcatalog_test.go` 会校验目录完整性，漏了会挂测试）

**参考实现**：`data/vulndb/scripts/lookup_check.py` 的逻辑照搬（已通过 19 项自检，版本比较、分支缺口、别名解析都在里面）

**验收**：
- 单测：`lookup_vuln("php","8.3.12")` → `candidate` 且含 `CVE-2026-129289`；`("php","8.3.40")` → `version_unaffected`；`("php","8.1.2")` → `branch_not_indexed`；`("weblogic","12.2")` → `product_not_indexed`
- `go test ./agent/ -run ToolCatalog` 通过

---

### B4｜假设卡校验 + verdict 回写

**`add_intent` 扩展字段**（`agent/tools.go`，找 add_intent 的 schema 定义）：

```json
{
  "hypothesis": "…", "vuln_class": "rce_cmd", "entry_point": "GET /x",
  "auth_state": "anon", "verify_cmd": "…", "expected_evidence": "…",
  "falsify_if": "…", "est_cost": 2
}
```

**校验规则**：传了 `vuln_class` 就必须同时有 `verify_cmd` 与 `falsify_if`，缺任一 → 返回可读错误让 planner 重填（**不要**静默接受）。未传 `vuln_class` 的老用法保持兼容（阶段 A 的提示词不依赖强制）。

**`record_fact` 扩展字段**：`verdict`（`confirmed|rejected|inconclusive`）、`surface_cell_id`、`entry_point`、`vuln_class`。带 `surface_cell_id` 时**由代码**更新格子状态：

| verdict | 格子 state |
|---|---|
| confirmed | `exploited` |
| rejected | `negative` |
| inconclusive | `suspected` |

**验收**：
- 单测：`add_intent` 带 `vuln_class` 但缺 `falsify_if` → 返回错误；补齐 → 成功
- 单测：`record_fact(verdict=rejected, surface_cell_id=X)` 后，X 的 state 变 `negative`、`tries` +1

---

## 5. 每步验收命令

```bash
# 构建（必须全绿再往下）
docker run --rm -v E:\project\ARTEX:/src -w /src -e GOTOOLCHAIN=auto -e GOPATH=/tmp/gopath \
  golang:1.25.1-bookworm sh -c "go build ./... && echo BUILD_OK"

# 测试（DB 相关测试需要 postgres，连不上会 t.Skipf 静默跳过，别被骗过）
# 连接串变量是 ARTEX_PG_DSN（db.DSN() 的优先级：ARTEX_PG_DSN > config.json）
# ⚠️ 必须连 artex_test，禁止连线上库 artex（见 §6「测试库隔离」）
docker run --rm --network artex_default -v E:\project\ARTEX:/src -w /src \
  -e GOTOOLCHAIN=auto -e GOPATH=/tmp/gopath \
  -e ARTEX_PG_DSN='postgres://artex:PASSWORD@artex-postgres-1:5432/artex_test?sslmode=disable' \
  golang:1.25.1-bookworm sh -c "go test ./db/ ./agent/ -count=1 -v 2>&1 | tail -40"
```

> 密码用 `docker exec artex-postgres-1 env | grep POSTGRES_PASSWORD` 取。
> **验证测试真的跑了**：输出里应有 `=== RUN` 而不是清一色 `SKIP: postgres unavailable`。
> 库 `artex_test` 已存在；`db.Open` 会自动建库并灌 schema，不用手工初始化。
> 想只看自己新加的那几个用例：`go test ./db/ -run Surface`、`go test ./agent/ -run 'Surface|TechMatrix'`。

### 5.1 改代码前后的提示词快照（必须）

```powershell
.\tools\prompts_snapshot.ps1     # 动代码前跑一次，动完再跑一次，比字节
```

快照落在 `data/prompts/snapshots/<时间戳>-planner.txt` / `-worker.txt`。前后两次**必须逐字节一致**；不一致就说明这一轮顺手改动了库里的提示词（DB 漂移），要当场查因，别带进下一个任务。


---

## 6. 硬约束与坑

| 约束 | 说明 |
|---|---|
| `schema.sql` 幂等 | 每次启动都执行，新增表必须 `IF NOT EXISTS` |
| **测试库隔离** | **所有 `go test` 必须 `ARTEX_PG_DSN=…/artex_test`，禁止连线上库 `artex`**。测试要往库里写数据（exploration/资产/节点），连线上等于往生产涂鸦 |
| **提示词快照** | **动代码前后各跑一次 `.\tools\prompts_snapshot.ps1`，两次逐字节比对**（§5.1）；不一致 = 有人动了 DB 提示词 |
| 测试清理要能留痕 | 测试数据清理用 `t.Cleanup`＋出错 `t.Logf`，别用会静默失败的形式（见下方事故） |
| 不新建表优先 | 复用 `exploration_nodes` 获得血缘/折叠/聚合 |
| 工具必须进目录 | 新工具不进 `toolcatalog.go` 会挂 `toolcatalog_test.go` |
| 概览体积 | `graphOverviewData` 每个 planner 轮次都注入 prompt，`gaps_top` 上限 8 条，别塞全量 |
| 折叠白名单 | surface 节点不能被 `coldgraph.go` 折进 digest，否则 planner 看不到 |
| 兼容旧数据 | 现有 4 号任务有 399 条 fact 无新字段，解析要容忍缺字段 |
| 中文注释 | 仓库注释以中文为主，保持一致 |

### 已踩过的坑（别重复）

**测试垃圾漏进线上库（2026-11-29，两次）**：

- 第一次：`db/surface_test.go` / `agent/surface_overview_test.go` 起初用 `defer d.Close()` 关连接，而 `t.Cleanup`(删测试行) 在 defer **之后**才执行 —— 清理语句打在一个已关闭的连接上、错误又被 `//nolint:errcheck` 吞掉，线上库 `artex` 留下 3 个 exploration + 3 个资产。
- 第二次（更严重）：在「只连 `artex_test`」这条规矩之前，`go test ./db/ ./agent/` 直接打在线上库上跑了几轮，**漏下 123 个任务**（描述就是夹具名：`company context` / `grand source` / `current assets` / `batch-move-<nano>-N` / `trace-cap` …）、123 个 exploration、65 个资产、6 条漏洞记录、3 个无任务归属的孤儿 exploration。症状：重启日志 `reloaded 125 task(s)`（事故前是 2）。已按 `DeleteTaskCascade` 的顺序在一个事务里清掉（先删 findings——它的 FK 是 `SET NULL`，不显式删会变成孤儿；再删 tasks；再删 explorations 级联子图），真任务 1/2/4 未受影响（task 2：941 节点/425 fact；task 4：867 节点/400 fact）。

两条规矩即由此而来：

1. **所有 `go test` 必须 `ARTEX_PG_DSN=…/artex_test`**（已做成 `refuseLiveDB` 代码拦截，见 §5）；
2. 关连接用 `t.Cleanup(func(){ d.Close() })` 且**先注册**（LIFO ⇒ 删数据先跑、关连接最后跑）；删测试行一律走会 `t.Logf` 的 helper（`db` 包 `cleanupSurfaceRow` / `agent` 包 `cleanupExec`），清理失败必须看得见。

规矩已做成**代码拦截**：`db/testDSN` 与 `agent/testDB` 都会先调 `refuseLiveDB`，DSN 的目标库是 `artex` 时直接 `t.Fatalf`（0.00s 就挂，一个字节都写不进去）。确需跑在别的库上时设 `ARTEX_ALLOW_NON_TEST_DB=1` 放行。



### 已知漂移（已消除 ✅）

**原问题**：DB 里的提示词打了补丁，而 `agent/planner.go` 的 `plannerDefaultTmpl` / `agent/worker.go` 的 `workerDefaultTmpl` 还是旧文本 —— 全新部署会退回旧行为，`/prompt/reset` 一按就把补丁丢掉。

**现在的做法（B3 之后落地）**：提示词正文不再是 Go 字符串字面量，只有**一份源**：

```
agent/prompts/planner.default.txt     ← 代码默认值（go:embed）＋ 推库的源
agent/prompts/worker.default.txt      ← 同上
```

- 代码侧：`agent/prompt_defaults.go` 用 `//go:embed` 读，正文里的反引号/引号/`{{.Var}}` 都不用转义；
- 推库侧：`.\tools\prompts_snapshot.ps1 -Restore agent\prompts\planner.default.txt -Agent planner`（worker 同理）；
- 一致性守卫：`TestPromptDefaultsMatchDatabase`（**默认跳过**，因为常规 `go test` 只许连 `artex_test`，那边没有 `agent_prompts` 行）。手动做漂移检查：

```bash
docker run --rm --network artex_default -v E:\project\ARTEX:/src -w /src \
  -e GOTOOLCHAIN=auto -e GOPATH=/tmp/gopath \
  -e ARTEX_PROMPT_DRIFT_DSN='postgres://artex:PASSWORD@artex-postgres-1:5432/artex?sslmode=disable' \
  golang:1.25.1-bookworm sh -c "go test ./agent/ -run TestPromptDefaultsMatchDatabase -v"
```

它只读、不写库；**改提示词的唯一正确姿势是改 `agent/prompts/*.default.txt` 然后 -Restore 推库**，别在 UI 里直接改（那样只改 DB，代码默认值不动）。

---

## 7. 完成定义

四件事全部满足才算阶段 B 完成：

1. `go build ./...` 与 `go test ./db/ ./agent/` 全绿
2. 新起一个小任务，前 20 轮内：
   - `graph_overview` 出现 `surface.by_state` 与 `tech_matrix`
   - `lookup_vuln` 被调用 ≥1 次
   - 至少 1 条 fact 带 `verdict=rejected`，且对应格子 state 变 `negative`
3. 代码默认提示词与 DB 一致（漂移已消除）
4. `CHANGELOG.md` 记录一次 `feat: 攻击面状态机 / 版本矩阵 / lookup_vuln`

---

## 8. 建议的提交粒度

一次一个 commit，别混：

```
feat(db): surface 节点类型与 upsert/查询
feat(agent): graph_overview 注入 surface.gaps_top 与 tech_matrix
feat(agent): lookup_vuln 工具 + vulndb embed
feat(agent): add_intent 假设卡校验、record_fact verdict 回写
docs(prompt): 同步 planner/worker 默认提示词
```
