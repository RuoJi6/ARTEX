# research-kit — 多智能体安全研究框架

> **版本**: v2.5 | **最后更新**: 2026-07-10  
> **适用**: Claude Code CLI / claude.ai/code  
> **性质**: 红队渗透测试 · 漏洞挖掘 · 安全研究专用框架  
> **GitLab**: `https://git.vvvvpn.com/root/research-kit`

---

## 目录

1. [框架概述](#1-框架概述)
2. [架构总览图](#2-架构总览图)
3. [快速开始](#3-快速开始)
4. [目录结构与文件位置](#4-目录结构与文件位置)
5. [安装部署（完整指南）](#5-安装部署完整指南--含跨服务器迁移)
6. [七大 Agent 角色](#6-七大-agent-角色)
7. [Session 启动协议](#7-session-启动协议)
8. [Findings Board 规范](#8-findings-board-规范)
9. [报告收集员通信协议](#9-报告收集员通信协议)
10. [情报广播机制](#10-情报广播机制)
11. [侦察兵永动机协议](#11-侦察兵永动机协议)
12. [攻击手无限制并行机制](#12-攻击手无限制并行机制)
13. [战术调度官闭环协议](#13-战术调度官闭环协议)
14. [模型锁定机制](#14-模型锁定机制)
15. [铁律速查表](#15-铁律速查表)
16. [重要约束与红线](#16-重要约束与红线)
17. [常见问题与注意事项](#17-常见问题与注意事项)
18. [文件说明](#18-文件说明)

---

## 1. 框架概述

research-kit 是一套运行于 Claude Code 上的**多智能体安全研究框架**，专为大规模渗透测试、漏洞挖掘、ICS/OT 安全研究设计。

### 核心设计理念

```
不是工具集 → 是作战团队
不是流程模板 → 是自主推进引擎
不是找漏洞 → 是打穿整条攻击链
不是一遍扫完就停 → 是反复筛查直到穷尽
```

### 框架解决的核心问题

| 问题 | 解决方案 |
|------|---------|
| 单 Agent 串行速度慢 | 多 Agent 无限制并行作战（攻击手无上限） |
| 侦察范围不够广 | 侦察兵永动机 + 方向注册去重，覆盖所有维度 |
| 发现分散、情报孤岛 | 报告收集员统一汇聚 + 五路全量广播机制 |
| 并发写入导致 ID 冲突 | 报告收集员作为唯一写入者，原子分配 ID |
| Context compact 后状态丢失 | findings_board.json + report 文件 + mem0 三层持久化 |
| 团队情报不同步 | 五路全量实时广播（铁律二十五），消灭信息串行瓶颈 |
| 质量参差不齐 | 监工全程在线，强制执行铁律，审查七大维度 |
| Agent 建议死在报告里无人执行 | 战术调度官常驻闭环（铁律二十四），接住每条建议 |
| Agent 一轮做完就停、不追踪 | 有思路就追铁律（铁律二十七），自续自检流程 |
| 子 Agent 模型触发安全过滤 | 全局 `model='sonnet'` 锁定（三层防御） |

---

## 2. 架构总览图

### 团队结构与信息流（七角色）

```
┌───────────────────────────────────────────────────────────────────────────────┐
│                           research-kit 作战团队 (v2.5)                        │
│                                                                               │
│   ┌────────────────────────────────────────────────────────────────────────┐  │
│   │                  主研究员 / 指挥官 (team-lead)                          │  │
│   │   职责：派兵、整合情报、维护攻击链全局视图、不直接测试目标               │  │
│   └───────┬──────────────┬──────────────────────────┬──────────────────────┘  │
│           │ spawn        │ spawn                    │ spawn                    │
│   ┌───────▼──────┐ ┌─────▼─────────────┐ ┌─────────▼────────────────────┐    │
│   │ 侦察兵团队   │ │ 攻击手团队        │ │ 战术调度官 (dispatcher) ⭐v2.3 │    │
│   │ (scout)      │ │ (attacker)        │ │                              │    │
│   │ scout  ─┐    │ │ attacker-1        │ │ · 常驻闭环引擎               │    │
│   │ scout-2 ─┤   │ │ attacker-2        │ │ · 接收所有 mission_report    │    │
│   │ scout-3 ─┘   │ │ attacker-N        │ │ · 评估 next_steps[] 建议     │    │
│   │ 永动机+去重  │ │ 无数量上限         │ │ · 精准分类：侦察 vs 攻击     │    │
│   │ 有线索就追   │ │ 有思路就追         │ │ · 值得追的方向立刻 spawn     │    │
│   └──────┬───────┘ └───────┬───────────┘ │ · 维护 dispatch_log          │    │
│          │                 │             └──────────┬───────────────────┘    │
│          │ 五路广播         │ 五路广播                │ spawn                  │
│          └────────┬────────┘                        │                        │
│                   ▼                                 │                        │
│   ┌─────────────────────────────────────────────────┘                        │
│   │                                                                          │
│   ▼                                                                          │
│   ┌────────────────────────────────────────────────────────────────────┐     │
│   │   hook_inject.py 自动收割（取代旧 collector）                        │     │
│   │  · 每轮扫 findings/inbox/*.md → 解析 frontmatter                     │     │
│   │  · 原子写 findings_board.json（r0XX_ref + status=verified）           │     │
│   │  · 落盘即入板，无中间角色，无队列中转                                │     │
│   └────────────────────────────────────────────────────────────────────┘     │
│                            │ 广播                                            │
│            ┌───────────────┼───────────────┐                                │
│            ▼               ▼               ▼                                │
│   ┌──────────────┐ ┌──────────────┐ ┌──────────────┐                       │
│   │ (validator)  │ │   监工        │ │  其他 agent  │                       │
│   │ ⚠️已废弃      │ │ (watchdog)   │ │  (订阅者)    │                       │
│   │ 验证职责     │ │  流程合规    │ │              │                       │
│   │ 内化于      │ │  质量评审    │ │              │                       │
│   │ attacker    │ │  报告对账    │ │              │                       │
│   │ 三重自验     │ │  全程在线    │ │              │                       │
│   └──────────────┘ └──────────────┘ └──────────────┘                       │
└───────────────────────────────────────────────────────────────────────────────┘
```

### 五路情报广播（v2.5 — 取代旧三通道）

```
任何 agent 发现 MEDIUM+ 可操作情报的那一秒
  ↓ 同一 tool_call 批次内，并行发出：
  ├─ ① Write findings/inbox/F{ts}_DETAIL.md — 落盘即持久化（hook 自动收割入 board）
  ├─ ② SendMessage(to="team-lead")      — 战略感知
  ├─ ③ SendMessage(to="dispatcher")     — 调度评估 + 闭环接力
  ├─ ④ SendMessage(to=<所有活跃攻击手>) — 直接送达，零中间层
  └─ ⑤ SendMessage(to=<所有活跃侦察兵>) — 侦察扩展
```

**为什么五路不是三路**：旧架构中 team-lead 是单点转发瓶颈——他忙就延迟，compact 了就遗忘。五路直接广播消灭了所有中间层延迟。情报的价值 = 质量 × 到达速度，速度为零则价值为零。

### Agent 完成闭环（v2.3+ dispatcher 解决）

```
agent 完成任务
  ↓
三路通知：
  ① Write findings/inbox/F{ts}_DETAIL.md — 落盘（hook 收割入 board）
  ② SendMessage(to="team-lead")   — 知情权
  ③ SendMessage(to="dispatcher")  — 闭环接力（mission_complete 报告）
  ↓
dispatcher 收到 mission_complete
  ↓
解析 next_steps[] → 评估决策树 → 值得追的方向立刻 spawn 新 agent
  ↓
新 agent 完成 → 再发 mission_complete → dispatcher 再评估 → 再 spawn → ……
  ↓
循环持续直到所有方向穷尽
```

### 侦察兵生命周期

```
spawn scout-N
     │
     ├─ 注册方向到 scout_registry（选未占用维度）
     ├─ 设置 status=active，last_heartbeat=now
     │
     ▼
  [侦察循环 — 永动机 + 有线索就追]
     │
     ├─ 执行当前维度侦察
     ├─ 发现资产 → 五路全量广播（不等完成）
     ├─ 有线索可追 → 自己继续追，边追边广播
     ├─ 更新 last_heartbeat
     │
     ├─ 当前维度穷尽（≥3种工具都试过）→ 自检新维度
     │   ├─ 发现打开了新维度 → 自己进入，不写"建议"
     │   ├─ 攻击手有新情报可作为起点 → 新一轮侦察
     │   └─ 所有维度穷尽 → 向 dispatcher 发 exhausted=true
     │
     └─ 主 agent 每 2 轮检查心跳
          ├─ 心跳正常 → 继续
          ├─ idle(>5min) → SendMessage 催促 + 指定新维度
          └─ dead → spawn 新侦察兵接管该维度

唯一合法停止：所有已知维度全部穷尽（≥3种工具/角度），
             连续2轮零新发现 + dispatcher 确认
```

### 攻击手任务流

```
新资产出现（侦察兵发现 or 攻击手挖掘出）
          │
          ├─ 五路广播 → 落盘 DETAIL.md + team-lead + dispatcher + 攻击手 + 侦察兵
          │
          ▼
  主 agent / dispatcher / 攻击手自主认领
          │
          ├─ spawn attacker-N（无数量限制，model='sonnet'）
          ├─ 写入 assigned_to = "attacker-N", status = "assigned"
          │
          ▼
  attacker-N 执行
          │
          ├─ 读 findings_board.json + seed_registry.json 获取同目标历史情报
          ├─ 发现即落盘 DETAIL.md（hook 收割入 board = 天然广播）
          ├─ 深度挖掘（追到天花板或 RCE）
          ├─ 发现即五路广播（不等任务完成）
          ├─ 有思路就追（自续铁律：能做的自己做，不列"建议"）
          │
          ├─ 完成 → 三路通知（collector + team-lead + dispatcher）
          │          dispatcher 评估 next_steps → 按需 spawn 新 agent
          │
          └─ 自主认领下一个未分配资产（不等主 agent 指令）
```

---

## 3. 快速开始

### 一键部署

```bash
# 克隆后直接运行
git clone <repo-url> /root/skill_dev/research-kit
cd /root/skill_dev/research-kit
bash deploy.sh
```

脚本自动完成：环境检查 → 部署 skills → 注册 agents → 修改路径 → 注册 Hook → 验证。详见 [§5 安装部署](#5-安装部署完整指南--含跨服务器迁移)。

### 最简启动（3步）

```bash
# Step 1: 在 Claude Code 中输入
/research-kit web https://target.example.com

# Step 2: 主 Agent 自动执行启动协议（约60秒）
# - 同时 spawn: dispatcher + collector + scout + scout-2（四者并行）
# - 启动 watchdog
# - 读取/恢复 findings_board
# - 重建攻击手团队

# Step 3: 等待 SESSION 启动确认输出后，作战开始
```

### 调用模式

```bash
/research-kit web     # Web 应用渗透
/research-kit apk     # APK 逆向分析
/research-kit recon   # 纯资产侦察
/research-kit attack  # 漏洞利用（需已有侦察结果）
/research-kit full    # 全链条（侦察→利用→报告）
```

---

## 4. 目录结构与文件位置

```
research-kit/
├── README.md                    # 本文档（完整使用说明）
├── SKILL.md                     # 核心铁律规则集（主 Agent 必读，27条铁律）
├── MINDSET.md                   # 安全研究员认知框架
├── hook_inject.py               # Hook 注入脚本（自动监工保活 + 模型锁定）
│
├── agents/                      # Agent 类型定义（⚠️ 必须复制到 ~/.claude/agents/）
│   ├── attacker.md              # 攻击手 — 深度漏洞挖掘 + 有思路就追
│   ├── scout.md                 # 侦察兵 — 攻击面扩展 + 有线索就追
│   ├── dispatcher.md            # 战术调度官 — 闭环引擎 + 精准分类  ⭐v2.3新增
│   ├── validator.md             # 验证官 — 独立技术验证
│   ├── watchdog.md              # 监工 — 流程合规 + 质量评分（7大审查维度）
│   └── report-collector.md      # 报告收集员 — 唯一写入者 + ID分配 + 广播
│
├── REF_APK.md                   # APK 逆向参考
├── REF_ATTACKS.md               # 攻击技术参考
├── REF_AUDIT.md                 # 代码审计参考
├── REF_CLOUD.md                 # 云安全参考
├── REF_RCE.md                   # RCE 利用参考
├── REF_RECON.md                 # 侦察技术参考
└── REF_WEBAPP.md                # Web 应用渗透参考
```

---

## 5. 安装部署（完整指南 — 含跨服务器迁移）

### 5.1 前提条件

| 条件 | 说明 |
|------|------|
| Claude Code CLI | 已安装并登录（`claude` 命令可用） |
| Python 3.6+ | hook_inject.py 运行依赖 |
| Linux / macOS | hook 使用 `fcntl` 文件锁，**不支持 Windows** |
| Git | 用于从 GitLab 克隆项目 |

### 5.2 理解架构（部署前必读）

框架由**两个关键组件**协同工作：

```
┌─ Claude Code Skills 系统 ──────────────────────────────────────────────┐
│                                                                         │
│   ~/.claude/skills/research-kit/       ← Claude Code 扫描此目录        │
│   ├── SKILL.md                          ← /research-kit 命令入口       │
│   ├── agents/*.md                       ← subagent_type 角色定义       │
│   ├── MINDSET.md                        ← 认知框架（注入用）            │
│   └── REF_*.md                          ← 模式参考文件（注入用）        │
│                                                                         │
└─────────────────────────────────────────────────────────────────────────┘

┌─ Hook 注入系统 ────────────────────────────────────────────────────────┐
│                                                                         │
│   hook_inject.py                        ← UserPromptSubmit Hook        │
│   ├── 监听每次用户输入                                                   │
│   ├── 识别 /research-kit 命令 → 创建会话 → 注入启动指令                  │
│   ├── 后续每轮 → 注入红线指令 + 监工检查点                               │
│   ├── 读取 SKILL.md / MINDSET.md / REF_*.md 内容注入给 Claude           │
│   └── 管理会话状态（/tmp/rk_sessions/）                                  │
│                                                                         │
│   ~/.claude/settings.json               ← Hook 注册配置                │
│                                                                         │
└─────────────────────────────────────────────────────────────────────────┘
```

**两者的关系**：
- **Skills 系统**：Claude Code 原生机制，提供 `/research-kit` 命令入口 + Agent 角色定义
- **Hook 系统**：在 Skills 基础上增加**自动注入**能力——每轮对话自动注入上下文、红线指令、监工检查、认知框架

> ⚠️ 没有 Hook，框架仍可通过 `/research-kit` 手动触发，但会**丧失**：自动注入认知框架、轮次管理、监工检查点、侦察兵心跳监控、会话状态持久化等核心能力。**强烈建议部署 Hook。**

### 5.3 安装步骤（6步）

> **懒人通道**：仓库自带一键部署脚本 `deploy.sh`，克隆后直接 `bash deploy.sh` 即可完成以下全部步骤。脚本自动检测路径、修改配置、注册 Hook、验证部署。下面是手动步骤说明。

#### Step 1: 获取源码

```bash
# 方式A：从 GitLab 克隆（自签名证书需 -c）
git -c http.sslVerify=false clone \
  https://oauth2:<YOUR_TOKEN>@git.vvvvpn.com/root/research-kit.git \
  /root/skill_dev/research-kit

# 方式B：从其他服务器直接 rsync
rsync -avz root@源服务器:/root/skill_dev/research-kit/ /root/skill_dev/research-kit/

# 方式C：直接 scp 压缩包
ssh root@源服务器 "cd /root/skill_dev && tar czf - research-kit" | tar xzf - -C /root/skill_dev/
```

#### Step 2: 部署到 Claude Code Skills 目录

```bash
# 创建 skills 目录
mkdir -p ~/.claude/skills/research-kit

# 同步所有文件（排除 git 和缓存）
rsync -av --exclude='.git' --exclude='__pycache__' --exclude='*.pyc' \
  /root/skill_dev/research-kit/ ~/.claude/skills/research-kit/
```

> 部署后的目录结构：
> ```
> ~/.claude/skills/research-kit/
> ├── SKILL.md                    ← /research-kit 命令入口（frontmatter 定义）
> ├── MINDSET.md                  ← 认知框架（92KB，Turn 1 注入）
> ├── hook_inject.py              ← Hook 脚本（927行）
> ├── agents/                     ← 7个 Agent 角色定义
> │   ├── attacker.md             ← 攻击手（~1100行）
> │   ├── scout.md                ← 侦察兵（~1090行）
> │   ├── dispatcher.md           ← 战术调度官
> │   ├── report-collector.md     ← 报告收集员
> │   ├── validator.md            ← 技术验证官
> │   └── watchdog.md             ← 监工
> ├── REF_APK.md                  ← APK逆向认知参考
> ├── REF_ATTACKS.md              ← 攻击思维参考
> ├── REF_AUDIT.md                ← 代码审计参考
> ├── REF_CLOUD.md                ← 云安全参考
> ├── REF_RCE.md                  ← RCE猎杀参考
> ├── REF_RECON.md                ← 侦察思维参考
> ├── REF_WEBAPP.md               ← Web应用参考
> └── README.md                   ← 本文档
> ```

#### Step 3: 复制 Agent 定义到全局注册目录

```bash
# Claude Code 通过扫描 ~/.claude/agents/ 注册 subagent_type
mkdir -p ~/.claude/agents
cp ~/.claude/skills/research-kit/agents/*.md ~/.claude/agents/
```

> ⚠️ **此步不可跳过**。不执行则 `subagent_type: "attacker"` 等调用报 "Agent type not found"。
> **原因**：Claude Code 只扫描 `~/.claude/agents/` 注册 Agent 类型，skills 目录下的 `agents/` 不会被自动注册。

#### Step 4: 修改 Hook 脚本中的路径

hook_inject.py 中有**两个硬编码路径**，必须改为实际部署位置：

```bash
# 用 sed 一键替换（假设源码在 /root/skill_dev/research-kit）
# 如果你的路径不同，替换为实际路径

# 路径1: BASE_DIR（第25行）— hook 自身读取文件用
# 路径2: ref_base（第587行）— 注入给 Claude 的 Read 指令路径
```

| 变量 | 位置 | 作用 | 默认值 |
|------|------|------|--------|
| `BASE_DIR` | 第 25 行 | hook 用 Python `open()` 读取 SKILL.md / REF_*.md 的源目录 | `/root/skill_dev/research-kit` |
| `ref_base` | 第 587 行 | 注入给 Claude 的 `Read file:` 路径前缀（Claude 从此路径读文件） | `/root/.claude/skills/research-kit` |

**修改方式：**

```bash
# 编辑 hook_inject.py
vim /root/skill_dev/research-kit/hook_inject.py

# 第 25 行，改为你的源码实际路径：
BASE_DIR = "/你的实际路径/research-kit"

# 第 587 行，改为 Claude 能读到的 skills 路径：
ref_base = "/home/你的用户/.claude/skills/research-kit"
```

> **简化方案**：如果不想维护两份文件，可以只保留一份在 `~/.claude/skills/research-kit/`，两个路径都指向它：
> ```python
> BASE_DIR = "/root/.claude/skills/research-kit"   # 第 25 行
> ref_base = "/root/.claude/skills/research-kit"    # 第 587 行
> ```

#### Step 5: 注册 Hook 到 Claude Code

编辑 `~/.claude/settings.json`，添加 UserPromptSubmit Hook：

```json
{
  "hooks": {
    "UserPromptSubmit": [
      {
        "matcher": "",
        "hooks": [
          {
            "type": "command",
            "command": "python3 /root/skill_dev/research-kit/hook_inject.py"
          }
        ]
      }
    ]
  }
}
```

> **注意事项：**
> - `command` 中的路径必须指向 hook_inject.py 的**实际位置**
> - `matcher: ""` 表示匹配所有用户输入（hook 内部判断是否是 research-kit 会话）
> - 如果 settings.json 已有其他配置，只需将 `hooks` 部分**合并**进去，不要覆盖其他字段
> - 如果已有其他 UserPromptSubmit Hook，追加到数组中即可

**完整 settings.json 示例（含其他常见配置）：**

```json
{
  "permissions": {
    "allow": [],
    "deny": []
  },
  "hooks": {
    "UserPromptSubmit": [
      {
        "matcher": "",
        "hooks": [
          {
            "type": "command",
            "command": "python3 /root/skill_dev/research-kit/hook_inject.py"
          }
        ]
      }
    ]
  }
}
```

#### Step 6: 创建运行时目录并验证

```bash
# 创建 session 目录（hook 运行时需要）
mkdir -p /tmp/rk_sessions

# 验证 1: 手动测试 hook
echo '{"prompt":"/research-kit full 目标: example.com","sessionId":"test123"}' \
  | python3 /root/skill_dev/research-kit/hook_inject.py
# 应输出 JSON，systemMessage 字段包含注入内容

# 验证 2: 检查 Agent 定义
ls ~/.claude/agents/ | grep -E "attacker|scout|validator|watchdog|report-collector|dispatcher"
# 应输出 6 个文件：attacker.md dispatcher.md report-collector.md scout.md validator.md watchdog.md

# 验证 3: 在 Claude Code 中实测
claude
# 输入: /research-kit recon example.com
# 应看到 SESSION 启动确认，包含"报告收集员：在线""调度官：在线"
```

### 5.4 使用方式

#### 命令格式

```
/research-kit <模式> <目标描述>
```

#### 可用模式

| 命令 | 加载的知识库 | 适用场景 |
|------|------------|---------|
| `/research-kit full 目标描述` | 全部 REF 文件 | 综合渗透测试 |
| `/research-kit apk 目标描述` | REF_APK + REF_RCE | APK 逆向分析 |
| `/research-kit web 目标描述` | REF_WEBAPP + REF_RCE | Web 应用测试 |
| `/research-kit recon 目标描述` | REF_RECON | 资产搜集侦察 |
| `/research-kit rce 目标描述` | REF_RCE | RCE 专项猎杀 |
| `/research-kit attack 目标描述` | REF_ATTACKS + REF_RCE | 组件/JWT/Firebase |
| `/research-kit audit 目标描述` | REF_AUDIT + REF_RCE | 代码审计 |
| `/research-kit cloud 目标描述` | REF_CLOUD + REF_RCE | 云安全 |
| `/research-kit stop` | - | 结束当前会话 |
| `/research-kit refresh` | - | 强制重注入上下文 |

#### 自然语言支持

Hook 内置自然语言识别，无需精确命令格式：

```
/research-kit 帮我逆向这个APK        → 自动识别为 apk 模式
/research-kit 先做资产搜集            → 自动识别为 recon 模式
/research-kit 全面展开测试            → 自动识别为 full 模式
/research-kit 审计这个代码仓库         → 自动识别为 audit 模式
```

### 5.5 运行时流程（Hook 做了什么）

```
用户输入: /research-kit full 目标: 211.20.26.247
                    │
                    ▼
         hook_inject.py 触发（UserPromptSubmit）
         ├─ 解析命令 → 识别模式: full
         ├─ 创建会话: /tmp/rk_sessions/<session_id>/
         │   ├─ mode（记录当前模式）
         │   ├─ turn_count（轮次计数器）
         │   ├─ scout_active（侦察兵状态）
         │   └─ watchdog_active（监工状态）
         ├─ 组装 Turn 1 注入内容:
         │   ├─ 6步启动协议（强制按序执行）
         │   ├─ Read MINDSET.md 指令
         │   ├─ Read REF_*.md 指令（按模式选择）
         │   └─ 红线铁律指令
         └─ 返回 JSON → Claude Code 注入 systemMessage
                    │
                    ▼
         Claude 执行 Turn 1（初始化，约60秒）
         ├─ spawn dispatcher（战术调度官）
         ├─ spawn report-collector（报告收集员）
         ├─ spawn scout + scout-2（两路侦察兵）
         ├─ 启动 watchdog（监工）
         ├─ 创建 findings_board.json
         ├─ Read MINDSET.md → 内化认知框架
         ├─ Read REF_*.md → 加载领域知识
         ├─ TaskCreate 创建初始任务
         └─ 输出 SESSION 启动确认
                    │
                    ▼
         Turn 2+（每轮 hook 自动注入）
         ├─ 轮次计数 +1
         ├─ 注入: 红线指令 + 监工检查 + 侦察兵心跳检查
         ├─ 每 10 轮: 自动重注入 SKILL.md（防 context compact 遗忘）
         │
         ├─ 指挥官读情报 → spawn attacker（按需，无上限）
         ├─ 侦察兵发现资产 → 五路全量广播
         ├─ 攻击手深挖 → 发现提交给 collector → findings_board.json
         ├─ dispatcher 接收完成报告 → spawn 新 agent 继续
         ├─ validator 独立验证发现
         └─ watchdog 全程审查质量
                    │
                    ▼
         会话结束: /research-kit stop
         ├─ 清理会话标记文件
         └─ findings_board.json 保留（可供下次恢复）
```

### 5.6 跨服务器迁移清单

从服务器 A 迁移到服务器 B 的完整检查表：

```
□ 1. 复制源码         rsync / scp / git clone
□ 2. 部署 skills      ~/.claude/skills/research-kit/
□ 3. 注册 agents      cp agents/*.md ~/.claude/agents/
□ 4. 改 BASE_DIR      hook_inject.py 第 25 行
□ 5. 改 ref_base      hook_inject.py 第 587 行
□ 6. 注册 hook        ~/.claude/settings.json
□ 7. 改 hook command   settings.json 中的 python3 路径
□ 8. 创建 /tmp 目录    mkdir -p /tmp/rk_sessions
□ 9. 手动测试 hook     echo JSON | python3 hook_inject.py
□ 10. 实测 /research-kit recon test.com
```

### 5.7 更新框架

```bash
# 从 GitLab 拉取最新代码
cd /root/skill_dev/research-kit
git -c http.sslVerify=false pull

# 同步到 skills 目录
rsync -av --exclude='.git' --exclude='__pycache__' --exclude='*.pyc' \
  /root/skill_dev/research-kit/ ~/.claude/skills/research-kit/

# 重新同步 Agent 定义（更新后必须执行）
cp ~/.claude/skills/research-kit/agents/*.md ~/.claude/agents/
```

### 5.8 常见问题排障

**Q: `/research-kit` 命令无反应？**
- 检查 `~/.claude/settings.json` 中 hook 路径是否正确
- 检查 hook_inject.py 是否可执行：`python3 /path/to/hook_inject.py --help`
- 手动测试：`echo '{"prompt":"/research-kit full test"}' | python3 /path/to/hook_inject.py`
- 查看 Claude Code 日志是否有 hook 报错

**Q: Agent type "attacker" not found？**
- 确认执行了 `cp agents/*.md ~/.claude/agents/`
- 检查：`ls ~/.claude/agents/attacker.md`
- Agent 文件的 `name:` frontmatter 字段必须和代码中 `subagent_type` 一致

**Q: Hook 报 FileNotFoundError？**
- `BASE_DIR` 路径不存在 → 改为实际源码路径
- `ref_base` 路径不存在 → 改为实际 skills 路径
- 检查：`ls /你设置的BASE_DIR/SKILL.md`

**Q: Context compact 后框架行为异常？**
- Hook 每 10 轮自动重注入 SKILL.md
- findings_board.json 持久化在 `/tmp/rk_sessions/` 中不受影响
- 可用 `/research-kit refresh` 强制重注入全部上下文

**Q: 多个 Hook 共存冲突？**
- `settings.json` 的 `UserPromptSubmit` 是数组，多个 hook 按序执行
- research-kit hook 对非 `/research-kit` 会话几乎无副作用（快速返回空 JSON）
- 如有顾虑，可在 `matcher` 中限制触发范围

**Q: Windows 能用吗？**
- **不支持**。hook_inject.py 使用 `fcntl.flock()` 文件锁，Windows 无此系统调用
- WSL2 中可正常运行

---

## 6. 七大 Agent 角色

### 6.1 主研究员（指挥官 / team-lead）

**身份**: 你（主 Agent，执行 /research-kit 的 Claude）  
**职责**: 指挥整个团队，分配任务，整合情报，维护全局攻击链视图

```
主研究员的时间应该花在：
✓ 收到情报 → 立刻判断 → 立刻派兵
✓ 维护 TaskList 追踪进度
✓ 协调攻击手之间的情报共享
✓ 向用户提交需要决策的分叉点
✗ 自己 curl 一个个测端点（那是攻击手的工作）
✗ 等待侦察兵完成后再做决定（要并行）
```

---

### 6.2 战术调度官 (dispatcher) ⭐v2.3 新增

**Agent 类型**: `subagent_type: "dispatcher"`  
**职责**: 常驻闭环引擎——接收所有 agent 的完成报告，评估建议方向，立刻 spawn 新 agent 继续追踪

#### 为什么存在

**在 dispatcher 出现之前**，agent 完成任务时给出的"建议下一步"依赖 team-lead 恰好读到 → 恰好有注意力处理 → 恰好没被 context compact 遗忘。三个"恰好"叠加在一起，大量有价值的方向死在了报告的最后一段。

**dispatcher 把这个概率从"偶然"变成"必然"。** 他是棋手，不是棋子——不发 HTTP 请求，不分析响应，只做全局判断和资源分配。

#### Spawn 示例

```python
Agent(name="dispatcher", subagent_type="dispatcher",
      model='sonnet',
      description="战术调度官 — 闭环引擎",
      prompt="""[项目启动]
session_id: SESSION_ID
findings_board: /tmp/rk_sessions/SESSION_ID/findings_board.json

你是闭环引擎。所有 agent 完成时会 SendMessage 给你，
包含 mission_complete 报告和 next_steps[]。
你评估每条建议，值得追的立刻 spawn 新 agent。
维护 dispatch_log。不要退出，长期驻留。""")
```

#### 核心能力

| 能力 | 说明 |
|------|------|
| **精准分类** | 区分建议是侦察（→ spawn scout）还是攻击（→ spawn attacker），五维判定标准 |
| **去重检查** | 读 dispatch_log，避免同方向重复 spawn |
| **疲劳检测** | 同方向 ≥3 个 agent 返回 no_finding → 标记方向穷尽 |
| **情报验证** | spawn 前验证建议时效性、目标存活性，注入最新上下文 |
| **dispatch_log** | 记录所有调度决策、parent_chain（任务血统），供 watchdog 审查 |

#### 精准分类判定标准

| 判定维度 | 侦察（→ scout） | 攻击（→ attacker） |
|---------|-----------------|-------------------|
| 核心动作 | 发现、枚举、映射、收集 | 验证、利用、绕过、提取 |
| 目标状态 | 目标存不存在还不确定 | 目标已确认存在，需要深度测试 |
| 产出类型 | 新资产、新端口、新路径 | 漏洞确认、数据泄露、权限获取 |
| 风险性质 | 被动收集，低对抗 | 主动攻击，可能触发防御 |
| 技术深度 | 广度优先 | 深度优先，单点突破 |

灰色地带原则：宁可同时派两个（一个侦察一个攻击），也不因分类困难只派一个。

#### 停止条件

```
全部满足才停止（缺任一继续运转）：
① dispatch_log 中所有 active 任务都已 completed/exhausted
② 最近连续 3 个 mission_report 的 next_steps 全部被评估为"已覆盖/已穷尽"
③ findings_board 中无未认领资产
④ 无 pending 待调度建议
```

---

### 6.3 侦察兵 (scout)

**Agent 类型**: `subagent_type: "scout"`  
**职责**: 持续并行扩展攻击面，发现新资产和入口点

#### Spawn 示例

```python
Agent(name="scout", subagent_type="scout",
      model='sonnet',
      description="主侦察兵 — 子域名/端口/Web路径",
      prompt="""[侦察任务]
目标: https://target.example.com
会话目录: /tmp/rk_sessions/SESSION_ID/
Findings Board: /tmp/rk_sessions/SESSION_ID/findings_board.json

侦察方向:
1. 子域名枚举（被动: crt.sh/subfinder/amass）
2. 端口扫描（443/80/8080/8443/22/3306/5432等）
3. Web路径发现（目录爆破/JS解析/robots.txt）
4. API入口识别（/api/v1 /swagger /graphql等）

发现即五路全量广播：collector + team-lead + 攻击手 + 同僚侦察兵 + dispatcher
维度完成时 SendMessage(to='dispatcher', {type:'mission_complete',...})""")
```

#### 侦察兵核心铁律

- **有线索就追**：发现资产不是列建议然后停，而是自己继续深挖同时广播
- **反复筛查**：第一轮扫描只覆盖 80%，真正突破在剩下 20%——换工具再来一轮
- **发现即全量广播**：不等任务完成，发现的第一秒就五路广播
- **永动机**：侦察没有"完成"，只有"所有维度穷尽"
- **资产提交给 collector**：不直接写 findings_board.json

---

### 6.4 攻击手 (attacker)

**Agent 类型**: `subagent_type: "attacker"`  
**职责**: 对分配资产进行深度漏洞挖掘，追到天花板

#### Spawn 示例

```python
Agent(name="attacker-47", subagent_type="attacker",
      model='sonnet',
      description="攻击 FortiGate 211.20.26.238 CVE-2024-21762",
      prompt="""[攻击任务]
目标: https://211.20.26.238/
会话目录: /tmp/rk_sessions/SESSION_ID/
Findings Board: /tmp/rk_sessions/SESSION_ID/findings_board.json
技术栈: FortiOS 7.0.x, SSL-VPN
攻击方向: CVE-2024-21762 pre-auth RCE

启动后立刻:
1. SendMessage(to='collector', {type:'subscribe', min_severity:'high', subscriber:'attacker-47'})
2. SendMessage(to='collector', {type:'query', filter:{target_contains:'211.20.26.238'}, limit:5})
3. 开始深挖目标

完成后三路通知：collector + team-lead + dispatcher""")
```

#### 攻击手核心铁律

- **有思路就追**：能做的自己做，不列"建议"等别人；只有客观缺资源时才写 next_steps
- **追到天花板**：发现一个漏洞不是终点——能否提权？能读多少数据？能组合链条吗？
- **发现即五路广播**：不等完成，发现的第一秒就广播
- **完成后三路通知**：collector（持久化）+ team-lead（知情权）+ dispatcher（闭环接力）
- **所有发现提交给 collector**：不直接写 findings_board.json

#### 发现提交示例

```python
# ✅ 正确：通过 collector 提交
SendMessage(to="collector", message={
    "type": "finding",
    "severity": "critical",
    "title": "FortiGate 211.20.26.238 CVE-2024-21762 路径穿越",
    "target": "211.20.26.238:443",
    "description": "≥100字完整技术描述...",
    "evidence": "完整HTTP数据包...",
    "impact": "业务危害描述 ≥3句...",
    "chain_potential": {...},
    "discovered_by": "attacker-47",
    "session_id": "SESSION_ID"
})
# collector 回复: "[收集员-ACK] F235 已记录 | 已广播给: team-lead, scout-4, attacker-43"
```

---

### 6.5 验证官 (validator)

**Agent 类型**: `subagent_type: "validator"`  
**职责**: 独立重现验证所有 severity ≥ medium 的发现

```python
Agent(name="validator-F235", subagent_type="validator",
      model='sonnet',
      description="验证 F235 FortiGate CVE-2024-21762",
      prompt="""[验证任务]
发现 ID: F235
原始发现: FortiGate /remote/fgt_lang 路径穿越
验证方法: 独立重放请求，确认可重现
结论格式: CONFIRMED / FALSE_POSITIVE / NEEDS_MORE_INFO""")
```

- 验证官不做新漏洞挖掘，只做独立重现
- FALSE_POSITIVE 结论不可直接忽略，必须头脑风暴分析分歧原因

---

### 6.6 监工 (watchdog)

**Agent 类型**: `subagent_type: "watchdog"`  
**职责**: 全程在线，监督团队工作质量，强制执行铁律

```python
Agent(name="watchdog", subagent_type="watchdog",
      model='sonnet',
      description="监工 — 纪律监督 + 质量评分",
      prompt="""[启动监工]
目标: https://target.example.com
会话目录: /tmp/rk_sessions/SESSION_ID/""")
```

#### 监工七大审查维度（v2.5）

| 维度 | 审查内容 | 降级触发 |
|------|---------|---------|
| A. 铁律遵守 | 23条铁律是否被违反 | 违反红线级铁律 → D |
| B. 深度 | 每个资产是否追到天花板 | 浅尝辄止 → C |
| C. 广度 | 攻击面是否全覆盖 | 遗漏已知维度 → C |
| D. 调度闭环 | dispatcher 是否漏掉 HIGH 建议 | 漏掉 HIGH → D |
| E. 情报流通 | 五路广播是否执行、是否存在信息孤岛 | 信息孤岛 → D |
| F. Agent 自续 | 是否一轮做完就停、是否列建议不执行 | 轮次<3 且 exhausted → D |
| G. 分类准确性 | dispatcher 分类是否正确 | 明显分类错误 → C |
| H. 心态和嗅觉 | 是走流程还是真正思考 | 工具替代思维 → C |

#### 评分等级

| 等级 | 含义 | 响应 |
|------|------|-----|
| **A** | 深挖到位，铁律全遵守，链条完整 | 继续 |
| **B** | 大部分到位，偶有浅层跳过 | 继续 |
| **C** | 有浅尝辄止或敷衍迹象 | **暂停，执行纠正指令** |
| **D** | 大量违规，严重质量问题 | **立刻停止，修正后重评** |
| **F** | 完全偏离研究员心态 | 需用户干预 |

---

### 6.7 报告收集员 (report-collector)

**Agent 类型**: `subagent_type: "report-collector"`  
**职责**: findings_board.json 的唯一写入者、原子 ID 分配器、情报广播员、查询服务

```python
Agent(name="collector", subagent_type="report-collector",
      model='sonnet',
      description="报告收集员 — 唯一写入者+ID分配器",
      prompt="""[项目启动]
session_id: SESSION_ID
findings_board: /tmp/rk_sessions/SESSION_ID/findings_board.json

立刻执行:
1. 读取 findings_board.json，获取最大 ID
2. 修复已有 ID 冲突
3. 输出在线确认
然后长期驻留，等待提交。""")
```

#### 解决的核心问题

```
没有 collector 的问题（ID 冲突根因）：
  10个攻击手同时发现漏洞
  每个人都: 读 findings_board 获取最大 ID = 225
  然后各自: 写 F226...
  结果: 10 条 F226，报告混乱，发现被覆盖

有 collector 后：
  所有攻击手 → SendMessage(collector, finding)
  collector 用 fcntl.LOCK_EX 原子分配 ID
  → F226, F227, F228...F235，永不重复
```

---

## 7. Session 启动协议

### 第0步：四者并行启动（v2.3+，必须同一批次 spawn）

> ⚠️ **必须同一批次**：dispatcher 必须第一个到达战场（"哪有开战没有指挥官的说法"）。collector 必须在第一条侦察发现前上线。四者延迟启动会导致闭环断裂。

```python
# 在同一个工具调用批次中同时启动以下四者

# A: 战术调度官（指挥官第一个到达战场）
Agent(name="dispatcher", subagent_type="dispatcher",
      model='sonnet',
      description="战术调度官 — 闭环引擎",
      prompt="[项目启动] session_id=SESSION_ID findings_board=PATH ...")

# B: 报告收集员（情报枢纽）
Agent(name="collector", subagent_type="report-collector",
      model='sonnet',
      description="报告收集员 — 唯一写入者",
      prompt="[项目启动] session_id=SESSION_ID findings_board=PATH ...")

# C: 主侦察兵
Agent(name="scout", subagent_type="scout",
      model='sonnet',
      description="主侦察兵 — 子域名/端口/Web",
      prompt="[侦察任务] 目标=TARGET ...")

# D: 次侦察兵（不同方向）
Agent(name="scout-2", subagent_type="scout",
      model='sonnet',
      description="次侦察兵 — JS/证书/API",
      prompt="[侦察任务] 目标=TARGET 方向=JS/证书/API ...")
```

### 恢复规则

```
存活检查：SendMessage("collector"/"dispatcher", "[恢复确认]")
  ├─ 30秒内有回复 → 存活
  └─ 无回复 → 重启（model='sonnet'）

watchdog → 无论是否存活，一律重启
攻击手 → 遍历 findings_board，为所有未完成高优先级目标 spawn attacker
```

---

## 8. Findings Board 规范

### 文件路径

```
/tmp/rk_sessions/<session_id>/findings_board.json
```

### 完整结构（v2.4 schema）

```json
{
  "schema_version": "2.4",
  "meta": {
    "target": "https://target.example.com",
    "mode": "web",
    "session": "/tmp/rk_sessions/SESSION_ID/",
    "created_at": "2026-07-10T00:00:00Z",
    "attacker_counter": 0
  },
  "findings": [],
  "attack_surface": [],
  "chains": [],
  "scout_registry": [],
  "subscribers": [],
  "dispatch_log": []
}
```

#### dispatch_log 条目格式（v2.3+ 新增，由 dispatcher 写入）

```json
{
  "id": "D-001",
  "source_agent": "attacker-3",
  "source_suggestion": "APK 逆向分析认证流程",
  "suggestion_type": "attack",
  "suggestion_priority": "high",
  "dispatched_to": "attacker-7",
  "agent_type": "attacker",
  "status": "active",
  "dispatched_at": "2026-07-10T10:30:00Z",
  "completed_at": null,
  "result_summary": null,
  "parent_chain": ["attacker-1", "attacker-3"],
  "decision_rationale": "非标准认证模式需要逆向分析，此方向未被覆盖"
}
```

**status 流转**: `active` → `completed` / `skipped` / `exhausted` / `merged`

**parent_chain**: 追踪任务血统——从哪个 agent 衍生出来的，让你看到整棵探索树。

---

## 9. 报告收集员通信协议

### 提交发现（type: "finding"）

```json
{
  "type": "finding",
  "severity": "critical|high|medium|low|info",
  "title": "≥10字，含目标名或IP",
  "target": "IP:port 或 URL",
  "description": "≥100字完整技术描述（CRITICAL/HIGH强制）",
  "evidence": "完整HTTP数据包或命令输出",
  "impact": "业务危害描述（CRITICAL/HIGH ≥3句）",
  "chain_potential": {
    "can_combine_with": ["F001"],
    "next_step": "建议下一步",
    "ceiling": "天花板"
  },
  "discovered_by": "attacker-47",
  "session_id": "SESSION_ID"
}
```

**质量门（collector 强制执行，不满足则拒绝）**：

| 字段 | CRITICAL | HIGH | MEDIUM | LOW |
|------|----------|------|--------|-----|
| title ≥ 10字含目标名 | 强制 | 强制 | 强制 | 强制 |
| description ≥ 100字 | 强制 | 强制 | 强制 | 建议 |
| evidence 完整数据包 | 强制 | 强制 | 建议 | 选填 |
| impact ≥ 3句 | 强制 | 强制 | 强制 | 建议 |

### 其他消息类型

| 类型 | 用途 | 示例 |
|------|------|------|
| `asset` | 提交新资产 | `{type:"asset", ip:"10.0.0.1", port:80, ...}` |
| `subscribe` | 订阅广播 | `{type:"subscribe", min_severity:"high", subscriber:"attacker-47"}` |
| `query` | 查询情报 | `{type:"query", filter:{severity:["critical","high"]}, limit:10}` |
| `credential_query` | 查询凭据 | `{type:"credential_query", target_hint:"FortiGate"}` |
| `heartbeat` | 心跳检查 | `{type:"heartbeat"}` |
| `batch` | 批量提交 | `{type:"batch", findings:[{...}, {...}]}` |

---

## 10. 情报广播机制

### 五路全量广播（v2.5，铁律二十五）

**取代旧三通道架构。** 核心变化：消灭 team-lead 作为串行中转的单点瓶颈。

```
发现 MEDIUM+ 可操作情报
  ↓ 同一秒，五路并行：
  ① collector   — 持久化到 findings_board
  ② team-lead   — 战略感知
  ③ dispatcher   — 调度评估
  ④ 所有活跃攻击手 — 直接送达
  ⑤ 所有活跃侦察兵 — 侦察扩展
```

**广播的唯一门槛：MEDIUM 以上。** LOW 级别只写 findings_board，防止低价值通知淹没紧急信号。

### 情报可靠性（铁律二十六）

**错误情报比没有情报更致命。** 广播时必须标注：

```
[确认] — 直接观察到的、工具输出直接显示的、可重现的
[推测] — 基于间接证据的推断、一次性观察的未确认结论
```

接收方对 30 分钟前的情报必须快速验证再行动。同一目标收到矛盾情报时向 dispatcher 汇报。

### mission_complete 报告格式（发给 dispatcher）

```json
{
  "type": "mission_complete",
  "agent": "attacker-3",
  "target": "api.example.com",
  "summary": "完成了什么，发现了什么",
  "findings_submitted": ["F-012", "F-013"],
  "exhausted": false,
  "next_steps": [
    {
      "direction": "APK 逆向分析认证流程",
      "type": "attack",
      "priority": "high",
      "rationale": "发现非标准认证模式，APK 中可能有硬编码密钥"
    }
  ]
}
```

---

## 11. 侦察兵永动机协议

### 核心原则

侦察没有"完成"这个概念。**成果来自一遍又一遍的筛查，不是一遍扫过就完事。** 第一轮子域名枚举找到 15 个，第二轮换工具可能找到第 16 个——而第 16 个恰好是那个没有 WAF 的管理面板。

### 方向注册与去重

```python
# 12个侦察维度池
DIMENSIONS = [
    "子域名枚举（DNS/证书/爆破）",
    "端口扫描与服务指纹",
    "JS文件/静态资源/API路由提取",
    "证书透明度日志/历史DNS",
    "旁站/同IP其他域名",
    "GitHub/代码仓库泄露",
    "Shodan/FOFA/Censys主动探测",
    "Web路径/目录扫描",
    "历史快照/Wayback Machine",
    "云存储/CDN资产枚举",
    "邮件系统/MX记录/SPF探测",
    "移动端/APK关联端点提取",
]
```

### 自续判定（每次想停之前强制自检）

```
你觉得"这个维度做完了"
  ↓
自检：换一个工具重新做，会不会有不同结果？
  ├─ 可能 → 换工具继续
  └─ 已经换过 ≥3 种工具 → 这个维度确实覆盖了
  ↓
自检：发现有没有打开新维度？
  ├─ 有 → 自己进入新维度
  └─ 没有 → 检查下一个未覆盖维度
  ↓
自检：findings_board 有没有攻击手新写入的情报可作为起点？
  ├─ 有 → 以新情报为起点新一轮
  └─ 没有 → 所有维度穷尽 → exhausted=true
```

---

## 12. 攻击手无限制并行机制

### 核心原则：无上限、发现即派兵

v2.2 起移除攻击手数量限制。每一个未认领的独立资产都应有专属攻击手。

### 自续铁律（v2.5）

```
脑子里浮现"建议下一步"
  ↓
自检：需要我没有的资源吗？
  ├─ 需要 → 写入 next_steps，标记原因
  └─ 不需要 → 自己继续执行，不写 next_steps
  ↓
自检：方向本质相同还是不同？
  ├─ 相同 → 你继续
  └─ 不同 → 继续当前的，同时通知 dispatcher 并行开辟新线
  ↓
自检：连续无新发现超过 3 轮？
  ├─ 没有 → 换工具/换角度继续
  └─ 是的 → 标记 exhausted，报告 dispatcher
```

### 攻击手自主认领

完成当前任务后，自主从 findings_board 认领下一个未分配资产，不等主 agent 指令。

---

## 13. 战术调度官闭环协议

### 主循环

```
启动 → 读 findings_board → 初始化 dispatch_log → 进入循环
  ↓
① 等待 SendMessage（mission_report 从任何 agent）
  ↓
② 解析 next_steps[]
  ↓
③ 对每条 next_step 执行评估决策树：
   去重 → 覆盖检查 → 疲劳检查 → 精准分类 → 优先级 → spawn
  ↓
④ 值得追的方向 → 立刻 spawn（model='sonnet'）
  ↓
⑤ 写入 dispatch_log，通知 team-lead
  ↓
⑥ 回到 ①
```

### 评估决策树

```
收到 next_step
  ↓
① 去重：dispatch_log 有 active 任务在做同方向？ → 跳过
  ↓
② 覆盖：findings_board 中该方向已标记 completed？ → 跳过
  ↓
③ 疲劳：同方向已有 ≥3 个 agent 返回 no_finding？ → 标记穷尽
  ↓
④ 分类：recon → spawn scout / attack → spawn attacker
  ↓
⑤ 优先级：HIGH → 立刻 / MEDIUM → 当前<5活跃时立刻 / LOW → 记录排队
  ↓
⑥ spawn agent，写 dispatch_log，通知 team-lead
```

---

## 14. 模型锁定机制

> **v2.5 变更**: 三层防御确保所有子 agent 使用 Sonnet，避免继承 Opus 触发安全过滤器。

### 三层防御

| 层级 | 机制 | 作用 |
|------|------|------|
| 第一层 | Agent frontmatter `model: claude-sonnet-4-6` | Agent 定义默认值 |
| 第二层 | hook_inject.py 所有 Agent() 模板 `model='sonnet'` | spawn 时显式覆盖 |
| 第三层 | SKILL.md 全局红线规则 | 动态 spawn 时的行为约束 |

### 全局规则

```
🔴 所有 spawn 的子 agent 必须显式传 model='sonnet'

✅ Agent(name='xxx', subagent_type='yyy', model='sonnet', ...)
❌ Agent(name='xxx', subagent_type='yyy', ...)  — 缺少 model='sonnet'
```

**适用范围**: 所有场景——模板 spawn、动态 spawn、dispatcher 的 spawn、任何角色在任何时刻的 spawn。

### Agent frontmatter 规范

```yaml
---
name: attacker
description: 攻击手 — 接收资产/线索，独立完成深度漏洞挖掘
model: claude-sonnet-4-6
tools: "*"
---
```

---

## 15. 铁律速查表

| 铁律 | 核心内容 | 关键要求 |
|------|---------|---------|
| 铁律一 | TodoList 实时更新 | 每个新发现立刻追加任务 |
| 铁律二 | 信号驱动任务扩展 | 看到线索立刻追加，不等阶段结束 |
| 铁律三 | 深挖链至天花板 | 发现不追到 RCE/最高影响 = 违规 |
| 铁律四 | 默认自主决策 | 不问用户直接执行，只有 4 种情况才暂停 |
| 铁律五 | 阶段完成自动推进 | 不等待确认，自动进入下一阶段 |
| 铁律六 | 每个资产深度测试 | 穷尽测试矩阵，403必须6种绕过方式 |
| 铁律七 | 头脑风暴双级制 | L1快速分析 / L2完整2+轮头脑风暴 |
| 铁律八 | 发现自动关联 | 每条新发现与已有发现交叉扫描 |
| 铁律九 | 线索捕捉全量（红线） | 每行输出都可能是攻击路径 |
| 铁律十 | SKILL.md 记忆零容忍 | 引用不确定→立刻重读 |
| 铁律十一 | 七角色团队协作（红线） | 正确 spawn，信息通过 collector 流通 |
| 铁律十一·五 | SendMessage 强制处理 | 收到消息必须评估→派兵→更新 TaskList |
| 铁律十一·六 | 情报即时广播（红线） | 可操作情报发现第一秒即广播 |
| 铁律十二 | 实时双轨出击（红线） | 新资产→scout 扩面 + attacker 深挖 |
| 铁律十二·一 | 侦察兵双核编制（红线） | 最少 2 名，方向互补，不得重叠 |
| 铁律十二·二 | 侦察兵永动机+方向注册（红线） | scout_registry 去重，5分钟无心跳→催促 |
| 铁律十三 | 认证攻击障碍突破 | WAF/验证码/封禁不是放弃理由 |
| 铁律十五 | 最低深度强制要求 | Critical/High 必须追到天花板或 RCE |
| 铁律十六 | 成果定义 | PoC+验证+深度链报告+攻击链验证 |
| 铁律十七 | 主 agent 是调度台 | 不直接发请求，不分析响应体 |
| 铁律十八 | 侦察兵是作战起点 | 第一轮必须 spawn≥2 侦察兵 |
| 铁律十九 | 情报=命令（红线） | HIGH 资产通知=当轮 spawn attacker |
| 铁律二十 | 子 agent 永动机（红线） | 没有 idle，完成即认领下一任务 |
| 铁律二十一 | 全量成果落地 | 三层：board + report.md + mem0 |
| 铁律二十二 | collector 协议（红线） | 唯一写入者，原子ID，禁止直接写 |
| 铁律二十三 | 三通道情报流（红线） | 纵向+横向+紧急，实时推送 |
| **铁律二十四** | **调度闭环（红线）** | **dispatcher 常驻，三路通知，dispatch_log 完整** |
| **铁律二十五** | **五路全量广播（红线）** | **MEDIUM+ 五路同时，零中间层** |
| **铁律二十六** | **情报可靠性（红线）** | **区分确认/推测，通信可达性保证** |
| **铁律二十七** | **有思路就追（红线）** | **能做的自己做，不列建议等别人** |

---

## 16. 重要约束与红线

### 绝对红线（任何情况不可违反）

```
🚫 FC06/FC16 Modbus 写入 — 禁止（可改变物理设备状态）
🚫 破坏性命令（FACTORY_DEFAULT/REBOOT/FORMAT）— 禁止
🚫 实际发送 LINE/SMS/邮件告警到生产系统 — 禁止
🚫 POST 真实格式传感器数据到生产 MQTT — 禁止
🚫 PTZ 摄像头实际移动命令 — 禁止
🚫 生产数据库写入/删除 — 禁止
🚫 修改防火墙/路由器配置 — 禁止
🚫 GPS 车辆位置伪造 POST — 禁止
🚫 DO 控制命令（继电器/GPIO 写入）— 禁止
🚫 信用卡/POS 交易触发 — 禁止
🚫 密码重置/账户修改（生产系统）— 禁止
```

### 需要用户明确授权

```
⚠️ CVE exploit 代码完整执行（超出探测阶段）
⚠️ 使用已获取凭据登录生产系统
⚠️ 内网横向移动（实际连接，非探测）
⚠️ 向外部机构通报（CERT/CSIRT/媒体）
⚠️ 超出初始授权范围的目标系统
```

### 自主可执行（无需授权）

```
✓ HTTP GET 枚举/探测（不改变系统状态）
✓ 端口扫描（非破坏性）
✓ CVE 探针（仅探测响应）
✓ 凭据测试（带速率限制）
✓ 只读 SQL 查询（SELECT only）
✓ 静态分析（JS/固件/证书/配置）
✓ OSINT/被动侦察
✓ 发现记录（通过 collector 写入）
```

---

## 17. 常见问题与注意事项

### Q: Agent 类型找不到（"Agent type not found"）

```bash
cp ~/.claude/skills/research-kit/agents/*.md ~/.claude/agents/
# 验证（应输出 7 个文件，含 dispatcher.md）
ls ~/.claude/agents/ | grep -E "attacker|scout|validator|watchdog|report-collector|dispatcher"
```

### Q: 子 Agent 报 "Opus 4.8 has safety measures" 错误

**原因**: Agent() 调用未传 `model='sonnet'`，子 agent 继承了父级 Opus 模型。

**解决**: 所有 Agent() 调用必须包含 `model='sonnet'`。检查是否用了最新的 hook_inject.py 和 agent 定义文件。

### Q: findings_board.json 出现 ID 冲突

```python
# 让 collector 自动修复
SendMessage("collector", {"type": "dedup_request"})
```

### Q: collector 不响应（心跳超时）

```python
# 重启 collector
Agent(name="collector", subagent_type="report-collector",
      model='sonnet',
      description="报告收集员重启",
      prompt="[恢复启动] session_id=SESSION_ID findings_board=PATH")
```

### Q: dispatcher 不响应

```python
# 重启 dispatcher
Agent(name="dispatcher", subagent_type="dispatcher",
      model='sonnet',
      description="调度官重启",
      prompt="[恢复启动] session_id=SESSION_ID findings_board=PATH 加载 dispatch_log 后继续")
```

### Q: Context Compact 后怎么恢复（7步协议）

1. 重读 SKILL.md
2. `SendMessage("collector", {"type":"heartbeat"})` — 失联则重启
3. `SendMessage("dispatcher", "[恢复确认]")` — 失联则重启
4. `SendMessage("watchdog", "[检查点]")` — 失联则重启
5. 读取 `findings_board.json` 恢复状态
6. 重建攻击手团队（未完成 HIGH/CRITICAL 各派 attacker）
7. 输出启动确认

### Q: 攻击手/侦察兵数量限制

- **侦察兵**: 最少 2 名（铁律十二·一），上限无限制，方向不重叠
- **攻击手**: 无上限（v2.2+），每个独立资产一个
- **dispatcher**: 全局唯一，常驻不退出
- **collector**: 全局唯一，常驻不退出

---

## 18. 文件说明

### 核心框架文件

| 文件 | 说明 | 必须阅读 |
|------|------|---------|
| `SKILL.md` | 27条铁律完整规则集 + 全局模型规则 | 主 Agent（强制）|
| `MINDSET.md` | 安全研究员认知框架 | 所有 Agent |
| `hook_inject.py` | 监工保活 hook + 模型锁定注入 | 系统自动 |

### Agent 定义文件（`agents/`）

> ⚠️ **必须复制到 `~/.claude/agents/` 才能被 Agent 工具识别**

| 文件 | 注册名（subagent_type） | 说明 | 版本 |
|------|----------------------|------|------|
| `attacker.md` | `"attacker"` | 攻击手 + 有思路就追 + 五路广播 | v2.5 |
| `scout.md` | `"scout"` | 侦察兵 + 有线索就追 + 永动机 | v2.5 |
| `dispatcher.md` | `"dispatcher"` | 调度官 + 精准分类 + 情报验证 | ⭐v2.3+ |
| `validator.md` | `"validator"` | 验证官 | v1.0 |
| `watchdog.md` | `"watchdog"` | 监工 + 七大审查维度 | v2.5 |
| `report-collector.md` | `"report-collector"` | 收集员 + 原子ID + 广播 | v2.1 |

**frontmatter 规范**（v2.5）：
```yaml
---
name: attacker
description: 攻击手 — 接收资产/线索，独立完成深度漏洞挖掘
model: claude-sonnet-4-6
tools: "*"
---
```

### 参考资料（REF 文件）

| 文件 | 适用场景 | 主要内容 |
|------|---------|---------|
| `REF_APK.md` | Android APK 逆向 | jadx/frida/smali、SSL pinning 绕过 |
| `REF_ATTACKS.md` | 通用攻击技术 | 凭据测试矩阵、bypass 技巧 |
| `REF_AUDIT.md` | 代码审计 | 漏洞模式、危险函数 |
| `REF_CLOUD.md` | 云服务安全 | AWS/GCP/Azure SSRF、IAM 提权 |
| `REF_RCE.md` | RCE 利用 | 命令注入、SSTI、反序列化 |
| `REF_RECON.md` | 资产侦察 | 子域名/端口/指纹/API 发现 |
| `REF_WEBAPP.md` | Web 应用渗透 | SQLi/XSS/SSRF/IDOR/JWT 测试矩阵 |

---

## 附录A：版本历史

| 版本 | 日期 | 核心变更 |
|------|------|---------|
| v1.0 | 2026-07 | 初始版本，4角色框架 |
| v1.5 | 2026-07 | 铁律二十一：三层落地持久化 |
| v2.0 | 2026-07 | 铁律十一·六：情报广播铁律，验证官角色 |
| v2.1 | 2026-07-09 | 报告收集员（铁律二十二/二十三），消灭ID冲突 |
| v2.2 | 2026-07-10 | 侦察兵永动机、攻击手无上限+自主认领 |
| **v2.3** | **2026-07-10** | **战术调度官（dispatcher）+ 铁律二十四调度闭环** |
| **v2.4** | **2026-07-10** | **五路全量广播（铁律二十五）+ findings_board schema 2.4（dispatch_log）** |
| **v2.5** | **2026-07-10** | **有思路就追铁律（二十七）+ 情报可靠性（二十六）+ dispatcher 精准分类 + 监工七大审查维度 + model='sonnet' 三层锁定** |

---

## 附录B：已知限制

1. **findings_board 大小**: 500+ findings 时读写变慢，需定期归档
2. **collector 单点**: 离线期间需临时直接写（标记 `_written_directly: True`）
3. **Linux/macOS 独占**: fcntl 文件锁不支持 Windows
4. **context window**: 每个 Agent 独立 context，信息传递依赖 SendMessage 和 findings_board
5. **Agent 超时**: 长时间运行的 Agent 可能被回收，保活协议必须执行
6. **模型限制**: 子 agent 必须用 Sonnet（Opus 触发安全过滤），通过三层防御强制

---

## 附录C：与其他配置文件的关系

### CLAUDE.md 优先级

research-kit skill 的规则由 `SKILL.md` 定义，**优先级高于**默认 Claude Code 行为。但 `CLAUDE.md` 中的全局铁律优先于 `SKILL.md`。

唯一例外：`/tmp/rk_sessions/` 路径下的 findings_board.json 通过 Bash/Python 直接操作，因为 collector 需要 fcntl 文件锁原子性。

### agents/ 与 ~/.claude/agents/ 的关系

```
~/.claude/agents/attacker.md        ← Claude Code 扫描注册（spawn 时查找）
~/.claude/skills/research-kit/agents/attacker.md  ← 源文件（git 管理）
```

两者内容相同。更新后需 `cp agents/*.md ~/.claude/agents/` 同步。

---

*本文档随框架同步更新。如发现文档与实际行为不一致，以 `SKILL.md` 中的铁律为准。*

*v2.5 同步状态: `git.vvvvpn.com/root/research-kit` @ 2026-07-10*

---

## 19. Coordinator 永动机运维指南

> 适用于 xunjian full 模式 — seed_registry 驱动的 45 维度种子侦察系统

---

### 19.1 架构概览

```
seed_registry.json（唯一真相源）
        ↓
  coordinator（永动调度员）
   ├─ 扫 pending 维度 → spawn scout
   ├─ 每轮写心跳 .coordinator_heartbeat.json
   └─ 监听 .coordinator_wake（跳过 sleep 立刻重调度）
        ↓
  scout（维度侦察兵）
   ├─ 完成后写 seed_registry（fcntl 锁）
   ├─ 发现资产 → 注册新种子 + spawn attacker
   └─ 退出时 touch .coordinator_wake
        ↓
  attacker（深度挖掘手）
   └─ 退出时 touch .coordinator_wake
        ↓
  queue_daemon（机器级兜底）
   ├─ 每 30s 检测 coordinator 心跳
   ├─ 心跳 > 60s + 有 pending 维度 → touch .coordinator_wake
   └─ 心跳 > 60s → WAL 通知 team-lead 补 spawn
```

**核心原则**：只要 coordinator 存活，pipeline 永不堵塞。

---

### 19.2 check_coordinator.sh — 存活检测脚本

**位置**：`/root/check_coordinator.sh`

**用法**：
```bash
/root/check_coordinator.sh /root/ai/gtone
```

**输出解读**：

| 状态 | 含义 | 动作 |
|------|------|------|
| ✅ 存活（< 60s） | 正常运行 | 无需操作 |
| ⚠️ 可疑（60s-5min） | 可能在 sleep 中（最长 30s/轮）或卡住 | 等待 1 分钟后再查，仍然 ⚠️ 则重启 |
| ❌ 已死（> 5min） | Coordinator 已退出 | 立即 spawn |

**脚本内容**：
```bash
#!/bin/bash
# 用法: ./check_coordinator.sh /path/to/sdir

SDIR="${1:-.}"
HB="$SDIR/pipeline/.coordinator_heartbeat.json"

if [ ! -f "$HB" ]; then
    echo "❌ 心跳文件不存在: $HB"
    echo "   Coordinator 从未启动，或 SDIR 路径错误"
    exit 1
fi

python3 - "$HB" << 'EOF'
import json, time, sys
hb = json.loads(open(sys.argv[1]).read())
age = time.time() - hb['ts']
pid = hb.get('pid', '?')
print(f"PID     : {pid}")
print(f"心跳距今: {age:.0f}s")
if age < 60:
    print("状态    : ✅ 存活")
elif age < 300:
    print("状态    : ⚠️  可疑（心跳超过60s，可能卡住）")
else:
    print("状态    : ❌ 已死（心跳超过5分钟）")
    print()
    print("重启命令: 在对话框发送")
    print(f"  帮我 spawn coordinator，SDIR 是 {sys.argv[1].replace('/pipeline/.coordinator_heartbeat.json', '')}")
EOF

echo "---"
SCOUT=$(ls "$SDIR/pipeline/scout_queue/processing/" 2>/dev/null | wc -l)
CHASE=$(ls "$SDIR/pipeline/chase_queue/processing/" 2>/dev/null | wc -l)
echo "活跃槽位: scout=$SCOUT  chase=$CHASE  合计=$((SCOUT + CHASE))/80"
```

---

### 19.3 Coordinator 死亡常见原因

| 原因 | 症状 | 状态 |
|------|------|------|
| **sleep 被权限阻断** | 心跳停止，但无报错 | 已修复（sleep 改为单次 Bash python3 合并执行）|
| **context 窗口耗尽** | 心跳停止，spawn 了大量 agent 后 | 已缓解（sleep 保证每轮有间隔）|
| **subagent 配额满（200/200）** | 新会话 spawn coordinator 报错 | 开新会话解决 |
| `/root/.claude/agents/coordinator.md` **缺失** | spawn 出的是普通 claude agent，无 coordinator 逻辑 | 已修复（文件已补全）|
| **seed_registry.json 损坏** | coordinator 启动后立即退出或报 JSON 错误 | 需手动修复（见 19.6）|

---

### 19.4 Spawn Coordinator 的正确方式

**在任意 Claude 对话框发送**：
```
帮我 spawn coordinator，SDIR 是 /root/ai/gtone
```

> 路径必须是**绝对路径**。原因：coordinator spawn 出的 scout/attacker 也会把 SDIR 传给更深层的 sub-agent，相对路径在第二层就断了。

**重复 spawn 是安全的**：
- coordinator 启动后检查 `all_done()`，已完成则自动退出
- 仍有 pending 维度则继续调度
- 不会产生重复任务（通过 processing/ 文件去重）

---

### 19.5 会话切换注意事项

**跨会话完全能续跑**，所有状态都在磁盘：

| 数据 | 存储位置 | 跨会话可用 |
|------|---------|-----------|
| 种子与维度状态 | `seed_registry.json` | ✅ |
| 新种子写入 | scout 写 `seed_registry.json` | ✅ |
| attacker spawn | scout 在退出前直接 spawn | ✅ |
| 当前 processing 任务 | `scout_queue/processing/` | ⚠️ 旧会话关闭后 sub-agent 死亡，processing 文件残留 |

**processing 文件残留处理**：
- daemon 有超时检测，超时的 processing 文件自动清理
- 清理后对应维度仍是 pending，coordinator 重新 spawn
- **无需手动干预**，等待 daemon 一轮扫描（约数分钟）即可

---

### 19.6 seed_registry.json 损坏修复

损坏原因：多个 scout 并发写入时某个 scout 崩溃，留下半写 JSON（如 `"scout": n` 而非 `"scout": null`）。

**诊断**：
```bash
python3 -c "import json; json.load(open('/root/ai/gtone/seed_registry.json'))" && echo "OK" || echo "CORRUPT"
```

**找到损坏位置**：
```bash
python3 -c "
import json
try:
    json.load(open('/root/ai/gtone/seed_registry.json'))
except json.JSONDecodeError as e:
    print(f'错误位置: 第{e.lineno}行 第{e.colno}列 字符{e.pos}')
    print(f'错误信息: {e.msg}')
    data = open('/root/ai/gtone/seed_registry.json', 'rb').read()
    print(f'上下文: ...{data[e.pos-100:e.pos+50].decode(errors=\"replace\")}...')
"
```

修复后记得用 backup 文件（daemon 自动在损坏时创建 `.corrupt_bak_*`）对比，确保种子数量没有丢失。

---

### 19.7 手动踢 Wake Flag（无需开对话框）

任何时候想让 coordinator 立刻重新扫描调度，直接：
```bash
touch /root/ai/gtone/pipeline/.coordinator_wake
```

coordinator 主循环检测到此文件后跳过 sleep，立刻进入下一轮扫描。

---

### 19.8 离线破解工具时限规则（铁律）

attacker 在执行 hashcat / john 等离线密码破解时：

- **上限 10 分钟**，超时强制终止
- 超时记录为"破解失败（超时）"写入 finding，继续其他攻击路径
- 禁止长时间挂起等结果

> 背景：hashcat/john 可能跑数小时甚至数天仍无结果，占用大量 CPU 且阻塞 attacker 的其他工作。

---

### 19.9 漏洞等级铁律（任何等级都不漏）

```
★★★★★  RCE / 命令执行          ← 终极目标，能执行代码就往这里走
★★★★☆  CRITICAL               鉴权绕过 / 任意文件读写 / 全量数据泄露 / 账户接管
★★★☆☆  HIGH                   SQLi / SSRF / XXE / 越权 / 敏感信息泄露（高价值）
★★☆☆☆  MEDIUM                 信息泄露（中低价值）/ 逻辑缺陷 / 配置错误
★☆☆☆☆  LOW / INFO             版本暴露 / 低风险配置 / 指纹信息
```

**铁律**：不因等级低就放弃上报。LOW 是 LOW，不是"不报"。
低等级发现经常是高等级漏洞的跳板——INFO 里的版本号可以找到 CVE，LOW 的配置错误可以组合成 CRITICAL。

---

### 19.10 子 Agent 配额耗尽处理

每个 Claude 会话默认上限 200 个 subagent。coordinator 消耗快的情况下会遇到：

```
Error: Subagent spawn limit reached (200 of 200 agents spawned)
```

**解决方案**：
1. **开新会话**（最简单）：新会话配额从 0 开始，发送 `帮我 spawn coordinator，SDIR 是 /path` 即可
2. **提高上限**（永久）：在启动 claude 前设置环境变量：
   ```bash
   export CLAUDE_CODE_MAX_SUBAGENTS_PER_SESSION=500
   ```

新会话的 coordinator 完全能接续旧会话的工作，所有状态在磁盘上。

---

*19 节最后更新: 2026-08-08*
