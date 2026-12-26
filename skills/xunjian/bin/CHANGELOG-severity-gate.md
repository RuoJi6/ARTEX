# board_events.py 版本分裂修复（2026-09-18）

## 现象
同一事件流 fold 出两个不同 board：
- `/home/xjdev/ph/bin/board_events.py`（新版）→ F042 = CEILING, `_severity_history` 已写
- `/root/skill_dev/xunjian-master-0811/bin/board_events.py`（旧版）→ F042 = CRITICAL, hist 未写

## 根因
常驻 `queue_daemon.py`（PID 408142）`import board_events as be`，Python 取 `sys.path[0]` = 脚本所在目录
→ 命中**技能目录的旧版**。旧版无降级闸：
  `if new_rank > cur_rank: ... elif not entry.get("severity"): ...`
→ 任何 severity **降级事件被静默忽略**。daemon 每轮 `_harvest_inbox()` 先 `be.fold()`，
   于是所有经 `bin/board_add.py` 提交的降级/终态判定被**每轮回滚**。

## 影响
1. 证伪/天花板判定（CEILING、exhausted）在 board 上不稳定 → 交付物含已证伪的 CRITICAL。
2. 所有 agent 读 board 时看到被回滚的 severity → 反复重打已证伪方向（token 浪费）。
3. 旧版注释自述的漏洞仍在：`field_delete severity` + 低级别 upsert = 静默降级后门。

## 修复
把新版（含降级闸 + 受保护字段 + `_severity_history`）**覆盖**旧版。方向为护栏**收紧**，
不放松任何限制。旧版存为 `board_events.py.bak-20260918-pre-severity-gate` 可回退。

## 回退
cp -a board_events.py.bak-20260918-pre-severity-gate board_events.py
