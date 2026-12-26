package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	actool "github.com/Autumn-27/norma/tool"
)

// XunjianSession is the in-process runtime for one xunjian conversation. It
// survives across chat turns (keyed by the ARTEX transcript session id, i.e.
// "conv-<id>"), so background subagents, their mailboxes, the task list and
// cron jobs stay reachable when a new turn starts.
type XunjianSession struct {
	mu sync.Mutex

	SessionID   string
	AgentKey    string
	TaskID      string // non-empty for xunjian tasks (task main-agent chat)
	ConvID      int64
	HostRoot    string // host/control-plane path of the session workspace
	DisplayRoot string // path the agent sees (/workspace in sandbox mode)
	SkillDir    string
	SandboxActive bool
	SandboxTarget sandbox.Target

	// Per-run config refreshed at each Chat start.
	Provider    llm.Provider
	Model       string
	Tools       []actool.CoreTool
	GuardHooks  harness.HookRunner
	WebSearch   WebSearchOpts
	WebFetchProxy  string
	WebFetchCACert string
	BashEnv     []string
	Transcript  *transcript.Store
	Window      int
	Emit        func(db.Activity)
	MaxTurns    int
	MaxDuration time.Duration

	parentInbox []string
	wakeInFlight bool

	subagents map[string]*XunjianSubagent
	subOrder  []string
	subSeq    int

	tasks   []xjTask
	taskSeq int
	crons   []xjCron
	cronSeq int

	// cronLoaded guards one-time load of persisted crons.
	cronLoaded bool
	// configuredOnce / hookStarted track the first turn of this process for the
	// session (used to clean stale subagent markers and to signal a restart to
	// hook_inject.py, mirroring Claude Code's conv_id change detection).
	configuredOnce bool
	hookStarted    bool
	stopped        bool // user pressed Stop: subagents killed, crons/wake paused
	lastWALWake    time.Time
	lastWALFp      string
}

