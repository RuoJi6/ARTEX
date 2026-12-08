package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The supervisor, the verifier and the reporter run in their own conversations.
// Those conversations had no link back to the task that triggered them, so the
// only way to find them was the global chat list, sorted by whoever talked last.
func TestConversationsFilterByTask(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	td := t.TempDir()
	s := New(context.Background(), m, td, td, td)
	h := s.Handler()
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	task, err := m.CreateTask("conversations by task", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })

	bound, err := m.pg.CreateConversation("reporter", "bound to task", nil)
	if err != nil {
		t.Fatal(err)
	}
	global, err := m.pg.CreateConversation("reporter", "global chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec("DELETE FROM conversations WHERE id = ANY($1)", []int64{bound.ID, global.ID})
	})
	if err := m.pg.SetConversationTask(bound.ID, id); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("GET", "/api/conversations?task_id="+task.ID, nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Conversations []db.Conversation `json:"conversations"`
		Total         int               `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if len(out.Conversations) != 1 || out.Conversations[0].ID != bound.ID {
		t.Fatalf("filter returned %d conversations, want only %d: %s", len(out.Conversations), bound.ID, rec.Body.String())
	}
	if out.Conversations[0].TaskID != id {
		t.Fatalf("conversation task_id = %d, want %d", out.Conversations[0].TaskID, id)
	}
}