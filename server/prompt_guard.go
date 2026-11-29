package server

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// Prompt bodies are the one artifact that can live ONLY in the database: a manual
// edit or a FAST-semantics patch made through the UI never touches the embedded
// defaults, so clicking "恢复默认" (or a startup reseed) would silently replace it.
// These helpers make the "先快照、再改、改完对比版本号" rule automatic.

// writePromptSnapshot persists one prompt body under dir and returns the path.
func writePromptSnapshot(dir, agentKey string, version int, body string, now time.Time) (string, error) {
	if body == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s-v%d-auto.txt", now.Format("20060102-150405"), agentKey, version)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// snapshotPromptBody copies the agent's CURRENT body to the snapshot directory
// before a write replaces it. A failure is logged, never fatal: the version history
// in agent_prompts still holds the old body.
func (s *Server) snapshotPromptBody(pg *db.DB, a *db.Agent) string {
	if pg == nil || a == nil {
		return ""
	}
	body, err := pg.CurrentPrompt(a.ID)
	if err != nil || body == "" {
		return ""
	}
	var ver int
	_ = pg.QueryRow(`SELECT COALESCE(p.version,0) FROM agents ag
LEFT JOIN agent_prompts p ON p.id=ag.current_prompt_id WHERE ag.id=$1`, a.ID).Scan(&ver)
	path, err := writePromptSnapshot(filepath.Join(s.dataDir, "prompts", "snapshots"), a.Key, ver, body, time.Now())
	if err != nil {
		log.Printf("[prompts] %s 自动快照失败（版本历史仍在）: %v", a.Key, err)
		return ""
	}
	log.Printf("[prompts] %s 写入前已快照 v%d → %s", a.Key, ver, path)
	return path
}

// checkPromptDrift warns at startup when a stored prompt differs from the embedded
// default. That difference is legitimate (operator customization / newer DB-side
// semantics) but it means "恢复默认" would overwrite text that exists nowhere in the
// repo — the operator should snapshot first.
func (s *Server) checkPromptDrift(pg *db.DB) {
	if pg == nil {
		return
	}
	for key, tmpl := range agent.BuiltinPromptSeeds() {
		a, err := pg.GetAgentByKey(key)
		if err != nil || a == nil {
			continue
		}
		cur, err := pg.CurrentPrompt(a.ID)
		if err != nil || cur == "" {
			continue
		}
		if cur == tmpl {
			continue
		}
		log.Printf("[prompts] %s 当前正文与代码内默认不一致（DB 里是定制版本）：同步默认值前请先快照，"+
			"否则「恢复默认」会覆盖它。快照：.\\tools\\prompts_snapshot.ps1，或看 data/prompts/snapshots/", key)
	}
}
