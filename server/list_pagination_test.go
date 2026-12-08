package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestParseListPageParams(t *testing.T) {
	p, l, o := parseListPageParams(url.Values{}, 50, 200)
	if p != 1 || l != 50 || o != 0 {
		t.Fatalf("defaults got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"page": {"3"}, "limit": {"20"}}, 50, 200)
	if p != 3 || l != 20 || o != 40 {
		t.Fatalf("page+limit got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"size": {"999"}, "page": {"0"}}, 50, 200)
	if p != 1 || l != 200 || o != 0 {
		t.Fatalf("clamp got (%d,%d,%d)", p, l, o)
	}
	p, l, o = parseListPageParams(url.Values{"offset": {"40"}, "limit": {"20"}}, 50, 200)
	if p != 3 || l != 20 || o != 40 {
		t.Fatalf("offset got (%d,%d,%d)", p, l, o)
	}
}

func TestListEndpointsPaginationAndLegacyCompat(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()

	var createdTaskIDs []int64
	defer func() {
		for _, id := range createdTaskIDs {
			_ = m.pg.DeleteTask(id)
		}
	}()
	for i := 1; i <= 5; i++ {
		task, err := m.CreateTask(fmt.Sprintf("pagination-test-%d", i), "goal", nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := strconv.ParseInt(task.ID, 10, 64); err == nil {
			createdTaskIDs = append(createdTaskIDs, id)
		}
	}

	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	getJSON := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		return rec
	}

	// Legacy GET /api/tasks without pagination params must NOT return empty and must cap page_size.
	var legacyTasks struct {
		Tasks    []TaskDTO `json:"tasks"`
		Total    int       `json:"total"`
		AllTotal int       `json:"all_total"`
		Page     int       `json:"page"`
		PageSize int       `json:"page_size"`
	}
	if err := json.Unmarshal(getJSON("/api/tasks").Body.Bytes(), &legacyTasks); err != nil {
		t.Fatal(err)
	}
	if len(legacyTasks.Tasks) == 0 || legacyTasks.Total < 5 || legacyTasks.Page != 1 || legacyTasks.PageSize != defaultListPageSize {
		t.Fatalf("unexpected legacy /api/tasks: len=%d total=%d page=%d size=%d", len(legacyTasks.Tasks), legacyTasks.Total, legacyTasks.Page, legacyTasks.PageSize)
	}

	// Filtered + paginated GET /api/tasks
	var page1, page2 struct {
		Tasks   []TaskDTO `json:"tasks"`
		Total   int       `json:"total"`
		Page    int       `json:"page"`
		HasMore bool      `json:"has_more"`
	}
	if err := json.Unmarshal(getJSON("/api/tasks?q=pagination-test-&page=1&limit=2").Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(getJSON("/api/tasks?q=pagination-test-&page=2&limit=2").Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if page1.Total != 5 || len(page1.Tasks) != 2 || !page1.HasMore {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if page2.Total != 5 || len(page2.Tasks) != 2 || !page2.HasMore {
		t.Fatalf("unexpected page2: %+v", page2)
	}
	if page1.Tasks[0].ID == page2.Tasks[0].ID {
		t.Fatalf("page1 and page2 overlapped: %s == %s", page1.Tasks[0].ID, page2.Tasks[0].ID)
	}

	// Conversations pagination + legacy compat
	var convIDs []int64
	defer func() {
		for _, id := range convIDs {
			_ = m.pg.DeleteConversation(id)
		}
	}()
	for i := 1; i <= 3; i++ {
		c, err := m.pg.CreateConversation("auto", fmt.Sprintf("pg-conv-%d", i), nil)
		if err != nil {
			t.Fatal(err)
		}
		convIDs = append(convIDs, c.ID)
	}
	var convPage struct {
		Conversations []json.RawMessage `json:"conversations"`
		Total         int               `json:"total"`
		HasMore       bool              `json:"has_more"`
	}
	if err := json.Unmarshal(getJSON("/api/conversations?q=pg-conv-&page=1&limit=2").Body.Bytes(), &convPage); err != nil {
		t.Fatal(err)
	}
	if convPage.Total != 3 || len(convPage.Conversations) != 2 || !convPage.HasMore {
		t.Fatalf("unexpected conversations page: total=%d len=%d has_more=%v", convPage.Total, len(convPage.Conversations), convPage.HasMore)
	}

	// Schedules pagination
	var schedIDs []int64
	defer func() {
		for _, id := range schedIDs {
			_ = m.pg.DeleteTaskSchedule(id)
		}
	}()
	for i := 1; i <= 3; i++ {
		sc, err := m.pg.CreateTaskSchedule(db.TaskScheduleInput{
			Name:         fmt.Sprintf("pg-sched-%d", i),
			Enabled:      false,
			TimezoneMode: "beijing",
			ScheduleType: "weekly",
			Weekdays:     []int{1},
			StartTime:    "10:00",
			TaskIDs:      []int64{},
		})
		if err != nil {
			t.Fatal(err)
		}
		schedIDs = append(schedIDs, sc.ID)
	}
	var schedPage struct {
		Schedules []json.RawMessage `json:"schedules"`
		Total     int               `json:"total"`
		HasMore   bool              `json:"has_more"`
	}
	if err := json.Unmarshal(getJSON("/api/schedules?q=pg-sched-&page=1&limit=2").Body.Bytes(), &schedPage); err != nil {
		t.Fatal(err)
	}
	if schedPage.Total != 3 || len(schedPage.Schedules) != 2 || !schedPage.HasMore {
		t.Fatalf("unexpected schedules page: total=%d len=%d has_more=%v", schedPage.Total, len(schedPage.Schedules), schedPage.HasMore)
	}

	// Companies pagination + legacy bare-array compatibility
	cs := s.companyStore()
	var compIDs []int64
	defer func() {
		for _, id := range compIDs {
			_ = cs.DeleteCompany(id)
		}
	}()
	for i := 1; i <= 3; i++ {
		id, _, err := cs.UpsertCompany(fmt.Sprintf("pg-company-%d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		compIDs = append(compIDs, id)
	}
	var legacyCompanies []json.RawMessage
	if err := json.Unmarshal(getJSON("/api/companies").Body.Bytes(), &legacyCompanies); err != nil {
		t.Fatalf("legacy /api/companies should return JSON array: %v", err)
	}
	if len(legacyCompanies) < 3 {
		t.Fatalf("legacy /api/companies unexpectedly short: %d", len(legacyCompanies))
	}
	var compPage struct {
		Items   []json.RawMessage `json:"items"`
		Total   int               `json:"total"`
		HasMore bool              `json:"has_more"`
	}
	if err := json.Unmarshal(getJSON("/api/companies?q=pg-company-&page=1&limit=2").Body.Bytes(), &compPage); err != nil {
		t.Fatal(err)
	}
	if compPage.Total != 3 || len(compPage.Items) != 2 || !compPage.HasMore {
		t.Fatalf("unexpected companies page: total=%d len=%d has_more=%v", compPage.Total, len(compPage.Items), compPage.HasMore)
	}
}
