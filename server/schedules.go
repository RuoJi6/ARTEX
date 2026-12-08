package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

type scheduleRequest struct {
	Name             string  `json:"name"`
	Enabled          *bool   `json:"enabled,omitempty"`
	TimezoneMode     string  `json:"timezone_mode"`
	ScheduleType     string  `json:"schedule_type"`
	RunDate          string  `json:"run_date"`
	EndDate          string  `json:"end_date"`
	Weekdays         []int   `json:"weekdays"`
	StartTime        string  `json:"start_time"`
	EndTime          string  `json:"end_time"`
	StartImmediately bool    `json:"start_immediately"`
	ProxyMode        string  `json:"proxy_mode,omitempty"`
	ProxyPoolID      string  `json:"proxy_pool_id,omitempty"`
	ProxyURL         string  `json:"proxy_url,omitempty"`
	TaskIDs          []int64 `json:"task_ids"`
}

func (s *Server) scheduleInput(req scheduleRequest, existing *db.TaskSchedule) db.TaskScheduleInput {
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}
	proxyMode := strings.ToLower(strings.TrimSpace(req.ProxyMode))
	proxyPoolID := strings.TrimSpace(req.ProxyPoolID)
	proxyURL := strings.TrimSpace(req.ProxyURL)
	if proxyMode == "" {
		if existing != nil && existing.ProxyMode != "" {
			proxyMode = existing.ProxyMode
			if proxyPoolID == "" && proxyURL == "" {
				proxyPoolID = existing.ProxyPoolID
				proxyURL = existing.ProxyURL
			}
		} else {
			proxyMode = "inherit"
		}
	}
	return db.TaskScheduleInput{Name: req.Name, Enabled: enabled, TimezoneMode: req.TimezoneMode, ScheduleType: req.ScheduleType,
		RunDate: req.RunDate, EndDate: req.EndDate, Weekdays: req.Weekdays, StartTime: req.StartTime, EndTime: req.EndTime,
		StartImmediately: req.StartImmediately, ProxyMode: proxyMode, ProxyPoolID: proxyPoolID, ProxyURL: proxyURL, TaskIDs: req.TaskIDs}
}

func (s *Server) validateScheduleProxy(in *db.TaskScheduleInput, existing *db.TaskSchedule) error {
	inMode := strings.ToLower(strings.TrimSpace(in.ProxyMode))
	if inMode == "" {
		inMode = "inherit"
	}
	inPoolID := strings.TrimSpace(in.ProxyPoolID)
	inURL := strings.TrimSpace(in.ProxyURL)

	var prev *ContainerProxyRoute
	if existing != nil {
		oldMode := strings.ToLower(strings.TrimSpace(existing.ProxyMode))
		if oldMode == "" {
			oldMode = "inherit"
		}
		oldPoolID := strings.TrimSpace(existing.ProxyPoolID)
		oldURL := strings.TrimSpace(existing.ProxyURL)
		prev = &ContainerProxyRoute{
			Mode:        oldMode,
			ProxyPoolID: oldPoolID,
			ProxyURL:    oldURL,
		}
		// Allow editing/rescheduling an existing plan without re-validating unchanged proxy routes
		// (e.g. dragging a schedule whose proxy_mode is already "pool" when the live pool is temporarily empty).
		if inMode == oldMode {
			switch oldMode {
			case "inherit", "direct", "pool":
				in.ProxyMode = oldMode
				in.ProxyPoolID = ""
				in.ProxyURL = ""
				return nil
			case "proxy":
				if oldPoolID != "" && inPoolID == oldPoolID && inURL == "" {
					in.ProxyMode = "proxy"
					in.ProxyPoolID = oldPoolID
					in.ProxyURL = ""
					return nil
				}
				if oldPoolID == "" && inPoolID == "" && oldURL != "" && (inURL == oldURL || strings.Contains(inURL, "***")) {
					in.ProxyMode = "proxy"
					in.ProxyPoolID = ""
					in.ProxyURL = oldURL
					return nil
				}
			}
		}
	}
	norm, err := s.validateAndNormalizeProxyRoute(ProxyRouteInput{
		Mode:        inMode,
		ProxyPoolID: inPoolID,
		ProxyURL:    inURL,
	}, prev)
	if err != nil {
		return err
	}
	in.ProxyMode = norm.Mode
	in.ProxyPoolID = norm.ProxyPoolID
	in.ProxyURL = norm.ProxyURL
	return nil
}