type xjTask struct {
	ID          string `json:"id"`
	Subject     string `json:"subject"`
	Description string `json:"description,omitempty"`
	ActiveForm  string `json:"activeForm,omitempty"`
	Status      string `json:"status"`
	Owner       string `json:"owner,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type xjCron struct {
	ID         string `json:"id"`
	Cron       string `json:"cron"`
	Prompt     string `json:"prompt"`
	Recurring  bool   `json:"recurring"`
	CreatedAt  string `json:"createdAt"`
	LastMinute string `json:"lastMinute,omitempty"`
}

var xjSessions sync.Map // sessionID -> *XunjianSession

// GetXunjianSession returns the persistent runtime for sessionID, creating it
// on first use.
func GetXunjianSession(sessionID string) *XunjianSession {
	if v, ok := xjSessions.Load(sessionID); ok {
		return v.(*XunjianSession)
	}
	xs := &XunjianSession{SessionID: sessionID, subagents: map[string]*XunjianSubagent{}}
	actual, _ := xjSessions.LoadOrStore(sessionID, xs)
	return actual.(*XunjianSession)
}

// DropXunjianSession stops all background subagents and forgets the session
// (called when a conversation is deleted).
func DropXunjianSession(sessionID string) {
	if v, ok := xjSessions.LoadAndDelete(sessionID); ok {
		xs := v.(*XunjianSession)
		xs.StopAllSubagents()
	}
}

// StopXunjianSession performs the xunjian part of a clean stop: it cancels all
// background subagents (their running Bash commands are killed via the sandbox
// exec abort), marks the session stopped so crons / slot signals do not wake it
// again, and drops queued parent messages. The server then stops the session
// sandbox container, which kills the daemon and any project processes (nmap,
// brute-force, exploit scripts, background tasks). The workspace files are kept
// so the next user message resumes normally.
func StopXunjianSession(sessionID string) {
	v, ok := xjSessions.Load(sessionID)
	if !ok {
		return
	}
	xs := v.(*XunjianSession)
	xs.mu.Lock()
	xs.stopped = true
	xs.parentInbox = nil
	xs.mu.Unlock()
	xs.StopAllSubagents()
}

// SetTaskID binds this runtime session to an ARTEX task (task main-agent chat).
func (xs *XunjianSession) SetTaskID(taskID string) {
	xs.mu.Lock()
	xs.TaskID = taskID
	xs.mu.Unlock()
}

// BoundTaskID returns the ARTEX task id this runtime session belongs to ("" for
// conversations). Used to attribute subagent LLM usage to the owning task.
func (xs *XunjianSession) BoundTaskID() string {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	return xs.TaskID
}

// Configure refreshes the per-run config captured at Chat start.
func (xs *XunjianSession) Configure(agentKey string, convID int64, hostRoot, displayRoot, skillDir string, sandboxActive bool, sbTarget sandbox.Target,
	prov llm.Provider, model string, tools []actool.CoreTool, guard harness.HookRunner,
	ws WebSearchOpts, webFetchProxy, webFetchCACert string, bashEnv []string, tx *transcript.Store, window int,
	emit func(db.Activity), maxTurns int, maxDuration time.Duration) {
	xs.mu.Lock()
	firstConfigure := !xs.configuredOnce
	xs.configuredOnce = true
	xs.mu.Unlock()
	if firstConfigure && hostRoot != "" {
		// A fresh process has no running subagents; remove leftover meta markers
		// from a previous process so agent_slots.py does not count ghosts.
		if matches, _ := filepath.Glob(filepath.Join(hostRoot, "pipeline", ".subagents", "agent-*.meta.json")); len(matches) > 0 {
			for _, m := range matches {
				_ = os.Remove(m)
			}
		}
	}
	xs.mu.Lock()
	defer xs.mu.Unlock()
	xs.stopped = false
	xs.AgentKey = agentKey
	xs.ConvID = convID
	xs.HostRoot = hostRoot
	xs.DisplayRoot = displayRoot
	xs.SkillDir = skillDir
	xs.SandboxActive = sandboxActive
	xs.SandboxTarget = sbTarget
	xs.Provider = prov
	xs.Model = model
	xs.Tools = tools
	xs.GuardHooks = guard
	xs.WebSearch = ws
	xs.WebFetchProxy = webFetchProxy
	xs.WebFetchCACert = webFetchCACert
	xs.BashEnv = bashEnv
	xs.Transcript = tx
	xs.Window = window
	xs.Emit = emit
	xs.MaxTurns = maxTurns
	xs.MaxDuration = maxDuration
	if !xs.cronLoaded {
		xs.cronLoaded = true
		xs.loadCronsLocked()
	}
	if len(xs.crons) > 0 {
		startXunjianCronScheduler()
	}
}

// ToolSnapshot returns the current tool snapshot (used when spawning subagents).
func (xs *XunjianSession) ToolSnapshot() []actool.CoreTool {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	return append([]actool.CoreTool(nil), xs.Tools...)
}

func (xs *XunjianSession) configSnapshot() (hostRoot, displayRoot, skillDir string, sandbox bool,
	prov llm.Provider, model string, tools []actool.CoreTool, guard harness.HookRunner,
	ws WebSearchOpts, webFetchProxy, webFetchCACert string, bashEnv []string, tx *transcript.Store, window int,
	emit func(db.Activity), maxTurns int, maxDuration time.Duration) {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	return xs.HostRoot, xs.DisplayRoot, xs.SkillDir, xs.SandboxActive,
		xs.Provider, xs.Model, append([]actool.CoreTool(nil), xs.Tools...), xs.GuardHooks,
		xs.WebSearch, xs.WebFetchProxy, xs.WebFetchCACert, append([]string(nil), xs.BashEnv...), xs.Transcript, xs.Window,
		xs.Emit, xs.MaxTurns, xs.MaxDuration
}

func (xs *XunjianSession) EnqueueParent(msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	xs.mu.Lock()
	xs.parentInbox = append(xs.parentInbox, msg)
	xs.mu.Unlock()
}

func (xs *XunjianSession) DrainParentInbox() []string {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.parentInbox) == 0 {
		return nil
	}
	out := xs.parentInbox
	xs.parentInbox = nil
	return out
}

// HasPendingParentMessages reports whether the team-lead has undelivered
// messages queued.
func (xs *XunjianSession) HasPendingParentMessages() bool {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	return len(xs.parentInbox) > 0
}

// ScheduleWakeIfPending triggers a conversation wake shortly after a turn ends
// when messages arrived while the turn was busy and could not be delivered by
// the PreToolUse hook.
func (xs *XunjianSession) ScheduleWakeIfPending() {
	xs.mu.Lock()
	pending := len(xs.parentInbox) > 0
	convID := xs.ConvID
	taskID := xs.TaskID
	xs.mu.Unlock()
	if !pending || (convID <= 0 && taskID == "") {
		return
	}
	go func() {
		time.Sleep(1500 * time.Millisecond)
		if !xs.HasPendingParentMessages() {
			return
		}
		if taskID != "" {
			if XunjianWakeTask != nil {
				XunjianWakeTask(taskID)
			}
			return
		}
		if XunjianWakeConversation != nil {
			XunjianWakeConversation(convID)
		}
	}()
}

// DeliverToParent enqueues a message for the team-lead and, when the
// conversation is idle, asks the server to start a new turn so the message is
// processed (mirrors Claude Code's teammate message wake-up).
func (xs *XunjianSession) DeliverToParent(msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	xs.mu.Lock()
	if xs.stopped {
		xs.mu.Unlock()
		return
	}
	xs.parentInbox = append(xs.parentInbox, msg)
	convID := xs.ConvID
	taskID := xs.TaskID
	xs.mu.Unlock()
	if taskID != "" {
		if XunjianWakeTask != nil {
			XunjianWakeTask(taskID)
		}
		return
	}
	if convID > 0 && XunjianWakeConversation != nil {
		XunjianWakeConversation(convID)
	}
}

// --- subagent registry ---

func (xs *XunjianSession) addSubagent(s *XunjianSubagent) {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	xs.subagents[s.ID] = s
	xs.subOrder = append(xs.subOrder, s.ID)
}

func (xs *XunjianSession) removeSubagent(id string) {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	delete(xs.subagents, id)
}

// FindSubagents returns running subagents matching a SendMessage target: an
// exact (case-insensitive) name match wins; otherwise all running agents of
// that role match.
func (xs *XunjianSession) FindSubagents(target string) []*XunjianSubagent {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		return nil
	}
	xs.mu.Lock()
	defer xs.mu.Unlock()
	var byName, byRole []*XunjianSubagent
	for _, id := range xs.subOrder {
		s := xs.subagents[id]
		if s == nil || s.Status != "running" {
			continue
		}
		if strings.ToLower(s.Name) == t || strings.ToLower(s.ID) == t {
			byName = append(byName, s)
		} else if strings.ToLower(s.Role) == t {
			byRole = append(byRole, s)
		}
	}
	if len(byName) > 0 {
		return byName
	}
	return byRole
}

// SubagentByIDOrName finds any tracked subagent (running or finished).
func (xs *XunjianSession) SubagentByIDOrName(key string) *XunjianSubagent {
	k := strings.ToLower(strings.TrimSpace(key))
	xs.mu.Lock()
	defer xs.mu.Unlock()
	for _, id := range xs.subOrder {
		s := xs.subagents[id]
		if s == nil {
			continue
		}
		if strings.ToLower(s.ID) == k || strings.ToLower(s.Name) == k {
			return s
		}
	}
	return nil
}

func (xs *XunjianSession) StopAllSubagents() {
	xs.mu.Lock()
	subs := make([]*XunjianSubagent, 0, len(xs.subagents))
	for _, id := range xs.subOrder {
		if s := xs.subagents[id]; s != nil {
			subs = append(subs, s)
		}
	}
	xs.mu.Unlock()
	for _, s := range subs {
		s.Stop()
	}
}

// --- tasks (TaskCreate/TaskUpdate/TaskList/TaskGet) ---

func (xs *XunjianSession) tasksPath() string {
	return filepath.Join(xs.HostRoot, "pipeline", ".xj_tasks.json")
}

func (xs *XunjianSession) loadTasksLocked() {
	data, err := os.ReadFile(xs.tasksPath())
	if err != nil {
		return
	}
	var doc struct {
		Tasks   []xjTask `json:"tasks"`
		TaskSeq int      `json:"task_seq"`
	}
	if json.Unmarshal(data, &doc) == nil {
		xs.tasks = doc.Tasks
		if doc.TaskSeq > xs.taskSeq {
			xs.taskSeq = doc.TaskSeq
		}
	}
}

func (xs *XunjianSession) saveTasksLocked() {
	doc := map[string]any{"tasks": xs.tasks, "task_seq": xs.taskSeq}
	b, _ := json.MarshalIndent(doc, "", "  ")
	tmp := xs.tasksPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, xs.tasksPath())
	}
}

func (xs *XunjianSession) TaskCreate(subject, description, activeForm string) xjTask {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.tasks) == 0 {
		xs.loadTasksLocked()
	}
	xs.taskSeq++
	id := strconv.Itoa(xs.taskSeq)
	now := time.Now().UTC().Format(time.RFC3339)
	t := xjTask{ID: id, Subject: subject, Description: description, ActiveForm: activeForm,
		Status: "pending", CreatedAt: now, UpdatedAt: now}
	xs.tasks = append(xs.tasks, t)
	xs.saveTasksLocked()
	return t
}

func (xs *XunjianSession) TaskUpdate(id string, patch map[string]any) (xjTask, bool) {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.tasks) == 0 {
		xs.loadTasksLocked()
	}
	for i := range xs.tasks {
		if xs.tasks[i].ID != id {
			continue
		}
		if v, ok := patch["subject"].(string); ok && v != "" {
			xs.tasks[i].Subject = v
		}
		if v, ok := patch["description"].(string); ok {
			xs.tasks[i].Description = v
		}
		if v, ok := patch["activeForm"].(string); ok {
			xs.tasks[i].ActiveForm = v
		}
		if v, ok := patch["owner"].(string); ok {
			xs.tasks[i].Owner = v
		}
		if v, ok := patch["status"].(string); ok && v != "" {
			if v == "deleted" {
				xs.tasks = append(xs.tasks[:i], xs.tasks[i+1:]...)
				xs.saveTasksLocked()
				return xjTask{ID: id, Status: "deleted"}, true
			}
			xs.tasks[i].Status = v
		}
		xs.tasks[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		xs.saveTasksLocked()
		return xs.tasks[i], true
	}
	return xjTask{}, false
}

func (xs *XunjianSession) TaskList() []xjTask {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.tasks) == 0 {
		xs.loadTasksLocked()
	}
	out := append([]xjTask(nil), xs.tasks...)
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.Atoi(out[i].ID)
		b, _ := strconv.Atoi(out[j].ID)
		return a < b
	})
	return out
}

// --- crons (CronCreate/CronDelete/CronList) ---

func (xs *XunjianSession) cronsPath() string {
	return filepath.Join(xs.HostRoot, "pipeline", ".xj_crons.json")
}

func (xs *XunjianSession) loadCronsLocked() {
	data, err := os.ReadFile(xs.cronsPath())
	if err != nil {
		return
	}
	var doc struct {
		Crons   []xjCron `json:"crons"`
		CronSeq int      `json:"cron_seq"`
	}
	if json.Unmarshal(data, &doc) == nil {
		xs.crons = doc.Crons
		if doc.CronSeq > xs.cronSeq {
			xs.cronSeq = doc.CronSeq
		}
	}
}

func (xs *XunjianSession) saveCronsLocked() {
	doc := map[string]any{"crons": xs.crons, "cron_seq": xs.cronSeq}
	b, _ := json.MarshalIndent(doc, "", "  ")
	tmp := xs.cronsPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, xs.cronsPath())
	}
}

func (xs *XunjianSession) CronCreate(expr, prompt string, recurring bool) (xjCron, error) {
	if _, err := parseCronExpr(expr); err != nil {
		return xjCron{}, err
	}
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.crons) == 0 {
		xs.loadCronsLocked()
	}
	xs.cronSeq++
	id := fmt.Sprintf("cron-%d", xs.cronSeq)
	c := xjCron{ID: id, Cron: strings.TrimSpace(expr), Prompt: prompt, Recurring: recurring,
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	xs.crons = append(xs.crons, c)
	xs.saveCronsLocked()
	return c, nil
}

func (xs *XunjianSession) CronDelete(id string) bool {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.crons) == 0 {
		xs.loadCronsLocked()
	}
	for i := range xs.crons {
		if xs.crons[i].ID == id {
			xs.crons = append(xs.crons[:i], xs.crons[i+1:]...)
			xs.saveCronsLocked()
			return true
		}
	}
	return false
}

func (xs *XunjianSession) CronList() []xjCron {
	xs.mu.Lock()
	defer xs.mu.Unlock()
	if len(xs.crons) == 0 {
		xs.loadCronsLocked()
	}
	return append([]xjCron(nil), xs.crons...)
}

// cronSchedulerOnce starts the single background ticker that fires session
// crons (xunjian's 守夜人 CronCreate). It runs for the life of the process.
var cronSchedulerOnce sync.Once

func startXunjianCronScheduler() {
	cronSchedulerOnce.Do(func() {
		go func() {
			t := time.NewTicker(10 * time.Second)
			defer t.Stop()
			for range t.C {
				now := time.Now()
				minuteKey := now.Format("2006-01-02T15:04")
				xjSessions.Range(func(_, v any) bool {
					xs := v.(*XunjianSession)
					xs.mu.Lock()
					if len(xs.crons) == 0 {
						xs.mu.Unlock()
						return true
					}
					type fire struct {
						id, prompt string
						recurring  bool
						idx        int
					}
					var fires []fire
					if xs.stopped {
						xs.mu.Unlock()
						return true
					}
					for i := range xs.crons {
						c := &xs.crons[i]
						if c.LastMinute == minuteKey {
							continue
						}
						sched, err := parseCronExpr(c.Cron)
						if err != nil {
							continue
						}
						if !sched.match(now) {
							continue
						}
						c.LastMinute = minuteKey
						fires = append(fires, fire{id: c.ID, prompt: c.Prompt, recurring: c.Recurring, idx: i})
					}
					if len(fires) > 0 {
						xs.saveCronsLocked()
					}
					xs.mu.Unlock()
					for _, f := range fires {
						xs.DeliverToParent(fmt.Sprintf("[Cron %s] %s", f.id, f.prompt))
						if !f.recurring {
							xs.CronDelete(f.id)
						}
					}
					return true
				})
			}
		}()
	})
}

// --- 5-field cron parser (minute hour dom month dow) ---

type cronExpr struct {
	minutes, hours, doms, months, dows map[int]bool
	domStar, dowStar                   bool
}

func parseCronExpr(expr string) (*cronExpr, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields (minute hour dom month dow), got %d", len(fields))
	}
	parseField := func(f string, min, max int, allow7 bool) (map[int]bool, bool, error) {
		out := map[int]bool{}
		star := f == "*"
		for _, part := range strings.Split(f, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			step := 1
			base := part
			if i := strings.Index(part, "/"); i >= 0 {
				base = part[:i]
				n, err := strconv.Atoi(part[i+1:])
				if err != nil || n <= 0 {
					return nil, false, fmt.Errorf("bad step in cron field %q", part)
				}
				step = n
			}
			lo, hi := min, max
			if base != "*" {
				if i := strings.Index(base, "-"); i >= 0 {
					a, err1 := strconv.Atoi(base[:i])
					b, err2 := strconv.Atoi(base[i+1:])
					if err1 != nil || err2 != nil {
						return nil, false, fmt.Errorf("bad range in cron field %q", part)
					}
					lo, hi = a, b
				} else {
					v, err := strconv.Atoi(base)
					if err != nil {
						return nil, false, fmt.Errorf("bad value in cron field %q", part)
					}
					lo, hi = v, v
				}
			}
			if lo < min || hi > max || lo > hi {
				return nil, false, fmt.Errorf("cron field %q out of range %d-%d", part, min, max)
			}
			for v := lo; v <= hi; v += step {
				out[v] = true
				if allow7 && v == 7 {
					out[0] = true
				}
			}
		}
		if len(out) == 0 {
			return nil, false, fmt.Errorf("empty cron field %q", f)
		}
		return out, star, nil
	}
	var ce cronExpr
	var err error
	if ce.minutes, _, err = parseField(fields[0], 0, 59, false); err != nil {
		return nil, err
	}
	if ce.hours, _, err = parseField(fields[1], 0, 23, false); err != nil {
		return nil, err
	}
	if ce.doms, ce.domStar, err = parseField(fields[2], 1, 31, false); err != nil {
		return nil, err
	}
	if ce.months, _, err = parseField(fields[3], 1, 12, false); err != nil {
		return nil, err
	}
	if ce.dows, ce.dowStar, err = parseField(fields[4], 0, 7, true); err != nil {
		return nil, err
	}
	return &ce, nil
}

func (c *cronExpr) match(t time.Time) bool {
	if !c.minutes[t.Minute()] || !c.hours[t.Hour()] || !c.months[int(t.Month())] {
		return false
	}
	domOK := c.doms[t.Day()]
	dowOK := c.dows[int(t.Weekday())]
	// Standard cron: if both dom and dow are restricted, either may match.
	if !c.domStar && !c.dowStar {
		return domOK || dowOK
	}
	return domOK && dowOK
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// xunjianRoleKey carries the calling subagent's role through ctx so the Agent
// and SendMessage tools know who is calling.
type xunjianRoleKey struct{}

func withXunjianRole(ctx context.Context, role string) context.Context {
	return context.WithValue(ctx, xunjianRoleKey{}, role)
}

func xunjianRoleFromContext(ctx context.Context) string {
	v, _ := ctx.Value(xunjianRoleKey{}).(string)
	return v
}

// compile-time assertion that the runtime file's imports stay used.
var _ = context.Background
var _ = llm.Message{}
