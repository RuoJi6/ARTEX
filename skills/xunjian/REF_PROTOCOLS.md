# REF_PROTOCOLS — 团队协作协议（所有 agent 共用）

> 本文件定义所有 agent 共享的通信和落地协议。各 agent 文件通过引用本文件避免重复。

---

## 一、发现提交协议（attacker 直接落盘）

### 标准流程（attacker 直接写）

```
# attacker 直接写文件（不经 collector）
# Write(f"{SDIR}/findings/inbox/F{ts}_DETAIL.md", content={
  "type": "new_finding",
  "severity": "critical|high|medium|low|info",
  "endpoint": "/api/...",
  "summary": "一句话",
  "evidence": {"request":"完整curl", "response":"完整响应", "comparison":"对比", "notes":"..."},
  "chain_potential": {"current_impact":"...", "max_impact":"...", "next_step":"...", "blockers":"..."},
  "discovered_by": "attacker-N"
})
```

- id 由 hook_inject 收割时自动分配（写入 findings_board.json）
- severity ≥ medium → 同时广播（见下方）
- 发现后**同一批次内**提交，禁止"攒够一批再报"

### 注意：已无需应急直写

新架构下 attacker 永远直接写 findings/inbox/F{ts}_DETAIL.md，hook_inject 统一收割。

---

## 二、五路广播协议

**触发条件：** severity ≥ MEDIUM 的发现/情报

**同一 tool_call 批次内，五路并发：**

| # | 目标 | 用途 |
|---|------|------|
| ① | attacker（直接写 DETAIL.md） | 持久化（落盘）|
| ② | team-lead | 战略感知（指挥官知情权） |
| ③ | dispatcher | 调度评估（决定是否spawn新agent） |
| ④ | 活跃攻击手 | 横向灵感（组合利用可能） |
| ⑤ | 活跃侦察兵 | 扩面跳板（以此为起点发现更多） |

**LOW 级别：** 只写 findings_board，不广播。

**情报标注：** `[确认]`（直接观察/可重现）或 `[推测]`（间接证据）

---

## 三、任务完成三路通知

每个 agent 完成任务时，**必须**同一批次三路通知：

### 通知一：team-lead（知情权）
```
SendMessage(to="team-lead", message="[Agent-N 完成] 摘要...\n漏洞报告：<path>\n利用最大化: [状态]")
```

### 通知二：dispatcher（台账 + 调度）
```
# attacker 直接写文件（不经 collector）
# Write(f"{SDIR}/findings/inbox/F{ts}_DETAIL.md", content={
  "type": "mission_complete",
  "agent": "attacker-N",
  "findings_count": 3,
  "report_path": "<session_dir>/reports/r001-漏洞名称-评级-时间.md"
})
```

### 通知三：dispatcher（闭环接力）
```
SendMessage(to="dispatcher", message={
  "type": "mission_complete",
  "agent": "attacker-N",
  "target": "api.example.com",
  "summary": "完成了什么",
  "findings_submitted": ["F-012", "F-013"],
  "exhausted": true/false,
  "next_steps": [
    {
      "direction": "方向描述",
      "type": "attack|recon",
      "priority": "critical|high|medium",
      "rationale": "为什么值得追"
    }
  ]
})
```

**next_steps 规则：**
- `exhausted: false` = "路没断，我分不出手" → dispatcher 决定是否派人继续
- `exhausted: true` = 客观天花板（缺资源/超授权/目标下线）
- 自己能做的方向 → 自己继续，不写 next_steps

---

## 四、自续协议（完成即续任）

**攻击手/侦察兵没有"等待"状态。**

完成当前目标后立刻：
1. 读 findings_board.json → attack_surface 列表
2. 找：status=discovered + 未分配 + 优先级最高的资产
3. 找到 → 自己认领开打，SendMessage 告知 team-lead
4. 找不到 → 读 findings 找未追到天花板的链条 → 继续深挖
5. 都没有 → SendMessage team-lead 请求新目标（不是宣告完成）

**自检规则：** 脑子里出现"建议下一步"前问：
- 这条我自己能做吗？→ 能 → 自己继续，不写建议
- 需要我没有的资源？→ 写入 next_steps，标明原因

---

## 五、mem0 持久化协议

任务完成前必须写入 mem0（user_id="default"）：

| 信息类型 | 格式 |
|---------|------|
| 有效凭据 | `[目标] [协议] 凭据: user:pass [日期] [权限]` |
| 内网拓扑 | `[网关IP] 内网: [网段] 主机: [IP列表] [设备类型]` |
| 关键漏洞 | `[目标] [CVE/类型]: [影响范围+数量级] 利用路径: [摘要]` |
| 未穷尽方向 | `[目标] 待跟进: [方向] 阻塞: [原因]` |
| 攻击链 | `[目标] 链: [步骤1]→[步骤2]→[最终影响] 卡点: [...]` |

---

## 六、代理池（标准工具 — 所有操作均可使用，无需审批）

```
每次切换: http://2375007-cfa06e52:24e06433-global@gate-us.kkoip.com:18705
粘性会话: http://2375007-cfa06e52:24e06433-global-SESSIONID@gate-us.kkoip.com:18705
US节点:   http://2375007-cfa06e52:24e06433-US@gate-us.kkoip.com:18705
```

使用：`curl --proxy <上述地址> ...` 或 `proxychains`

---

## 七、头脑风暴格式（L2级）

**触发信号（满足任一）：** 同方向失败≥2次 | ≥2条路径需决策 | 准备放弃 | 行为与预期不符

**一整轮 = 3步：**

| 步骤 | 工具 | 产出 |
|------|------|------|
| 第1步 | sequential-thinking | 核心假设 + 子方向 + 前提条件 |
| 第2步 | sequential-thinking + branching | 正方(pro) vs 反方(con) + 裁决 |
| 第3步 | sequential-thinking | 可行性评估 + 第一步行动 |

**硬约束：**
- ≥2整轮，每轮必须不同思路（微调不算）
- 所有轮完成后必须有「跨轮综合决策」
- 格式标记：`╔═══ 整轮 N/M：思路 X` + `╔═══ 跨轮综合决策`
- 子 agent 在可 Bash 验证环境中，执行输出可替代 MCP 调用（需内联推理句）

---

## 八、障碍突破梯度（9级）

```
L1: 直接尝试 → 被拦截 → 分析拦截模式
L2: 表达变换（编码/拆分/嵌套）→ 还是被拦
L3: 通道切换（协议/方法/格式）→ 还是被拦
L4: 层间差异利用（防御与后端理解不同）→ 还是被拦
L5: 时间维度（多步/异步/延迟触发）→ 还是被拦
L6: 身份更替（代理池+特征伪装）→ 还是被拦
L7: 自动化排列组合（脚本穷举上述变体）→ 还是失败
L8: 头脑风暴（≥3轮，从完全不同角度审视）
L9: 提交完整尝试记录给指挥官（不是放弃，是情报移交）
```

**到 L9 才可报告障碍。报告格式：**
```
障碍描述：...
已尝试：1.[方法]→[结果]→[失败原因] 2.... 3....
结论：客观障碍，因为[原因]
失败揭示的信息：[什么]
```