func (s *Server) applyScheduleProxyToTasks(item *db.TaskSchedule) {
	if item == nil || len(item.TaskIDs) == 0 {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(item.ProxyMode))
	if mode == "" || mode == "inherit" {
		return
	}
	req := ProxyRouteInput{
		Mode:        mode,
		ProxyPoolID: item.ProxyPoolID,
		ProxyURL:    item.ProxyURL,
		Note:        fmt.Sprintf("schedule #%d", item.ID),
	}
	for _, taskID := range item.TaskIDs {
		if taskID <= 0 {
			continue
		}
		_, _ = s.setContainerProxyRoute("task", strconv.FormatInt(taskID, 10), req)
	}
}

func parseScheduleID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func (s *Server) scheduleDTO(item *db.TaskSchedule) map[string]any {
	safe := *item
	if safe.ProxyURL != "" {
		safe.ProxyURL = maskSecrets(safe.ProxyURL)
	}
	raw, _ := json.Marshal(&safe)
	var dto map[string]any
	_ = json.Unmarshal(raw, &dto)
	var routePtr *ContainerProxyRoute
	if item.ProxyMode != "" && item.ProxyMode != "inherit" {
		routePtr = &ContainerProxyRoute{
			Mode:        item.ProxyMode,
			ProxyPoolID: item.ProxyPoolID,
			ProxyURL:    item.ProxyURL,
		}
	}
	eff, _ := s.effectiveProxyDisplay(routePtr)
	dto["effective_proxy"] = eff
	window := evaluateScheduleWindow(item, time.Now())
	if stats, err := s.m.pg.ScheduleRunStats(item.ID); err == nil {
		dto["run_count"] = stats.RunCount
		if stats.LastRunAt != nil {
			dto["last_run_at"] = stats.LastRunAt
		}
	}
	dto["timezone"] = scheduleLocation(item.TimezoneMode).String()
	dto["server_time"] = time.Now()
	if item.Enabled && item.Status != "completed" {
		dto["next_start"] = window.nextStart
		dto["next_end"] = window.nextEnd
	}
	return dto
}
func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, limit, offset := parseListPageParams(q, defaultListPageSize, maxListPageSize)
	items, total, err := s.m.pg.ListTaskSchedulesPage(q.Get("q"), limit, offset)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	dtos := make([]map[string]any, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, s.scheduleDTO(item))
	}
	srvTime, srvTZ, srvOffset := serverClockMeta(time.Now())
	writeJSON(w, 200, map[string]any{
		"schedules":                 dtos,
		"total":                     total,
		"page":                      page,
		"page_size":                 limit,
		"has_more":                  offset+len(dtos) < total,
		"server_time":               srvTime,
		"server_timezone":           srvTZ,
		"server_utc_offset_minutes": srvOffset,
	})
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := parseScheduleID(r)
	if err != nil {
		writeErr(w, 400, "计划编号无效")
		return
	}
	item, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		writeErr(w, 404, "计划不存在")
		return
	}
	history, err := s.m.pg.ListScheduleHistory(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	dto := s.scheduleDTO(item)
	dto["history"] = history
	writeJSON(w, 200, dto)
}

func decodeSchedule(r *http.Request) (scheduleRequest, error) {
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, fmt.Errorf("bad json: %w", err)
	}
	if req.Enabled == nil {
		v := true
		req.Enabled = &v
	}
	return req, nil
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	req, err := decodeSchedule(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	input := s.scheduleInput(req, nil)
	if err := s.validateScheduleProxy(&input, nil); err != nil {
		writeProxyRouteErr(w, 400, err)
		return
	}
	item, err := s.m.pg.CreateTaskSchedule(input)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.applyScheduleProxyToTasks(item)
	if req.StartImmediately && item.Enabled {
		s.runScheduleTasks(item)
	}
	writeJSON(w, 201, s.scheduleDTO(item))
}

