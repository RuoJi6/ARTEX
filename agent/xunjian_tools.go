package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// XunjianTools builds the Claude Code compatible tools xunjian's agents rely
// on: Agent (subagent spawning), SendMessage, TaskCreate/TaskUpdate/TaskList/
// TaskGet, CronCreate/CronDelete/CronList. They are bound to one session and
// share its subagent registry, task list and cron jobs.
func (xs *XunjianSession) XunjianTools() []actool.CoreTool {
	return []actool.CoreTool{
		xs.toolAgent(),
		xs.toolSendMessage(),
		xs.toolTaskCreate(),
		xs.toolTaskUpdate(),
		xs.toolTaskList(),
		xs.toolTaskGet(),
		xs.toolTaskStop(),
		xs.toolCronCreate(),
		xs.toolCronDelete(),
		xs.toolCronList(),
	}
}

func xjAllowAll(context.Context, json.RawMessage, permission.Context) permission.Decision {
	return permission.Allowed()
}

func (xs *XunjianSession) toolAgent() actool.CoreTool {
	var listing strings.Builder
	for _, d := range XunjianAgentTypes() {
		desc := d.Description
		if len(desc) > 300 {
			desc = desc[:300] + "…"
		}
		listing.WriteString("\n- " + d.Name + ": " + desc)
	}
	return actool.Build(actool.Spec{
		Name: "Agent",
		Description: "Launch a specialized xunjian subagent (attacker / scout / dispatcher / slot-filler / watchdog / vanguard / emulator / fuzzer) " +
			"with its own role prompt and the same tools. The subagent runs in the same workspace (SDIR) and can message you and other agents via SendMessage. " +
			"Use run_in_background=true for long-running agents; the team-lead's spawns are always non-blocking.",
		Prompt: "Available agent_type values:" + listing.String(),
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"description":       map[string]any{"type": "string", "description": "A short (3-5 word) description of the task"},
				"prompt":            map[string]any{"type": "string", "description": "The task for the agent to perform"},
				"subagent_type":     map[string]any{"type": "string", "description": "The type of specialized agent to use (attacker, scout, dispatcher, slot-filler, watchdog, vanguard, emulator, fuzzer)"},
				"agent_type":        map[string]any{"type": "string", "description": "Alias of subagent_type"},
				"model":             map[string]any{"type": "string", "description": "Optional model hint (the ARTEX LLM profile decides the actual model)"},
				"name":              map[string]any{"type": "string", "description": "Optional name for the agent (used by SendMessage)"},
				"run_in_background": map[string]any{"type": "boolean", "description": "Run the agent in the background and return immediately"},
				"resume":            map[string]any{"type": "string", "description": "Optional agent id to resume (accepted for compatibility)"},
			},
			"required": []any{"prompt"},
		},
		Permissions: xjAllowAll,
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in xjAgentInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("Error: invalid Agent input: " + err.Error()), nil
			}
			callerRole := xunjianRoleFromContext(ctx)
			background := in.RunInBackground || callerRole == "" || strings.TrimSpace(in.Name) != ""
			sub, text, err := xs.spawnSubagent(ctx, in, background)
			if err != nil {
				return actool.Errorf("Error: " + err.Error()), nil
			}
			if background {
				return actool.Text(text), nil
			}
			// Synchronous subagent: return its final answer, and surface any
			// SubagentStop hook message as an extra user message (like Claude Code).
			res := actool.Text(text)
			if sub != nil {
				if hookMsg := xs.runSubagentStopHookOnce(sub); hookMsg != "" {
					res.Extra = append(res.Extra, llm.UserText(hookMsg))
				}
			}
			return res, nil
		},
	})
}

// runSubagentStopHookOnce fires the SubagentStop hook for a synchronous
// subagent result (background subagents fire it in finish()).
func (xs *XunjianSession) runSubagentStopHookOnce(sub *XunjianSubagent) string {
	sub.mu.Lock()
	text := sub.FinalText
	sub.mu.Unlock()
	return xs.runSubagentStopHook(sub, text)
}

