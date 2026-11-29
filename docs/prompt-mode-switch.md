# 提示词模式开关（aggressive / moderate）

| 项目 | 内容 |
|---|---|
| 状态 | 已实现（PR：feat/prompt-mode-switch） |
| 默认值 | `aggressive`（= 当前线上行为，不改任何东西） |
| 开关位置 | 系统设置 → 系统 → 提示词模式（Switch，开启 = moderate） |
| 存储 | `settings.prompt_mode` = `aggressive` \| `moderate` |
| 备份 | `settings.prompt_mode_backup_v1`（切换前的 `current_prompt_id` 快照） |

## 1. 两种模式

| 模式 | 提示词正文 | 适用 |
|---|---|---|
| `aggressive` | 现行拆门版正文（`agent/prompts/*.default.txt`，逐字一致） | 上游模型审核宽松、或直连自建模型 |
| `moderate` | 在现行正文**之上**叠加：委托授权摘要（SEC-2026-0417）、用词纪律分级表、术语不等于降级、术语只作用于文字产出、证据三件套、意图授权前缀 | 上游 LLM 通道有内容审核、planner 频繁被拦 |

`moderate` 不改变任何功能指令：正文下半部分仍是原 aggressive 正文，追加的是框架与产出规范。

## 2. 覆盖范围

| Agent | aggressive → moderate | 说明 |
|---|---|---|
| planner | ✅ | 派单、目标判定 |
| worker | ✅ | 执行、写回 |
| goals | ✅ | 目标拆分（用词源头） |
| pentest | ✅ | 独立渗透 agent |
| auto | ✅ | 平台操作助手 |
| reporter / asset_mapper / mainagent | ❌ | 只汇总既有证据，不做范围决策 |

## 3. 落地机制

切换以**提示词版本**实现，不是渲染期分支：

```
enterModerate:
  1. 快照每个 agent 的 current_prompt_id → settings.prompt_mode_backup_v1
  2. 单事务（db.ApplyPromptUpgrades）追加 moderate 版本并切 current_prompt_id
     · 乐观锁：current_prompt_id 在这期间被人工改过 → 跳过该 agent，保留人工版本
  3. 写 settings.prompt_mode = moderate
  4. 记 gate_audit(kind=prompt_mode_switch)

enterAggressive:
  1. 读快照
  2. 快照版本仍存在、且不是 moderate 版本 → UPDATE current_prompt_id 指回该版本（精确还原）
     否则 → 追加 aggressive 正文的新版本
  3. 写 settings.prompt_mode = aggressive，清空快照
```

失败语义：任何一步失败 → 事务回滚、模式保持原值，不会出现「模式已切但提示词还是旧的」半拆状态。

## 4. 生效时机

| 对象 | 生效时间 |
|---|---|
| planner | 下一轮唤醒（每轮重新渲染 system prompt） |
| worker | 下一次 run 启动 |
| 运行中的 worker | 不受影响，需 pause/resume |
| goals | 下一个新任务拆分 |

不重建镜像、不重启容器。

## 5. 不改变的部分

`moderate` 只换提示词版本，以下全部保持当前值：

- `internal/toolguard` 自毁命令 floor
- `intercept_rules` / `llm_judge_*`
- `constraints_inject_*` / `constraints_inject_origins`
- `opsec_enabled`
- `task_gate_strict` / `gate_*`
- 代码固定 tail（`continuousPentestBlock`、`noAuthGateBlock`、OPSEC 块）

> 注意：`continuousPentestBlock` 与 `noAuthGateBlock` 是代码固定追加的，不随模式变化。若上游对这两段英文同样敏感，只能靠 LLM 通道选择（换 profile / 自建模型）解决，见《拆门方案》§6。

## 6. 验收

| 用例 | 断言 |
|---|---|
| `TestPromptModeSwitchRoundTrip` | aggressive → moderate（版本变化、正文含授权块）→ 重复切换幂等 → aggressive 精确还原原版本 id |
| `TestApplyPromptModeRejectsUnknownValue` | 空值/未知值被拒绝，不落库 |
| `TestModeratePromptContents` | 每个候选 agent 的 moderate 正文含全部必需块，且保留原功能正文 |
| `TestModeratePromptScopeExcludesNonScopingAgents` | reporter/asset_mapper/mainagent 无 moderate 变体 |

## 7. 回滚

- UI：把开关关掉（= aggressive），自动精确还原切换前的版本；
- 手工：`UPDATE agents SET current_prompt_id=<快照里的 id> WHERE id=<agent_id>`；
- 快照丢失时：关开关会追加 aggressive 正文新版本，行为等价。

## 8. 局限

1. 温和版只覆盖 **DB 可编辑正文**；代码固定 tail 仍在每次请求里。
2. `moderate` 提高了上游通过率，但不保证；若拦截仍频繁，按《拆门方案》§6 换通道（planner 绑定审核宽松 profile 或本地模型）。
3. 术语表是「行为定性词必换、技术名词保留」，不要把 `SQLi/SSRF/IDOR` 这类技术名词也替换掉——那会降低 worker 的判断精度。