func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := parseScheduleID(r)
	if err != nil {
		writeErr(w, 400, "计划编号无效")
		return
	}
	old, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		writeErr(w, 404, "计划不存在")
		return
	}
	req, err := decodeSchedule(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	input := s.scheduleInput(req, old)
	if err := s.validateScheduleProxy(&input, old); err != nil {
		writeProxyRouteErr(w, 400, err)
		return
	}
	item, err := s.m.pg.UpdateTaskSchedule(id, input)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.applyScheduleProxyToTasks(item)
	writeJSON(w, 200, s.scheduleDTO(item))
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := parseScheduleID(r)
	if err != nil {
		writeErr(w, 400, "计划编号无效")
		return
	}
	if err := s.m.pg.DeleteTaskSchedule(id); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) setScheduleEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	id, err := parseScheduleID(r)
	if err != nil {
		writeErr(w, 400, "计划编号无效")
		return
	}
	if err := s.m.pg.SetTaskScheduleEnabled(id, enabled); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if enabled {
		if item, err := s.m.pg.GetTaskSchedule(id); err == nil {
			if item.StartImmediately {
				s.runScheduleTasks(item)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": enabled})
}

func (s *Server) pauseSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScheduleEnabled(w, r, false)
}
func (s *Server) resumeSchedule(w http.ResponseWriter, r *http.Request) {
	s.setScheduleEnabled(w, r, true)
}

func (s *Server) runScheduleNow(w http.ResponseWriter, r *http.Request) {
	id, err := parseScheduleID(r)
	if err != nil {
		writeErr(w, 400, "计划编号无效")
		return
	}
	item, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		writeErr(w, 404, "计划不存在")
		return
	}
	if err := s.m.pg.MarkTaskScheduleManual(id); err != nil {
		writeErr(w, 500, "无法启动计划任务")
		return
	}
	_ = s.m.pg.RecordScheduleHistory(id, 0, "running", true, "手动立即运行")
	started, errors := s.runScheduleTasksNow(item)
	writeJSON(w, 200, map[string]any{"ok": true, "started": started, "errors": errors})
}

func (s *Server) runScheduleTasks(item *db.TaskSchedule) (int, []string) {
	return s.startScheduleTasks(item, false)
}

func (s *Server) runScheduleTasksNow(item *db.TaskSchedule) (int, []string) {
	return s.startScheduleTasks(item, true)
}

func (s *Server) startScheduleTasks(item *db.TaskSchedule, forceManualPause bool) (int, []string) {
	s.applyScheduleProxyToTasks(item)
	started := 0
	errors := []string{}
	for _, taskID := range item.TaskIDs {
		t, ok := s.m.Task(strconv.FormatInt(taskID, 10))
		if !ok {
			errors = append(errors, fmt.Sprintf("任务 #%d 未找到", taskID))
			continue
		}
		state := t.lifecycleSnapshot()
		if db.IsTerminal(state.Status) {
			errors = append(errors, fmt.Sprintf("任务 #%d 已结束，无法立即运行", taskID))
			continue
		}
		if !state.Paused {
			started++
			continue
		}
		managed, err := s.m.pg.TaskPausedBySchedule(taskID)
		if err != nil {
			errors = append(errors, fmt.Sprintf("任务 #%d 状态读取失败", taskID))
			_ = s.m.pg.RecordScheduleHistory(item.ID, taskID, "resume", false, "状态读取失败")
			continue
		}
		if !managed && !forceManualPause {
			errors = append(errors, fmt.Sprintf("任务 #%d 由人工暂停，计划不能强制恢复", taskID))
			_ = s.m.pg.RecordScheduleHistory(item.ID, taskID, "resume", false, "人工暂停优先")
			continue
		}
		_, err = s.applyTaskControlWithCause(t, "resume", agent.AbortPausedByOrchestrator)
		if err != nil {
			errors = append(errors, fmt.Sprintf("任务 #%d：%s", taskID, err.Error()))
			_ = s.m.pg.RecordScheduleHistory(item.ID, taskID, "resume", false, err.Error())
			continue
		}
		started++
		_ = s.m.pg.SetSchedulePaused(item.ID, taskID, false)
		message := "立即运行"
		if !managed && forceManualPause {
			message = "立即运行（显式恢复人工暂停）"
		}
		_ = s.m.pg.RecordScheduleHistory(item.ID, taskID, "resume", true, message)
	}
	return started, errors
}

// scheduleRequestFromTask is used by the task creation handler without making
// the public task API depend on database internals.
func scheduleRequestFromTask(raw json.RawMessage) (*scheduleRequest, error) {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var req scheduleRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	return &req, nil
}
