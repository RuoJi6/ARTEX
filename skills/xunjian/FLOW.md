# xunjian 巡查技能 — 流程逻辑图与详解

> 本文档是 xunjian skill 的完整执行流程说明，供检查与培训用。所有节点均源自 `SKILL.md` + `agents/*.md` 实证，无臆造。
> 权威源：`/root/.claude/skills/xunjian/`（= `/root/skill_dev/xunjian` 符号链接同源）。

---

## 〇、一句话定位

**xunjian 是一个「种子链驱动」的全维度安全侦查蜂群系统**：以「种子」为最小调度单元，按铁律 **侦察员数 = 种子数 × 维度数** 强制展开全维度侦察蜂群（不写死维度数，由 `REF_RECON.md` 维护），scout 深挖产出新种子 → 再展开 → 循环至种子枯竭（= 天花板），全程攻击手双轨深挖、三层真实性过滤、监工判 D 兜底。**开干前 team-lead 必须先复述公式证明读懂规则**，否则禁止 spawn。

---

## 一、总览逻辑图（一张图看懂全流程）

```mermaid
flowchart TD
    U["用户输入<br/>/xunjian full|apk|web|recon|attack 目标"] --> H["UserPromptSubmit hook"]
    H --> HI["hook_inject.py<br/>识别模式 + 注入 SKILL.md"]
    HI --> TL["team-lead（主会话）启动"]
    TL --> S0["SESSION START<br/>Turn1 强制六步"]
    S0 --> CHK["🔴 强制0：开干前理解校验<br/>复述 侦察员数=种子数×维度数<br/>读 REF_RECON 算 G0 该派几个 scout"]
    CHK -->|"答对"| W0["Wave 0：spawn 指挥部 + 先遣队 + 攻击手"]
    CHK -->|"答错 / 跳过"| REREAD["重读 SKILL.md"]
    REREAD --> CHK
    W0 --> VG{"模式判定"}
    VG -->|"APK / Full"| VAN["先遣队 vanguard-apk<br/>反编译提取 G0 种子"]
    VG -->|"Web / Recon"| G0D["目标域名本身即 G0 种子"]
    VAN --> W1
    G0D --> W1
    W1["Wave 1：team-lead 对每个 G0 种子<br/>直接 spawn 全维度蜂群（按公式）"] --> LOOP["种子链循环（核心）"]
    LOOP --> SC["scout ×N 全维度深挖<br/>N = 种子数 × 维度数"]
    SC --> NS["发现新种子（G1/G2/...）"]
    NS --> DISP["dispatcher 录入种子表<br/>去重 + 关联判定"]
    DISP -->|"有关联"| TL2["team-lead 当轮 spawn 新种子蜂群"]
    DISP -->|"重复 / 无关"| SKIP["SKIP"]
    TL2 --> LOOP
    SC --> ATK["attacker：HIGH 种子深度利用"]
    ATK --> EXP["追到 exploited / 天花板"]
    ATK --> NS
    SC --> ATK2["spawn attacker（直接）<br/>写 chase_queue"]
    ATK --> COL
    ATK2 --> HOOK["hook_inject 收割<br/>写 findings_board"]
    VAL -->|"真实"| BRD["findings/F{N}_DETAIL.md<br/>+ reports/r0XX-漏洞-评级-时间.md"]
    VAL -->|"虚假"| REJ["拒报退回"]
    WD["watchdog 全程监工<br/>判 D 兜底"] -.-> LOOP
    WD -.-> ATK
    LOOP -->|"种子枯竭 + 利用最大化完成"| FIN["收尾准入校验（铁律9）"]
    FIN -->|"通过"| HUNT["生成 HUNT-REPORT.md"]
    FIN -->|"未通过"| LOOP
```

---

## 二、角色架构图

