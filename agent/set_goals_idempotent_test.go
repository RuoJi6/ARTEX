package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

var goalAddedRe = regexp.MustCompile(`goal added: (\d+)`)

func goalIDsOf(t *testing.T, body string) []int64 {
	t.Helper()
	if m := goalAddedRe.FindStringSubmatch(body); m != nil {
		v, _ := strconv.ParseInt(m[1], 10, 64)
		return []int64{v}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("unexpected set_goals result %q: %v", body, err)
	}
	list, _ := m["ids"].([]any)
	out := make([]int64, 0, len(list))
	for _, v := range list {
		if f, ok := v.(float64); ok {
			out = append(out, int64(f))
		}
	}
	return out
}

// set_goals is called by the goals agent, and the same objective comes back on a
// retry or twice inside one batch. Every copy becomes its own goal node, so one
// task ends up carrying the objective three times and each copy needs evidence
// before the task can be closed.
func TestSetGoalsIsIdempotent(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("goals idempotent", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)
	tool := tools.setGoals()

	call := func(in string) []int64 {
		t.Helper()
		res, err := tool.Call(context.Background(), json.RawMessage(in), nil)
		if err != nil {
			t.Fatalf("set_goals: %v", err)
		}
		return goalIDsOf(t, res.Flatten())
	}

	first := call(`{"text":"document the exposed services with evidence"}`)
	// Same goal again, different spacing and case: a retry, not a new goal.
	second := call(`{"text":"  Document the   exposed services WITH evidence "}`)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("expected one id per call, got %v and %v", first, second)
	}
	if first[0] != second[0] {
		t.Fatalf("retry created a new goal: %d then %d", first[0], second[0])
	}

	batch := call(`{"goals":[{"text":"verify the TLS configuration"},{"text":"Verify the TLS configuration"}]}`)
	if len(batch) != 2 || batch[0] == 0 || batch[0] != batch[1] {
		t.Fatalf("duplicate inside a batch was not collapsed: %v", batch)
	}

	goals, err := store.ListByKind(db.KindGoal, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 2 {
		texts := make([]string, 0, len(goals))
		for _, g := range goals {
			var p map[string]any
			_ = json.Unmarshal(g.Payload, &p)
			if s, ok := p["text"].(string); ok {
				texts = append(texts, s)
			}
		}
		t.Fatalf("expected 2 goals, got %d: %v", len(goals), texts)
	}
}
