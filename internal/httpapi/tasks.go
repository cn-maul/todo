package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/cn-maul/todo/internal/task"
)

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := task.ListFilter{
		Query:        q.Get("q"),
		UpdatedSince: q.Get("updated_since"),
	}
	if v := q.Get("status"); v != "" {
		st := task.Status(v)
		if !st.Valid() {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid status")
			return
		}
		f.Status = st
	}
	if v := q.Get("include_deleted"); v != "" {
		include, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "include_deleted must be a boolean")
			return
		}
		f.IncludeDeleted = include
	}

	items, err := s.tasks.List(r.Context(), f)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	out := make([]taskSummaryJSON, 0, len(items))
	for _, t := range items {
		out = append(out, toTaskSummaryJSON(t))
	}
	writeJSON(w, http.StatusOK, taskListJSON{
		Items:      out,
		Count:      len(out),
		ServerTime: task.Now(),
	})
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title    string      `json:"title"`
		Status   task.Status `json:"status"`
		NextStep string      `json:"next_step"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.tasks.Create(r.Context(), task.CreateInput{
		Title:    body.Title,
		Status:   body.Status,
		NextStep: body.NextStep,
	}, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/tasks/"+t.Ref)
	writeJSON(w, http.StatusCreated, toTaskJSON(*t))
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Get(r.Context(), r.PathValue("ref"))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title     *string      `json:"title"`
		NextStep  *string      `json:"next_step"`
		Status    *task.Status `json:"status"`
		SortOrder *int         `json:"sort_order"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.tasks.Update(r.Context(), r.PathValue("ref"), task.UpdateInput{
		Title:     body.Title,
		NextStep:  body.NextStep,
		Status:    body.Status,
		SortOrder: body.SortOrder,
	}, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	if err := s.tasks.Delete(r.Context(), r.PathValue("ref"), "user"); err != nil {
		s.taskError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	t, err := s.tasks.Complete(r.Context(), r.PathValue("ref"), body.Force, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) blockTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.tasks.Block(r.Context(), r.PathValue("ref"), body.Reason, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) unblockTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Unblock(r.Context(), r.PathValue("ref"), "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	t, err := s.tasks.Cancel(r.Context(), r.PathValue("ref"), body.Reason, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) restoreTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Restore(r.Context(), r.PathValue("ref"), "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toTaskJSON(*t))
}

func (s *Server) addSubtask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title     string `json:"title"`
		SortOrder *int   `json:"sort_order"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	st, err := s.tasks.AddSubtask(r.Context(), r.PathValue("ref"), task.SubtaskInput{
		Title:     body.Title,
		SortOrder: body.SortOrder,
	}, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toSubtaskJSON(*st))
}

func (s *Server) updateSubtask(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Title     *string `json:"title"`
		Done      *bool   `json:"done"`
		SortOrder *int    `json:"sort_order"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	st, err := s.tasks.UpdateSubtask(r.Context(), id, task.SubtaskUpdate{
		Title:     body.Title,
		Done:      body.Done,
		SortOrder: body.SortOrder,
	}, "user")
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toSubtaskJSON(*st))
}

func (s *Server) deleteSubtask(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.tasks.DeleteSubtask(r.Context(), id, "user"); err != nil {
		s.taskError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := task.LogFilter{TaskRef: q.Get("task")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > task.MaxLogLimit {
			writeError(w, http.StatusBadRequest, "invalid_request",
				fmt.Sprintf("limit must be between 1 and %d", task.MaxLogLimit))
			return
		}
		f.Limit = n
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "before must be a positive integer")
			return
		}
		f.Before = n
	}

	items, err := s.tasks.Logs(r.Context(), f)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	out := make([]auditLogJSON, 0, len(items))
	for _, l := range items {
		out = append(out, toAuditLogJSON(l))
	}
	writeJSON(w, http.StatusOK, auditLogListJSON{Items: out, Count: len(out)})
}

func (s *Server) taskError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *task.ValidationError
	var oe *task.OpenSubtasksError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid_request", ve.Message)
	case errors.As(err, &oe):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{
				"code":    "open_subtasks",
				"message": fmt.Sprintf("%d unfinished subtasks; retry with force", oe.Count),
			},
			"open_subtasks": oe.Count,
		})
	case errors.Is(err, task.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "task not found")
	case errors.Is(err, task.ErrSubtaskLimit):
		writeError(w, http.StatusConflict, "subtask_limit",
			fmt.Sprintf("a task may have at most %d subtasks", task.MaxSubtasksPerTask))
	case errors.Is(err, task.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "operation not allowed in the current state")
	default:
		s.log.Error("task request failed",
			"request_id", requestIDFrom(r.Context()),
			"error", err,
		)
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return false
	}
	return true
}

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
	return false
}

func parsePathID(w http.ResponseWriter, r *http.Request, field string) (int64, bool) {
	v := r.PathValue(field)
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid "+field)
		return 0, false
	}
	return id, true
}