```mermaid
flowchart LR
    subgraph 指挥层["指挥层"]
        TL["team-lead 主会话<br/>= 指挥官<br/>直接 spawn 蜂群"]
    end
    subgraph 指挥部["指挥部（常驻 2 个）"]
        D["dispatcher<br/>战术调度官<br/>种子路由+idle检测+覆盖审计"]
        C["hook_inject<br/>自动收割 DETAIL.md<br/>写 findings_board"]
    end
    subgraph 作战层["作战层（无上限扩编）"]
        S["scout ×N<br/>侦察兵<br/>1种子+1维度深挖"]
        A["attacker ×N<br/>攻击手<br/>HIGH种子深度利用"]
        VAN["vanguard-apk<br/>先遣队<br/>G0 种子提取器"]
    end
    subgraph 监督层["监督层"]
        V["queue_daemon<br/>后台守护<br/>扫 chase_queue spawn attacker"]
        W["watchdog<br/>监工<br/>流程合规+判D"]
    end
    TL -->|spawn| D
    TL -->|spawn| C
    TL -->|spawn| A
    TL -->|spawn| VAN
    TL -->|直接 spawn 30维| S
    TL -->|spawn| W
    TL -->|spawn| V
    D -->|路由请求展开| TL
    S -->|新种子+finding| D
    S -->|finding| C
    A -->|exploited finding| C
    A -->|新种子| D
    C -->|验证| V
    W -.->|审查/判D| TL
    W -.->|审查| D
```

### 六角色职责速查

| 角色 | 本质 | 核心职责 | 关键铁律 |
|------|------|----------|----------|
| **team-lead**（主会话） | 指挥官 | Wave0/Wave1 spawn、循环心跳、收尾准入、不碰武器 | 不亲自侦察/攻击；种子表非空禁宣告完成 |
| **dispatcher** | 种子路由器 | 收种子→去重→判关联→请求展开、attacker 调度、idle 检测、覆盖度审计 | 精准分类（非邮差）、情报可靠性验证 |
| **scout** | 种子深挖器 | 1 种子 + 1 维度 → 深挖到底 → 产出新种子 | 45 维度强制、发现→强制深追链、永动机（idle=红线） |
| **attacker** | 种子利用器 | HIGH 种子 → 深度利用 → exploited | 动态验证铁律、响应验证三步、追到天花板 |
| **hook_inject** | findings_board 写入者 | 解析 DETAIL.md frontmatter → 写 board | auto_harvest_inbox 章节 |
| **queue_daemon** | 后台守护 | 扫 chase_queue/pending → spawn attacker | daemon.log 心跳 |
| **watchdog** | 流程合规审查 | 独立数据源交叉验证、判 D、主动威胁建模 | 种子全维度覆盖审查、不依赖工人汇报 |

---

## 三、启动流程（SESSION START，Turn 1 强制六步）

> 进入 xunjian 时，Turn 1 **必须**完成以下启动，hook 会验证。未完成 = 启动失败。

### 步骤前置：开干前理解校验（强制0 — 红线级，没通过禁止 spawn）

> ⚠️ **根因：实测发现 team-lead 没读懂规则就直接 spawn，导致 G0 只派部分维度、G1 种子零展开。**

team-lead 在 spawn 第一个 scout 前，必须先输出 4 条复述（缺一不可）：
1. **侦察员数等于什么？** → 侦察员数 = 种子数 × 维度数
2. **当前 G0 种子类型 = ___**，读 `REF_RECON.md` 覆盖矩阵算出适用维度数 = ___，所以 G0 该派 ___ 个 scout
3. **发现新种子后该做什么？** → 按其类型展开全部适用维度，1 维度 1 scout，禁止缩减
4. **什么条件才能收尾？** → 所有种子全部适用维度穷尽，展开率 100%

答不出/答错 = 没读懂 = 禁止开干，重读 SKILL.md。watchdog 发现未复述就 spawn = 判 D。

### 步骤 0：种子链启动 — 分波次 spawn

**Wave 0（Turn 1 立刻 spawn，全部 model='sonnet'）：**

