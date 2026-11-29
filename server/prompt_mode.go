package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// Prompt-mode switch: aggressive (default) vs moderate.
//
//   aggressive — the gate-free built-in bodies (agent/prompts/*.default.txt). This is
//                the behaviour every existing task already runs with; leaving the
//                switch alone changes nothing.
//   moderate   — the same functional instructions, prefixed with a client engagement
//                frame and a terminology-discipline block (agent.ModeratePrompt).
//                Intended for upstream LLM providers whose moderation reacts to
//                literal attack wording.
//
// The switch is implemented as prompt *versions*, never as a render-time conditional:
// enterModerate appends a moderate version and repoints current_prompt_id inside one
// transaction; enterAggressive restores the exact version that was active before the
// switch (snapshot in settings), or appends the aggressive body when that version was
// deleted or edited by an operator.
//
// Nothing else is touched: command floor, intercept rules, constraint injection,
// OPSEC, judge policy all keep their current values. Running agents are unaffected
// until their next prompt render (planner: every round; worker: every run start).
const (
	settingPromptMode    = "prompt_mode"
	promptModeAggressive = "aggressive"
	promptModeModerate   = "moderate"
	// promptModeBackupKey holds the pre-switch current_prompt_id per agent so the
	// aggressive mode can restore the operator's exact previous version instead of
	// appending another copy of the built-in body.
	promptModeBackupKey = "prompt_mode_backup_v1"
	// moderateNote marks versions written by enterModerate. enterAggressive refuses to
	// restore a version carrying this note.
	moderateNote = "温和版（moderate）"
)

// promptMode returns the persisted switch value. Unknown/empty means aggressive, so
// an untouched installation keeps its current behaviour.
func (s *Server) promptMode() string {
	if s == nil || s.m == nil || s.m.pg == nil {
		return promptModeAggressive
	}
	v, _, _ := s.m.pg.GetSetting(settingPromptMode)
	if strings.TrimSpace(v) == promptModeModerate {
		return promptModeModerate
	}
	return promptModeAggressive
}

type promptModeBackup struct {
	Mode   string                             `json:"mode"`
	Agents map[string]promptModeBackupAgent   `json:"agents"`
}

type promptModeBackupAgent struct {
	PromptID int64  `json:"prompt_id"`
	By       string `json:"by,omitempty"`
	Note     string `json:"note,omitempty"`
}

// applyPromptMode switches the prompt set and returns the agent keys whose prompt
// version changed. It is idempotent: switching to the value already stored is a no-op.
func (s *Server) applyPromptMode(mode string) ([]string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != promptModeAggressive && mode != promptModeModerate {
		return nil, fmt.Errorf("prompt_mode 只能是 %q 或 %q", promptModeAggressive, promptModeModerate)
	}
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil, errors.New("数据库未就绪，无法切换提示词模式")
	}
	if s.promptMode() == mode {
		return nil, nil
	}
	if mode == promptModeModerate {
		return s.enterModerate()
	}
	return s.enterAggressive()
}

