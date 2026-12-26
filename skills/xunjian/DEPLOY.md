# xunjian 部署说明

## 部署拓扑：三层，缺一层都不生效

Claude Code 只从三个固定位置读取 xunjian 的东西：

1. **skill 指令层** —— `~/.claude/skills/xunjian/`。`/xunjian` 入口 SKILL.md、参考资料 REF_*.md、hook_inject.py 都在这里。
   本机这是一个**符号链接**，直接指向工程目录 `~/skill_dev/xunjian-master-0811/`。两者是同一个目录，改工程里任何文件（含新增、删除文件）立刻生效，**不需要任何同步动作**。
2. **subagent 角色层** —— `~/.claude/agents/*.md`。dispatcher、scout、attacker、slot-filler 等角色定义，Claude Code 解析 subagent_type 时只读这个目录。
   这一层是**独立副本**（真文件，不是链接）。工程 `agents/` 改了必须重跑 deploy.sh 或手动 cp 才生效——2026-09-21 本机就吃过这个亏：只改了源仓库的 slot-filler 授权纪律，忘了同步生效副本，改动完全不生效。
3. **提示注入 hook** —— `~/.claude/settings.json` 里的两个 hook：UserPromptSubmit 指向 `~/skill_dev/xunjian-master-0811/hook_inject.py`，SubagentStop 指向 `~/skill_dev/hook_dispatch_throttle.py`（蜂群期 hook 风暴节流；deploy.sh 从工程 `deploy/hook_dispatch_throttle.py` 安装到工程父目录）。前者每轮注入微规则与 board 摘要，并维护 `/tmp/xj_sessions` 下的会话状态。

## 场景零：从 GitHub 仓库全新部署（推荐）

仓库为私有：`https://github.com/JJDTrump/xunjian-skill`。目标机需要已安装 Claude Code、`python3`，并完成登录。

```bash
git clone --depth 1 https://github.com/JJDTrump/xunjian-skill.git ~/skill_dev/xunjian-master-0811
bash ~/skill_dev/xunjian-master-0811/deploy.sh
```

私有仓库克隆时用户名随意，密码填 GitHub PAT（不要写进 remote URL）。

`deploy.sh` 完成三层落位：符号链接 skill 目录 → 工程、复制 `agents/*.md` 到 `~/.claude/agents/`、注册 `UserPromptSubmit`（`hook_inject.py`）与 `SubagentStop`（`hook_dispatch_throttle.py`，安装到工程父目录 `~/skill_dev/`）。

**要做到与本机逐字节一致，必须以 root 部署到 `/root/skill_dev/xunjian-master-0811`**（root 下 `~/skill_dev/xunjian-master-0811` 即此路径）。deploy.sh 会把 `hook_inject.py` 里两处绝对路径（`_CANDIDATE_DIRS`、`ref_base`）改写成目标机的实际路径；同路径部署时改写结果与本机完全相同。换用户或换路径仍能正常运行，但这两行会随目标机路径变化。

## 场景一：新机器全新部署（一个包、一条命令）

一体部署包 `xunjian-deploy_<版本>.tar.gz` 内含工程本体、活跃角色副本快照、以及顶层 `install.sh`。

```bash
# 1. 传包
scp xunjian-deploy_<版本>.tar.gz 新机器:~/

# 2. 解压并一键安装
cd ~ && tar xzf xunjian-deploy_<版本>.tar.gz
bash xunjian-deploy/install.sh
```

install.sh 做的事：把工程复制到 `~/skill_dev/xunjian-master-0811/`（固定位置，部署完包删了也不影响 hook）→ 调 deploy.sh 完成三层落位 → 活跃角色副本兜底。deploy.sh 里 skill 目录用**符号链接**部署（`ln -sfn 工程目录 ~/.claude/skills/xunjian`，与开发机拓扑一致）；若目标位置已存在实体目录，会改名保留为 `*.replaced.<时间戳>` 而不是删除。

**验证**：开 claude 会话跑 `/xunjian web 一个测试目标`，能正常进入侦察流程、能 spawn 出 scout / dispatcher 角色，说明三层全通。

## 场景二：只刷新生效副本

只想让 Claude Code 用上最新角色定义时，从一体包（或工程 `agents/` 目录）全量抄过去：

```bash
cp claude-agents/*.md ~/.claude/agents/
```

工程 `agents/` 共 12 个角色定义；其中 coordinator / report-collector / reporter / validator 已退役（文件仅存档），vanguard / emulator / fuzzer 是固件与仿真任务专用，deploy.sh 全量部署时会一并注册。

## 场景三：工程更新后怎么生效

- **改 SKILL.md / REF_*.md / bin/ / hook_inject.py 等 skill 目录层的东西**：本机是符号链接（同一目录），改源仓库即同步，**无需任何操作**。
- **改 agents/*.md 角色定义**：这一层是独立副本，必须 `bash deploy.sh` 重跑（或手动 `cp` 到 `~/.claude/agents/`）才生效。

deploy.sh 建符号链接用 `ln -sfn`，**重跑幂等、安全**，不会误删已存在的目录（会改名保留）。

## 注意事项

- **`_CANDIDATE_DIRS` 与 `ref_base` 会被自动改写**：deploy.sh 把 hook_inject.py 里写死的路径改成本机实际路径，改前备份 `.bak`。固定用 root 部署到 `/root/skill_dev/xunjian-master-0811` 时，改写结果与本机仓库逐字节一致；非 root 或其他路径无需手动处理，只是这两行路径值不同。
- **验证三层都通**：开 claude 会话跑 `/xunjian web 一个测试目标`，能正常进入侦察流程、能 spawn 出角色即三层全通。
- **部署后包可删**：install.sh 已把工程复制到 `~/skill_dev/xunjian-master-0811/`，hook 和 skill 目录都指向这里。
- **符号链接的语义**：`~/.claude/skills/xunjian` 只是通往工程目录的一扇门，本身不存内容。删掉这个链接，工程毫发无损；改工程里的文件，通过这扇门立刻可见。
- **`agents/` 是唯一权威源**：`~/.claude/agents/*.md` 是 deploy.sh 的独立副本。热修必须回灌到工程 `agents/`，否则下次 `deploy.sh` / `xj_init.sh` 会用旧源覆盖生效副本。