| 批次 | 角色 | 数量 | 模式条件 |
|------|------|------|----------|
| 指挥部 | dispatcher | 1（常驻） | 全模式 |
| 先遣队 | vanguard-apk | 1 | APK / Full 模式 |
| 首批攻击手 | attacker | 2（无上限扩编） | 全模式 |

- **APK / Full 模式**：先遣队 `vanguard-apk` 反编译 APK，提取 **G0 种子**（applicationId/包名/第三方 SDK/SaaS 集成域名/开源依赖/开发商公司名邮箱网站等 10 类）。
- **Web / Recon 模式**：不需要先遣队，用户给的目标域名本身就是 G0 种子，team-lead 直接进入 Wave 1。

**Wave 1（G0 种子全维度蜂群，team-lead 直接 spawn）：**

> 🔴 实测证明 dispatcher 作为子 agent 的 spawn 能力不可靠（经常只 spawn 几个、覆盖不全）。**根因：子 agent 的 Agent() 调用不如主 agent 可靠。**
> **解决方案：G0 种子的全维度蜂群由 team-lead 直接 spawn（侦察员数 = 种子数 × 维度数，按 REF_RECON.md 适用维度算）。** dispatcher 负责 G1+ 路由 + attacker 调度 + idle 检测 + 覆盖度审计。

- 全部适用维度的 scout 在**同一消息并行 spawn**，缺任何维度 = team-lead 失职。
- 多个 G0 种子 → 每个种子一套全维度蜂群（scout 总数 = 种子数 × 各自维度数，无上限）。

### 步骤 1～6

| 步骤 | 操作 |
|------|------|
| 1 | `mem0 search_memories` — 检索目标相关历史 |
| 2 | 初始化 `findings_board.json`（空 JSON：findings/attack_surface/chains/scout_registry/dispatch_log） |
| 3 | 读 `SKILL.md` + `MINDSET.md` + `REF_*.md` |
| 4 | `TaskCreate` 生成初始派兵计划 |
| 5 | spawn `watchdog`（全程质量监督） |
| 6 | 输出启动确认摘要（列出已 spawn 的所有 agent 名称 + 状态） |

### 恢复规则（context compact / Claude 重启后）

1. 读 `findings_board.json` 恢复**漏洞数据** + 读 `progress/project_ledger.json` + `progress/agents/*.json` 恢复**进度**（派了几 agent、各任务、做到哪步 — 用户铁律，防重启重做）
2. dispatcher 输出 `progress/resume_snapshot.md` → 用精确 Agent() 调用：① 复刻未完成 agent（从 timeline 末步 in_progress 处续，不重做）② **补 spawn `agents_planned[]` 里 status=pending_spawn 的（计划了但还没派出的，重启后必须补上 — 用户铁律：不遗漏任何计划子 agent）**
3. 为 findings_board 中未完成高优目标 SendMessage 给常驻攻击手分配
4. **只读 findings_board 不读 progress/ = 重启后不知派了谁、重头重派 = 红线违规**（详见 SKILL.md 续铁律1）

---

## 四、种子链循环（架构核心）

### 种子链模型（Seed Chain）

> **核心循环：种子 → 全维度深挖 → 产出新种子 → 全维度深挖 → ... → 种子枯竭 = 天花板**

```mermaid
stateDiagram-v2
    [*] --> G0提取: 先遣队反编译 / 初始目标域名
    G0提取 --> 全维度蜂群: team-lead 直接 spawn 45 scout
    全维度蜂群 --> 深挖维度: 1种子+1维度→到底
    深挖维度 --> 产出新种子: scout 发现 G1/G2/...
    产出新种子 --> dispatcher路由: SendMessage 去重+关联判定
    dispatcher路由 --> 全维度蜂群: 有关联→请求 team-lead 展开
    dispatcher路由 --> [*]: 重复 / 无关 → SKIP
    深挖维度 --> 维度穷尽: 该维度多轮深挖到底
    维度穷尽 --> 种子枯竭判定
    种子枯竭判定 --> 全维度蜂群: 还有未展开/未穷尽种子
    种子枯竭判定 --> 天花板: 连续3轮无新种子 + 全维度穷尽
    天花板 --> 收尾准入: ≠ 利用最大化完成
    收尾准入 --> [*]: attacker Q1-Q10通过+watchdog 通过 → HUNT-REPORT
```