func (xs *XunjianSession) toolSendMessage() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "SendMessage",
		Description: "Send a message to another xunjian agent (team-lead, dispatcher, watchdog, or a running agent by name/role). Delivery is immediate for running agents; if no running agent matches, the message is written to the recipient's disk WAL (pipeline/msg_wal/<to>/pending/).",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to":      map[string]any{"type": "string", "description": "Recipient: team-lead, dispatcher, watchdog, or an agent name/role"},
				"message": map[string]any{"description": "Message content (string or JSON object)"},
				"summary": map[string]any{"type": "string", "description": "Optional short summary"},
			},
			"required": []any{"to", "message"},
		},
		Permissions: xjAllowAll,
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(input, &raw); err != nil {
				return actool.Errorf("Error: invalid SendMessage input: " + err.Error()), nil
			}
			var to string
			_ = json.Unmarshal(raw["to"], &to)
			to = strings.TrimSpace(to)
			if to == "" {
				return actool.Errorf("Error: 'to' is required"), nil
			}
			msg := stringifyXJMessage(raw["message"])
			from := xunjianRoleFromContext(ctx)
			if from == "" {
				from = "team-lead"
			}
			lowerTo := strings.ToLower(to)
			if lowerTo == "team-lead" || lowerTo == "main" || lowerTo == "mainagent" || lowerTo == "parent" {
				xs.DeliverToParent(fmt.Sprintf("[消息 from %s] %s", from, msg))
				return actool.Text(fmt.Sprintf("Message delivered to team-lead (from %s).", from)), nil
			}
			subs := xs.FindSubagents(to)
			if len(subs) > 0 {
				names := make([]string, 0, len(subs))
				for _, s := range subs {
					s.Enqueue(fmt.Sprintf("[消息 from %s] %s", from, msg))
					names = append(names, s.Name)
				}
				return actool.Text(fmt.Sprintf("Message delivered to %s (from %s).", strings.Join(names, ", "), from)), nil
			}
			// No running recipient: persist to the recipient's disk WAL so a
			// later incarnation still sees it (xunjian's "磁盘是真相").
			path, err := xs.writeDirectWAL(to, from, msg)
			if err != nil {
				return actool.Errorf(fmt.Sprintf("Error: no running agent %q and WAL write failed: %v", to, err)), nil
			}
			return actool.Text(fmt.Sprintf("No running agent %q; message written to WAL: %s", to, path)), nil
		},
	})
}

func stringifyXJMessage(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

var xjWALSafeRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func (xs *XunjianSession) writeDirectWAL(to, from, msg string) (string, error) {
	safe := xjWALSafeRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(to)), "_")
	if safe == "" {
		safe = "unknown"
	}
	dir := filepath.Join(xs.HostRoot, "pipeline", "msg_wal", safe, "pending")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("direct_%d_%s.json", time.Now().UnixMilli(), randomHex(3))
	payload := map[string]any{
		"msg_type":   "direct_message",
		"from":       from,
		"to":         to,
		"message":    msg,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}
	b, _ := json.Marshal(payload)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join("pipeline", "msg_wal", safe, "pending", name)), nil
}

func (xs *XunjianSession) toolTaskCreate() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "TaskCreate",
		Description: "Create a task in the session task list to track progress (xunjian's 派兵计划). Returns the task id.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"subject":     map[string]any{"type": "string", "description": "A brief title for the task"},
				"description": map[string]any{"type": "string", "description": "What needs to be done"},
				"activeForm":  map[string]any{"type": "string", "description": "Present continuous form shown while in progress"},
			},
			"required": []any{"subject", "description"},
		},
		Permissions: xjAllowAll,
		Run: func(_ context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Subject     string `json:"subject"`
				Description string `json:"description"`
				ActiveForm  string `json:"activeForm"`
			}
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("Error: " + err.Error()), nil
			}
			if strings.TrimSpace(in.Subject) == "" {
				return actool.Errorf("Error: subject is required"), nil
			}
			t := xs.TaskCreate(in.Subject, in.Description, in.ActiveForm)
			b, _ := json.Marshal(t)
			return actool.Text(fmt.Sprintf("Task #%s created: %s\n%s", t.ID, t.Subject, string(b))), nil
		},
	})
}

func (xs *XunjianSession) toolTaskUpdate() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "TaskUpdate",
		Description: "Update a task in the session task list (status: pending/in_progress/completed/deleted, subject, description, activeForm, owner).",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"taskId":      map[string]any{"type": "string", "description": "The task id to update"},
				"status":      map[string]any{"type": "string", "description": "pending | in_progress | completed | deleted"},
				"subject":     map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
				"activeForm":  map[string]any{"type": "string"},
				"owner":       map[string]any{"type": "string"},
			},
			"required": []any{"taskId"},
		},
		Permissions: xjAllowAll,
		Run: func(_ context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in map[string]any
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("Error: " + err.Error()), nil
			}
			id := fmt.Sprint(in["taskId"])
			if id == "" || id == "<nil>" {
				return actool.Errorf("Error: taskId is required"), nil
			}
			t, ok := xs.TaskUpdate(id, in)
			if !ok {
				return actool.Errorf(fmt.Sprintf("Error: task %q not found", id)), nil
			}
			b, _ := json.Marshal(t)
			return actool.Text("Task updated: " + string(b)), nil
		},
	})
}

func (xs *XunjianSession) toolTaskList() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "TaskList",
		Description: "List the xunjian session task list (tasks created with TaskCreate).",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		ReadOnly:    func(json.RawMessage) bool { return true },
		Concurrent:  func(json.RawMessage) bool { return true },
		Permissions: xjAllowAll,
		Run: func(_ context.Context, _ json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			tasks := xs.TaskList()
			if len(tasks) == 0 {
				return actool.Text("No tasks."), nil
			}
			var b strings.Builder
			for _, t := range tasks {
				fmt.Fprintf(&b, "#%s [%s] %s", t.ID, t.Status, t.Subject)
				if t.Owner != "" {
					fmt.Fprintf(&b, " (owner: %s)", t.Owner)
				}
				b.WriteString("\n")
			}
			return actool.Text(strings.TrimRight(b.String(), "\n")), nil
		},
	})
}