// enterModerate snapshots the current versions, then appends + switches to the
// moderate bodies in one transaction.
func (s *Server) enterModerate() ([]string, error) {
	backup := promptModeBackup{Mode: promptModeAggressive, Agents: map[string]promptModeBackupAgent{}}
	if cur := s.promptMode(); cur != "" {
		backup.Mode = cur
	}

	type candidate struct {
		key      string
		agentID  int64
		oldPID   int64
		body     string
	}
	var cands []candidate
	for _, key := range agent.ModeratePromptKeys() {
		a, err := s.m.pg.GetAgentByKey(key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if a == nil {
			continue // agent not created yet (fresh DB seeds the built-in body directly)
		}
		body, pid, by, note, err := currentPromptDetail(s.m.pg, a.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		backup.Agents[key] = promptModeBackupAgent{PromptID: pid, By: by, Note: note}
		moderate := agent.ModeratePrompt(key)
		if strings.TrimSpace(moderate) == "" {
			continue
		}
		if strings.TrimSpace(body) == strings.TrimSpace(moderate) {
			continue // already on the moderate body
		}
		cands = append(cands, candidate{key: key, agentID: a.ID, oldPID: pid, body: moderate})
	}

	// Persist the snapshot before switching: if the transaction below fails, the
	// operator can still restore the recorded versions manually, and a retry of
	// enterModerate overwrites the snapshot with the same values.
	if len(backup.Agents) > 0 {
		raw, err := json.Marshal(backup)
		if err != nil {
			return nil, err
		}
		if err := s.m.pg.SetSetting(promptModeBackupKey, string(raw)); err != nil {
			return nil, err
		}
	}

	var changed []string
	if len(cands) > 0 {
		plan := make([]db.PromptUpgrade, 0, len(cands))
		for _, c := range cands {
			plan = append(plan, db.PromptUpgrade{
				AgentID:  c.agentID,
				OldPID:   c.oldPID,
				Template: c.body,
				Note:     moderateNote,
				By:       "system",
			})
		}
		applied, err := s.m.pg.ApplyPromptUpgrades(plan)
		if err != nil {
			return nil, fmt.Errorf("温和版提示词迁移失败（已整体回滚，模式未切换）: %w", err)
		}
		for _, c := range cands {
			if _, ok := applied[c.agentID]; !ok {
				log.Printf("[prompt_mode] %s 在切换期间被改动，保留其当前版本", c.key)
				continue
			}
			changed = append(changed, c.key)
		}
	}

	if err := s.m.pg.SetSetting(settingPromptMode, promptModeModerate); err != nil {
		return nil, err
	}
	_, _ = s.m.pg.RecordGateAudit(0, "human", "prompt_mode_switch",
		strings.Join(changed, ","), map[string]any{"to": promptModeModerate}, "allow", "prompt mode")
	log.Printf("[prompt_mode] 已切换到温和版（变更 %d 个 agent）", len(changed))
	return changed, nil
}

// enterAggressive restores the snapshot taken by enterModerate. A snapshot version is
// reused only when it still exists and was not itself written by enterModerate;
// otherwise the aggressive built-in body is appended as a new version.
func (s *Server) enterAggressive() ([]string, error) {
	var backup promptModeBackup
	if raw, ok, _ := s.m.pg.GetSetting(promptModeBackupKey); ok && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &backup)
	}

	var changed []string
	type appendCandidate struct {
		key     string
		agentID int64
		oldPID  int64
		body    string
	}
	var toAppend []appendCandidate

	for _, key := range agent.ModeratePromptKeys() {
		a, err := s.m.pg.GetAgentByKey(key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if a == nil {
			continue
		}
		body, pid, _, curNote, err := currentPromptDetail(s.m.pg, a.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if b, ok := backup.Agents[key]; ok && b.PromptID > 0 && b.PromptID != pid {
			restorable, err := promptVersionRestorable(s.m.pg, a.ID, b.PromptID)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			if restorable {
				if _, err := s.m.pg.Exec(`UPDATE agents SET current_prompt_id=$1 WHERE id=$2`, b.PromptID, a.ID); err != nil {
					return nil, fmt.Errorf("%s: 恢复原版本失败: %w", key, err)
				}
				changed = append(changed, key)
				continue
			}
		}
		aggr := agent.AggressivePrompt(key)
		if strings.TrimSpace(aggr) == "" {
			continue
		}
		if strings.TrimSpace(body) == strings.TrimSpace(aggr) && curNote != moderateNote {
			continue // already aggressive
		}
		toAppend = append(toAppend, appendCandidate{key: key, agentID: a.ID, oldPID: pid, body: aggr})
	}

	if len(toAppend) > 0 {
		plan := make([]db.PromptUpgrade, 0, len(toAppend))
		for _, c := range toAppend {
			plan = append(plan, db.PromptUpgrade{
				AgentID:  c.agentID,
				OldPID:   c.oldPID,
				Template: c.body,
				Note:     "激进版（aggressive）",
				By:       "system",
			})
		}
		applied, err := s.m.pg.ApplyPromptUpgrades(plan)
		if err != nil {
			return nil, fmt.Errorf("激进版提示词迁移失败（已整体回滚，模式未切换）: %w", err)
		}
		for _, c := range toAppend {
			if _, ok := applied[c.agentID]; !ok {
				log.Printf("[prompt_mode] %s 在切换期间被改动，保留其当前版本", c.key)
				continue
			}
			changed = append(changed, c.key)
		}
	}

	if err := s.m.pg.SetSetting(settingPromptMode, promptModeAggressive); err != nil {
		return nil, err
	}
	if err := s.m.pg.SetSetting(promptModeBackupKey, ""); err != nil {
		return nil, err
	}
	_, _ = s.m.pg.RecordGateAudit(0, "human", "prompt_mode_switch",
		strings.Join(changed, ","), map[string]any{"to": promptModeAggressive}, "allow", "prompt mode")
	log.Printf("[prompt_mode] 已切回激进版（变更 %d 个 agent）", len(changed))
	return changed, nil
}

// currentPromptDetail returns the agent's current body plus the version id, author
// and note. Missing rows yield empty values rather than an error.
func currentPromptDetail(pg *db.DB, agentID int64) (body string, pid int64, by, note string, err error) {
	err = pg.QueryRow(`SELECT COALESCE(p.template_text,''), COALESCE(p.id,0),
       COALESCE(p.updated_by,''), COALESCE(p.note,'')
FROM agents a LEFT JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.id=$1`, agentID).
		Scan(&body, &pid, &by, &note)
	if err != nil && strings.Contains(err.Error(), "no rows") {
		return "", 0, "", "", nil
	}
	return body, pid, by, note, err
}

// promptVersionRestorable reports whether prompt id pid still exists for the agent
// and is not one of the moderate versions written by this switch.
func promptVersionRestorable(pg *db.DB, agentID, pid int64) (bool, error) {
	var note string
	err := pg.QueryRow(`SELECT COALESCE(note,'') FROM agent_prompts WHERE agent_id=$1 AND id=$2`,
		agentID, pid).Scan(&note)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return false, nil
		}
		return false, err
	}
	return !strings.Contains(note, moderateNote), nil
}