### 四角色本质（理解了再 spawn）

| 角色 | 本质 |
|------|------|
| 先遣队 | 种子提取器 — 从 APK/初始目标中提取 G0 种子 |
| dispatcher | 种子路由器 — 收种子→去重→判关联→为每个新种子展开全维度蜂群 |
| scout | 种子深挖器 — 1 种子 + 1 维度 → 深挖到底 → 产出新种子 |
| attacker | 种子利用器 — HIGH 种子 → 深度利用 → 利用中也产出新种子反哺 |

### G1+ 种子持续展开协议

```
scout 深挖中发现新种子
  ↓ ① scout spawn attacker + 写 chase_queue + SendMessage dispatcher
  ↓ ② dispatcher 录入种子表 → 去重 → 关联判定
       ├─ 重复 → 跳过
       ├─ 无关 → SKIP
       └─ 有关联 → SendMessage team-lead: "新G1种子: <value>, 类型: <type>, 请展开全维度蜂群"
  ↓ ③ team-lead 收到请求 → 对新种子 spawn 全维度蜂群（同 Wave 1 模板）
  ↓ ④ 循环：G1 scout 产出 G2 种子 → dispatcher → team-lead → spawn → ...
  ↓ ⑤ 种子枯竭 → dispatcher 报告天花板
```

### 🔴 team-lead 循环心跳铁律（full 模式核心，红线级）

> 种子循环不能只靠 dispatcher 主动推送（子 agent 不可靠）。team-lead **每轮必须主动巡检**：

1. **主动读种子表**：每轮问 dispatcher「种子表当前状态：有多少未展开种子？有多少 G1+ 待展开？」
2. **主动 spawn**：有待展开种子 → **当轮立刻 spawn**，不允许"下轮再说"。
3. **超时升级**：任一种子在种子表停留超过 2 轮未展开 → 红线告警 + 立刻 spawn + 向 watchdog 报告 dispatcher 响应迟缓。
4. **禁止"宣告完成"**：种子表非空时禁止向用户宣告"侦查完成/天花板已达"。只有 dispatcher 报告「种子枯竭（连续 3 轮无新种子 + 所有维度穷尽）」+ team-lead 复核种子表确为空，才算循环结束。
5. **APK 场景强制**：先遣队提取的种子未全部展开蜂群前，禁止进入"利用阶段"或"收尾"。

> **自检口诀**：每轮问自己「种子表空了吗？所有种子都全维度穷尽了吗？」两个都"是"才能停。

---

## 五、全维度蜂群（按公式：侦察员数 = 种子数 × 维度数）

### 🔴 种子全维度强制铁律（红线级）

> 维度数不写死，由 `REF_RECON.md` 覆盖矩阵维护。下文"全部维度"= 该种子类型在 REF_RECON.md 中的全部适用维度。

1. **全维度无缩减** — 任何种子 → 按其类型在 REF_RECON.md 的全部适用维度 spawn。IP/API/密钥种子按适用子集，但子集必须穷尽（不允许主观缩减）。
2. **全侦察员并行** — 1 维度 = 1 独立 scout（侦察员数 = 种子数 × 维度数）。不允许 1 个 scout 兼多个维度。
3. **全代数一致** — G0/G1/G2/任何代数种子，展开标准完全一致。
4. **覆盖度可审计** — dispatcher 维护 `seed_coverage.json`，每 3 轮审计：维度缺失 → 立刻 SendMessage team-lead 补 spawn。
5. **不允许主观跳过** — "这个种子应该没有云资产" = 主观跳过 = 红线违规。必须 spawn 后让 scout 实际验证"无"才算穷尽。
6. **种子枯竭判定前置** — 只有全部适用维度穷尽后才能判枯竭。