func (xs *XunjianSession) toolTaskGet() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "TaskGet",
		Description: "Get one task from the xunjian session task list by id.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"taskId": map[string]any{"type": "string", "description": "The task id"},
			},
			"required": []any{"taskId"},
		},
		ReadOnly:    func(json.RawMessage) bool { return true },
		Permissions: xjAllowAll,
		Run: func(_ context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				TaskID string `json:"taskId"`
			}
			_ = json.Unmarshal(input, &in)
			for _, t := range xs.TaskList() {
				if t.ID == in.TaskID {
					b, _ := json.Marshal(t)
					return actool.Text(string(b)), nil
				}
			}
			return actool.Errorf(fmt.Sprintf("Error: task %q not found", in.TaskID)), nil
		},
	})
}

func (xs *XunjianSession) toolCronCreate() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "CronCreate",
		Description: "Schedule a prompt to be injected into this conversation on a 5-field cron schedule (e.g. \"2-59/2 * * * *\" = every 2 minutes). Used for xunjian's 守夜人 watchdog check.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"cron":      map[string]any{"type": "string", "description": "5-field cron expression: minute hour day-of-month month day-of-week"},
				"prompt":    map[string]any{"type": "string", "description": "Prompt to inject when the cron fires"},
				"recurring": map[string]any{"type": "boolean", "description": "Repeat (default true)"},
			},
			"required": []any{"cron", "prompt"},
		},
		Permissions: xjAllowAll,
		Run: func(_ context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				Cron      string `json:"cron"`
				Prompt    string `json:"prompt"`
				Recurring *bool  `json:"recurring"`
			}
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("Error: " + err.Error()), nil
			}
			recurring := true
			if in.Recurring != nil {
				recurring = *in.Recurring
			}
			c, err := xs.CronCreate(in.Cron, in.Prompt, recurring)
			if err != nil {
				return actool.Errorf("Error: " + err.Error()), nil
			}
			startXunjianCronScheduler()
			return actool.Text(fmt.Sprintf("Cron created with ID %s for schedule: %s", c.ID, c.Cron)), nil
		},
	})
}

func (xs *XunjianSession) toolCronDelete() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "CronDelete",
		Description: "Delete a cron job created with CronCreate.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "The cron job id"},
			},
			"required": []any{"id"},
		},
		Permissions: xjAllowAll,
		Run: func(_ context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(input, &in)
			if xs.CronDelete(in.ID) {
				return actool.Text("Cron deleted: " + in.ID), nil
			}
			return actool.Errorf(fmt.Sprintf("Error: cron %q not found", in.ID)), nil
		},
	})
}

func (xs *XunjianSession) toolCronList() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "CronList",
		Description: "List the cron jobs registered in this conversation.",
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		ReadOnly:    func(json.RawMessage) bool { return true },
		Concurrent:  func(json.RawMessage) bool { return true },
		Permissions: xjAllowAll,
		Run: func(_ context.Context, _ json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			crons := xs.CronList()
			if len(crons) == 0 {
				return actool.Text("No cron jobs."), nil
			}
			var b strings.Builder
			for _, c := range crons {
				fmt.Fprintf(&b, "%s | %s | recurring=%v | %s\n", c.ID, c.Cron, c.Recurring, firstLine(c.Prompt, 120))
			}
			return actool.Text(strings.TrimRight(b.String(), "\n")), nil
		},
	})
}

// toolTaskStop extends norma's TaskStop with xunjian subagent control: a
// task_id matching a subagent id/name stops that subagent; an empty id stops
// all subagents and background tasks; otherwise it falls through to the
// session's background-task manager.
func (xs *XunjianSession) toolTaskStop() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "TaskStop",
		Description: "Stops a running background task or xunjian subagent. Pass a task_id (subagent id/name or background task id), or omit it to stop all running tasks and subagents.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "The id/name of the subagent or background task to stop. Empty stops all."},
			},
		},
		Permissions: xjAllowAll,
		Run: func(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			var in struct {
				TaskID string `json:"task_id"`
			}
			_ = json.Unmarshal(input, &in)
			if in.TaskID == "" {
				var stopped []string
				xs.mu.Lock()
				for _, id := range xs.subOrder {
					if sub := xs.subagents[id]; sub != nil && sub.Status == "running" {
						sub.Stop()
						stopped = append(stopped, sub.Name)
					}
				}
				xs.mu.Unlock()
				msg := fmt.Sprintf("Stopped %d subagent(s)", len(stopped))
				if tc != nil && tc.Tasks != nil {
					msg += fmt.Sprintf(" and %d background task(s)", tc.Tasks.KillAll())
				}
				return actool.Text(msg + "."), nil
			}
			if sub := xs.SubagentByIDOrName(in.TaskID); sub != nil {
				sub.Stop()
				return actool.Text("Stopped subagent " + sub.Name + "."), nil
			}
			if tc != nil && tc.Tasks != nil && tc.Tasks.Kill(in.TaskID) {
				return actool.Text("Stopped task " + in.TaskID + "."), nil
			}
			return actool.Errorf(fmt.Sprintf("Error: unknown task or subagent %q", in.TaskID)), nil
		},
	})
}