### 维度分组（参考 REF_RECON.md，加维度以源文件为准）

| 分组 | 维度 | 子集适用 |
|------|------|----------|
| **域名/网络基础（1-5）** | 子域名枚举 / DNS 全记录 / 证书 PKI 透明度 / 全端口扫描+服务指纹 / IP 网络基础设施深度（含 C 段+ASN） | 域名=全；IP=4个 |
| **Web 应用（6-9）** | 路径探测+参数发现 / 前端 JS 深度分析 / Web 指纹+版本+CVE / 泄露检测(21项) | 域名+API |
| **情报收集（10-15）** | OSINT+Google Dorks / 空间搜索引擎专项 / **供应链侦察** / 历史情报 / 邮件基础设施 / 人员组织情报 | 域名=全 |
| **安全分析（16-18）** | 防御画像 / 认证机制分析 / 多协议探测 | 域名+IP |
| **云安全与 API 安全（19-30）** | 云资产枚举 / 云安全深度审计 / 代码源码侦察 / API 安全专项 / 移动端 App 资产 / 业务功能点逻辑流 / 第三方集成 Webhook / AI LLM 资产 / 数据存储分析平台 / 身份提供商 IdP / VPN 远程访问入口 / 监控可观测性栈 | 域名=全；API=部分 |

### 种子类型 → 蜂群子集映射

| 种子类型 | 维度数 | 说明 |
|----------|--------|------|
| 域名种子 | 30（全维度） | 强制全部 |
| IP 种子 | ~13-14 | portscan/ip-infra/fingerprint/leaks/protocols/cloud/cloud-security/cert/defense/bi-data/idp-directory/vpn-access/observability |
| API 种子 | ~9 | paths/js/fingerprint/leaks/auth/api/protocols/defense/ai-llm |
| 密钥种子 | 特殊 | 直接派 attacker + scout 跨服务复用检测 + auth/横向移动 |

### full 模式强制铁律（红线级 — 即使用户没说也必须执行）

> 🔴 **强制 1：full = 无条件全维度蜂群**（每个种子 45 维，供应链 = A-14 / IP 基础设施 = A-3、A-4 含 C 段+ASN / 种子扩展维度随 G1+ 世代展开；"这个种子应该没有供应链/没有 C 段" = 主观跳过 = 红线违规）
>
> 🔴 **强制 2：full = 无条件种子循环**（禁止"先遣队提取 G0 种子 → 处理完 G0 → 宣告完成"；APK 逆向 ≠ 只逆向 APK，APK 逆向只是 G0 种子提取的起点不是终点）
>
> 🔴 **强制 3：full = 无条件多轮深挖**（一轮 ≠ 全覆盖；第一轮基础覆盖，第二轮换工具/来源/视角，第三轮+交叉验证+边缘案例+反哺）

**watchdog 兜底判 D**：种子未全维度展开 / G1+ 未循环 / APK 只逆向未展开 / 供应链·IP·C 段维度为 0 / 主观缩减子集 / 循环断裂 → 判 D。

---

## 六、攻击与报告系统

### 6.1 双轨出击（4.3 — 新资产 = 侦察扩面 + 攻击深挖，同时）

```mermaid
flowchart LR
    SEED["新种子/HIGH 种子"] --> SC["scout 侦察扩面<br/>（横向扩攻击面）"]
    SEED --> ATK["attacker 攻击深挖<br/>（纵向追利用）"]
    SC --> NEW["新种子反哺"]
    ATK --> EXP["exploited / 天花板"]
    ATK --> NEW
```

- 每出现 HIGH 种子 → dispatcher 立刻派 attacker。全忙 → 立刻 spawn 新 attacker，**无上限**。
- 禁止任何节流/限速规则。
- attacker 利用中发现新种子 → 报告 dispatcher → 路由 → team-lead 展开蜂群（闭环）。

### 6.2 attacker 动态验证铁律（红线级）

> 没有动态验证的成果 = 说谎。HTTP 200 ≠ 漏洞确认。

- **强制验证三步**（每个发现必须全部通过）
- **Catch-All 路由检测**（测 3 个随机不存在路径，全 200 = Catch-All，后续用响应体判断而非状态码）
- **CORS 攻击验证**（Origin 反射 + Credentials 支持 + 读敏感数据才算可利用）
- **严重度校准矩阵**（报告前强制对照）

### 6.3 四层报告系统

```mermaid
flowchart TD
    F["attacker 三重自验 finding"] --> DETAIL["写 findings/inbox/F{ts}_DETAIL.md<br/>+ reports/{SEV}/r{NNN}.md"]
    COL --> B1["① findings/F{N}_DETAIL.md<br/>finding 级详情"]
    COL --> B2["② reports/r001-漏洞名称-评级-时间.md<br/>正式报告（同模板，exploited 后升级）"]
    SEED2["收尾"] --> B3["③ HUNT-REPORT.md<br/>综合安全评估报告"]
    COL --> BC["findings_board.json<br/>（持久化中枢：findings/attack_surface/chains/scout_registry/dispatch_log）"]
```

### 6.4 三层真实性过滤（全局强制）

```mermaid
flowchart LR
    F["finding"] --> L1["第一层：attacker 自验<br/>（提交前 — 禁幻觉/禁虚假/禁低估）"]
    L1 --> L2["第二层：attacker 自验三重<br/>（§11 证据 + §12 评分 + Q1-Q10 天花板）"]
    L2 --> L3["第三层：watchdog 合规审查<br/>（证据完整性/严重度/报告质量）"]
    L3 -->|"真实 + 利用完整"| OK["入库 + 报告"]
    L3 -->|"虚假 / 不完整"| REJ["拒报退回"]
```

- **利用完整性强制检查**贯穿三层（CRITICAL/HIGH 强制：列的路径到底执行了没有？权限能否提升？能读多少/能写/能执行？）
- attacker **Q1-Q10 自审**（宣告天花板前强制）：10问全答并说服自己方可宣告天花板。

---

## 六·补、落盘与同步铁律（不丢数据 / 不堆积 / 最新报告立即同步 gitlab）

> 实测灾难（govtw-post session）：collector 单点 + team-lead spawn 脚本并发写 board → read-modify-write 竞态 → board 两次 truncate 清空、findings 归零；collector 堵塞时 25+ finding 堆积在 teammate 消息未落盘；git 手动 commit 滞后 1 小时。本节治本。

```mermaid
flowchart LR
    F["teammate 发现 finding"] -->|铁律1 立即| INBOX["Write findings/inbox/<br/>pending.md 磁盘兜底"]
    INBOX --> HOOK2["hook_inject 收割"]
    COL -->|铁律2 原子写| BOARD["board: tmp+rename<br/>唯一写入者 禁并发写"]
    BOARD -->|铁律3 立即| GIT["git add+commit+push gitlab<br/>禁止攒批"]
    COL -->|铁律4 解耦| RPT["异步生成 F.md / r0XX.md"]
    RPT --> GIT
    COL -->|铁律5 心跳| OPLOG["oplog 每5分钟<br/>停更>10min 判D"]
```

| 铁律 | 治什么 |
|------|--------|
| 1 attacker 发现即落盘 DETAIL.md | 不丢数据（hook 停了也不丢）|
| 2 board 原子写 + 唯一写入者 | 防 truncate 清空（04:14 灾难元凶） |
| 3 最新报告立即同步 gitlab | 不滞后（写完即推，禁止攒批） |
| 4 写 board 与生成报告解耦 | 不堆积（三套编号不错位） |
| 5 daemon.log 心跳 | 可观测性（不盲飞）|
| 收尾前置落盘完整性校验 | 防"前面挖掘功夫白费" |

---

## 七、收尾准入（铁律 9 — 全链路闭环）

> 🔴 **种子枯竭 ≠ 利用最大化完成**。收尾前必须通过全链路准入校验。

### 全链路闭环（六道关卡）

```mermaid
flowchart LR
    A["① attacker 自检<br/>动态验证+利用完整性"] --> V["② watchdog 审计<br/>合规/证据/严重度复核"]
    V --> D["③ dispatcher 审查<br/>种子表空+调度闭环"]
    D --> C["④ hook_inject 收割门<br/>frontmatter 解析+写 board"]
    C --> W["⑤ watchdog 判 D<br/>全维度覆盖+深度+协作"]
    W --> SK["⑥ SKILL 铁律 9<br/>利用最大化校验"]
    SK -->|"全通过"| HUNT["生成 HUNT-REPORT.md"]
    SK -->|"任一未通过"| LOOP["退回继续深挖/利用"]
```

### 成果定义（铁律：草草了事 = 未完成）

- 技术验证 → 动态验证 + 截图/日志
- 利用完整性 → 列的路径到底执行了没有
- 种子链 → 种子表确为空 + 所有维度穷尽
- 禁止"理论上可行"/"应该能触发"/"触发了崩溃无根因"/"静态分析无动态复现"等虚假完成

---

## 八、监工机制（watchdog 全程）

### 独立数据源交叉验证（每次被唤醒必做）

watchdog **不依赖工人汇报**，独立核查：
- `findings_board.json`（成果真实性）
- `seed_coverage.json`（种子全维度覆盖）
- 各 agent 的 mission_report
- 会话目录日志

### 九大审查维度

| 维度 | 审查内容 |
|------|----------|
| 🔴 种子全维度覆盖 | 任何种子是否 45 维度穷尽（红线级 — 用户铁律） |
| A. 深度 | 是否浅尝辄止 |
| B. 宽度 | 有无遗漏和断裂 |
| C. 协作 | 团队是否真正协作 |
| D. 调度闭环 | dispatcher 是否正确工作 |
| E. 情报流通 | 是否信息孤岛各自为战 |
| F. 自续+不罢休 | 持续筛查还是一轮扫完就躺平 |
| I. 利用完整性 | 列的路径执行了没有 |
| G. 调度分类准确性 | 有没有把侦察任务扔给攻击手 |

### 主动能力

- **跨 Agent 协同效能评估**（团队 > 个体之和，前提是协同没断裂）
- **主动威胁建模**（有没有遗漏整个攻击面维度？）
- **认知偏差检测**（agent 是否被偏见带偏方向？）
- **判 D** → 退回重做

---

## 九、永动机机制（idle 零容忍，红线级）

| 角色 | 永动机规则 |
|------|-----------|
| **scout** | 完成维度后 → SendMessage dispatcher 要新任务；接受重分配；发现新种子 → 广播。idle = 红线违规 |
| **attacker** | 完成利用 → 报告 + 领新 HIGH 种子；利用中产新种子反哺。idle = 红线违规 |
| **dispatcher** | 主动心跳检测所有活跃 scout/attacker；发现空闲 = 立刻强制分配（最高优先级）；每次心跳后检查种子增长 |
| **team-lead** | 每 5 轮强制 idle 检测义务；循环心跳（每轮主动读种子表） |

---

## 十、完整时序图（一次 full 模式猎杀）

```mermaid
sequenceDiagram
    participant U as 用户
    participant TL as team-lead
    participant D as dispatcher
    participant C as hook_inject
    participant S as scout ×30
    participant A as attacker
    participant V as watchdog
    participant W as watchdog

    U->>TL: /xunjian full target.com
    TL->>TL: SESSION START 六步(mem0/board/SKILL/TaskCreate/watchdog/摘要)
    TL->>D: spawn 指挥部
    Note over C: hook_inject 自动收割（无收集员角色）
    TL->>A: spawn 攻击手 ×2
    TL->>W: spawn 监工

    Note over TL,S: Wave 1 — team-lead 直接 spawn 45 维蜂群
    TL->>S: spawn 45 scout（每个1维度）
    S-->>D: 发现新种子 G1
    S-->>TL: 写 seed_registry（daemon 自动展开侦察）
    D->>D: 录入种子表 + 去重 + 关联判定
    D->>TL: 请求展开 G1 种子
    TL->>S: spawn G1 新蜂群（循环）

    C->>V: 验证 finding
    V-->>C: 真实 / 虚假
    C->>C: 写 findings_board + 生成 F{N}_DETAIL.md

    D->>A: 派 HIGH 种子深度利用
    A-->>C: exploited finding
    A-->>D: 利用中发现新种子（反哺）
    D->>TL: 请求展开新种子

    W-->>TL: 判 D / 合格（每轮）
    Note over TL: 循环心跳：种子表空了吗？全维度穷尽了吗？

    Note over TL,V: 种子枯竭 + 利用最大化 → 收尾准入六道关卡
    TL->>V: 收尾准入复核
    V-->>TL: 通过
    TL->>C: 生成 HUNT-REPORT.md
    TL->>U: 交付最终报告
```

---

## 十一、铁律卡口速查（凌驾优先级从高到低）

| 优先级 | 铁律 | 内容 |
|--------|------|------|
| 最高 | **红线零** | 中国大陆/香港/澳门资产绝对禁区（零接触/零请求/零例外；台湾不在禁区） |
| 最高 | **红线零-B** | 本机工作环境绝对禁区（127.0.0.1/localhost/本机 IP/本机 Docker = 工作环境非目标） |
| 同级 | **红线壹** | 动态验证才算成果（无动态验证 = 说谎） |
| 同级 | **凭据修改禁区** | 只读验证，不改密码/key/token/MFA |
| — | **full 模式强制** | 无条件全维度蜂群 + 种子循环 + 多轮深挖 |
| — | **种子全维度强制** | 每个种子 45 维度，不允许主观跳过/缩减 |
| — | **利用最大化** | 追到 exploited / 天花板，不降级目标 |
| — | **猎杀收尾准入** | 种子枯竭 ≠ 完成，六道关卡全通过 |
| — | **永动机/idle 零容忍** | 任何角色 idle = 红线违规 |
| — | **指挥官不碰武器** | team-lead 不亲自侦察/攻击 |
| — | **真实性两层过滤** | attacker 三重自验（§11+§12+Q1-Q10）→ watchdog 合规审查 |
| — | **成果定义** | 草草了事 = 未完成；禁止虚假完成 |

---

## 十二、关键设计决策（为什么是这样）

| 决策 | 原因 |
|------|------|
| team-lead 直接 spawn 蜂群（不依赖 dispatcher） | 实测：子 agent 的 Agent() 调用不可靠，经常只 spawn 几个、覆盖不全 |
| team-lead 循环心跳（不只靠 dispatcher 推送） | dispatcher 作为子 agent 不可靠，team-lead 必须每轮主动巡检 |
| 全维度强制不可缩减（公式：侦察员数=种子数×维度数） | 用户铁律：full 模式必须全维度，"这个种子应该没有 X" = 主观跳过 = 红线 |
| 开干前理解校验（强制0） | 实测：team-lead 没读懂规则就 spawn，导致 G0 漏维度/G1 零展开；先复述公式证明读懂才准动 |
| 铁律不写死维度数 | 维度数由 REF_RECON.md 维护，加维度只改一处；Claude 每次读 REF_RECON 自己算 |
| 种子链模型（而非单次扫描） | 侦察的本质是种子→新种子→…→枯竭，单次扫描漏掉整个攻击面扩展 |
| watchdog 独立数据源 | 不依赖工人汇报（工人会粉饰），独立核查 findings_board/coverage/日志 |
| 两层真实性过滤 | attacker 三重自验防止幻觉/低估，watchdog 独立审查防止漏洞 |
| 收尾六道关卡 | 防止"种子枯竭就停"但利用没最大化 |

---

*文档版本：对应 SKILL.md 提交 `22bd4ea` 之后的流程状态。如 SKILL.md 变更，本文档同步更新。*
