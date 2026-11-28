package chat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/cn-maul/rosetta"

	"github.com/cn-maul/todo/internal/task"
)

type toolResult struct {
	OK        bool         `json:"ok"`
	Action    string       `json:"action,omitempty"`
	Task      *TaskView    `json:"task,omitempty"`
	Subtask   *SubtaskView `json:"subtask,omitempty"`
	Tasks     []TaskView   `json:"tasks,omitempty"`
	Count     int          `json:"count,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
	Error     string       `json:"error,omitempty"`
	Message   string       `json:"message,omitempty"`
}

type confirmRequest struct {
	Tool    string
	Args    json.RawMessage
	Summary string
}

type execution struct {
	Result  toolResult
	Task    *task.Task
	Action  string
	Summary string
	Confirm *confirmRequest
}

var chatTools = []rosetta.ToolDefinition{
	toolDef("list_tasks", "按状态或关键词查询任务，返回任务列表和子任务计数。", `{
		"type":"object",
		"properties":{
			"status":{"type":"string","enum":["active","todo","done","cancelled"],"description":"只返回该状态的任务"},
			"query":{"type":"string","maxLength":200,"description":"标题或下一步中的关键词"}
		},
		"additionalProperties":false
	}`),
	toolDef("get_task", "读取单个任务详情，包含全部子任务的 subtask_id。", `{
		"type":"object",
		"properties":{"ref":{"type":"string","description":"任务编号，例如 T001"}},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("create_task", "新建任务，由服务端分配 T 编号。", `{
		"type":"object",
		"properties":{
			"title":{"type":"string","maxLength":200},
			"next_step":{"type":"string","maxLength":500,"description":"一个具体、可立即执行的下一步"},
			"status":{"type":"string","enum":["todo","active"],"description":"默认 todo"}
		},
		"required":["title"],
		"additionalProperties":false
	}`),
	toolDef("update_task", "修改任务标题或下一步；只传需要修改的字段。", `{
		"type":"object",
		"properties":{
			"ref":{"type":"string"},
			"title":{"type":"string","maxLength":200},
			"next_step":{"type":"string","maxLength":500}
		},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("complete_task", "把任务标记为已完成。若还有未完成子任务，会转为用户确认流程。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"}},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("block_task", "记录任务受阻及原因。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"},"reason":{"type":"string","maxLength":500}},
		"required":["ref","reason"],
		"additionalProperties":false
	}`),
	toolDef("unblock_task", "解除任务受阻标记。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"}},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("cancel_task", "取消任务并保留记录，必须给出原因。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"},"reason":{"type":"string","maxLength":500}},
		"required":["ref","reason"],
		"additionalProperties":false
	}`),
	toolDef("delete_task", "软删除任务。危险操作，服务端会先要求用户确认。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"},"reason":{"type":"string","maxLength":500}},
		"required":["ref","reason"],
		"additionalProperties":false
	}`),
	toolDef("restore_task", "从回收站恢复已删除的任务。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"}},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("reopen_task", "重新打开已完成或已取消的任务，使其回到待办状态。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"}},
		"required":["ref"],
		"additionalProperties":false
	}`),
	toolDef("add_subtask", "给任务添加一个子任务（单层，最多 50 条）。", `{
		"type":"object",
		"properties":{"ref":{"type":"string"},"title":{"type":"string","maxLength":200}},
		"required":["ref","title"],
		"additionalProperties":false
	}`),
	toolDef("update_subtask", "修改子任务标题或排序；subtask_id 必须来自 get_task。", `{
		"type":"object",
		"properties":{
			"subtask_id":{"type":"integer","minimum":1},
			"title":{"type":"string","maxLength":200},
			"sort_order":{"type":"integer"}
		},
		"required":["subtask_id"],
		"additionalProperties":false
	}`),
	toolDef("set_subtask_done", "勾选或取消勾选子任务。", `{
		"type":"object",
		"properties":{
			"subtask_id":{"type":"integer","minimum":1},
			"done":{"type":"boolean"}
		},
		"required":["subtask_id","done"],
		"additionalProperties":false
	}`),
	toolDef("delete_subtask", "删除子任务，保留审计记录。", `{
		"type":"object",
		"properties":{"subtask_id":{"type":"integer","minimum":1}},
		"required":["subtask_id"],
		"additionalProperties":false
	}`),
}

func toolDef(name, description, parameters string) rosetta.ToolDefinition {
	return rosetta.ToolDefinition{
		Name:        name,
		Description: description,
		Parameters:  json.RawMessage(parameters),
	}
}

func toolDefinitionByName(name string) (rosetta.ToolDefinition, bool) {
	for _, def := range chatTools {
		if def.Name == name {
			return def, true
		}
	}
	return rosetta.ToolDefinition{}, false
}

// requiresConfirmation lists tools that never run without an explicit user
// approval. complete_task is handled separately because it only needs
// confirmation when open subtasks exist.
func requiresConfirmation(name string) bool {
	switch name {
	case "delete_task", "cancel_task":
		return true
	}
	return false
}

// prepareConfirm turns a dangerous call into a pending action instead of
// executing it. The server re-derives the arguments from the database, so the
// model cannot smuggle extra fields into the approved call.
func (t *Turn) prepareConfirm(ctx context.Context, name string, args json.RawMessage) (*confirmRequest, error) {
	switch name {
	case "delete_task", "cancel_task":
		var in struct {
			Ref    string `json:"ref"`
			Reason string `json:"reason"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Reason) == "" {
			return nil, invalid("reason", "is required")
		}
		item, err := t.svc.tasks.Get(ctx, in.Ref)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(map[string]any{"ref": item.Ref, "reason": strings.TrimSpace(in.Reason)})
		verb := "删除"
		if name == "cancel_task" {
			verb = "取消"
		}
		return &confirmRequest{
			Tool:    name,
			Args:    payload,
			Summary: fmt.Sprintf("%s %s「%s」？", verb, item.Ref, item.Title),
		}, nil
	}
	return nil, nil
}

// executeTool runs one validated tool call. confirmed is true only when the
// server is executing a pending action the user explicitly approved; it is
// never derived from model-provided arguments.
func (t *Turn) executeTool(ctx context.Context, name string, args json.RawMessage, confirmed bool) (execution, error) {
	switch name {
	case "list_tasks":
		var in struct {
			Status string `json:"status"`
			Query  string `json:"query"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		filter := task.ListFilter{Query: in.Query}
		if in.Status != "" {
			status := task.Status(in.Status)
			if !status.Valid() {
				return toolError(invalid("status", "invalid status")), nil
			}
			filter.Status = status
		}
		items, err := t.svc.tasks.List(ctx, filter)
		if err != nil {
			return t.classify(err)
		}
		out := make([]TaskView, 0, len(items))
		for i := range items {
			out = append(out, *toTaskView(&items[i]))
		}
		truncated := false
		if len(out) > toolResultLimit {
			out = out[:toolResultLimit]
			truncated = true
		}
		message := fmt.Sprintf("共 %d 条任务", len(items))
		if truncated {
			message = fmt.Sprintf("共 %d 条任务，仅返回前 %d 条", len(items), len(out))
		}
		return execution{
			Result:  toolResult{OK: true, Tasks: out, Count: len(items), Truncated: truncated, Message: message},
			Action:  "",
			Summary: fmt.Sprintf("找到 %d 条任务", len(items)),
		}, nil

	case "get_task":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Get(ctx, in.Ref)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Task: view},
			Summary: "读取 " + item.Ref,
		}, nil

	case "create_task":
		var in struct {
			Title    string      `json:"title"`
			NextStep string      `json:"next_step"`
			Status   task.Status `json:"status"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Create(ctx, task.CreateInput{
			Title: in.Title, NextStep: in.NextStep, Status: in.Status,
		}, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "created", Task: view},
			Task:    item,
			Action:  "created",
			Summary: fmt.Sprintf("创建 %s「%s」", item.Ref, item.Title),
		}, nil

	case "update_task":
		var in struct {
			Ref      string  `json:"ref"`
			Title    *string `json:"title"`
			NextStep *string `json:"next_step"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Update(ctx, in.Ref, task.UpdateInput{
			Title: in.Title, NextStep: in.NextStep,
		}, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "updated", Task: view},
			Task:    item,
			Action:  "updated",
			Summary: "更新 " + item.Ref,
		}, nil

	case "complete_task":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Complete(ctx, in.Ref, confirmed, "ai")
		var open *task.OpenSubtasksError
		if errors.As(err, &open) {
			current, gerr := t.svc.tasks.Get(ctx, in.Ref)
			if gerr != nil {
				return t.classify(gerr)
			}
			payload, _ := json.Marshal(map[string]any{"ref": current.Ref})
			return execution{
				Confirm: &confirmRequest{
					Tool:    "complete_task",
					Args:    payload,
					Summary: fmt.Sprintf("%s 还有 %d 个子任务未完成，仍要标记完成？", current.Ref, open.Count),
				},
			}, nil
		}
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "completed", Task: view},
			Task:    item,
			Action:  "completed",
			Summary: "完成 " + item.Ref,
		}, nil

	case "block_task":
		var in struct {
			Ref    string `json:"ref"`
			Reason string `json:"reason"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Block(ctx, in.Ref, in.Reason, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "blocked", Task: view},
			Task:    item,
			Action:  "blocked",
			Summary: "标记受阻 " + item.Ref,
		}, nil

	case "unblock_task":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Unblock(ctx, in.Ref, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "unblocked", Task: view},
			Task:    item,
			Action:  "unblocked",
			Summary: "解除受阻 " + item.Ref,
		}, nil

	case "cancel_task":
		var in struct {
			Ref    string `json:"ref"`
			Reason string `json:"reason"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Cancel(ctx, in.Ref, in.Reason, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "cancelled", Task: view},
			Task:    item,
			Action:  "cancelled",
			Summary: "取消 " + item.Ref,
		}, nil

	case "delete_task":
		var in struct {
			Ref    string `json:"ref"`
			Reason string `json:"reason"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		if strings.TrimSpace(in.Reason) == "" {
			return toolError(invalid("reason", "is required")), nil
		}
		if err := t.svc.tasks.DeleteWithReason(ctx, in.Ref, in.Reason, "ai"); err != nil {
			return t.classify(err)
		}
		item, err := t.svc.tasks.Get(ctx, in.Ref)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "deleted", Task: view},
			Task:    item,
			Action:  "deleted",
			Summary: "删除 " + item.Ref,
		}, nil

	case "restore_task":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Restore(ctx, in.Ref, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "restored", Task: view},
			Task:    item,
			Action:  "restored",
			Summary: "恢复 " + item.Ref,
		}, nil

	case "reopen_task":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		item, err := t.svc.tasks.Reopen(ctx, in.Ref, "ai")
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "reopened", Task: view},
			Task:    item,
			Action:  "reopened",
			Summary: "重新打开 " + item.Ref,
		}, nil

	case "add_subtask":
		var in struct {
			Ref   string `json:"ref"`
			Title string `json:"title"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		st, err := t.svc.tasks.AddSubtask(ctx, in.Ref, task.SubtaskInput{Title: in.Title}, "ai")
		if err != nil {
			return t.classify(err)
		}
		item, err := t.svc.tasks.Get(ctx, in.Ref)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result: toolResult{OK: true, Action: "updated", Task: view, Subtask: &SubtaskView{
				ID: st.ID, Title: st.Title, Done: st.Done, SortOrder: st.SortOrder,
			}},
			Task:    item,
			Action:  "updated",
			Summary: fmt.Sprintf("给 %s 添加子任务「%s」", item.Ref, st.Title),
		}, nil

	case "update_subtask":
		var in struct {
			ID        int64   `json:"subtask_id"`
			Title     *string `json:"title"`
			SortOrder *int    `json:"sort_order"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		st, err := t.svc.tasks.UpdateSubtask(ctx, in.ID, task.SubtaskUpdate{
			Title: in.Title, SortOrder: in.SortOrder,
		}, "ai")
		if err != nil {
			return t.classify(err)
		}
		item, err := t.svc.tasks.GetByID(ctx, st.TaskID)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result: toolResult{OK: true, Action: "updated", Task: view, Subtask: &SubtaskView{
				ID: st.ID, Title: st.Title, Done: st.Done, SortOrder: st.SortOrder,
			}},
			Task:    item,
			Action:  "updated",
			Summary: fmt.Sprintf("更新子任务「%s」", st.Title),
		}, nil

	case "set_subtask_done":
		var in struct {
			ID   int64 `json:"subtask_id"`
			Done *bool `json:"done"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		if in.Done == nil {
			return toolError(invalid("done", "is required")), nil
		}
		st, err := t.svc.tasks.UpdateSubtask(ctx, in.ID, task.SubtaskUpdate{Done: in.Done}, "ai")
		if err != nil {
			return t.classify(err)
		}
		item, err := t.svc.tasks.GetByID(ctx, st.TaskID)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		state := "取消勾选"
		if st.Done {
			state = "完成"
		}
		return execution{
			Result: toolResult{OK: true, Action: "updated", Task: view, Subtask: &SubtaskView{
				ID: st.ID, Title: st.Title, Done: st.Done, SortOrder: st.SortOrder,
			}},
			Task:    item,
			Action:  "updated",
			Summary: fmt.Sprintf("%s子任务「%s」", state, st.Title),
		}, nil

	case "delete_subtask":
		var in struct {
			ID int64 `json:"subtask_id"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return toolError(err), nil
		}
		var taskID int64
		if err := t.svc.db.QueryRowContext(ctx,
			`SELECT task_id FROM subtasks WHERE id = ?`, in.ID).Scan(&taskID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return execution{Result: toolResult{OK: false, Error: "not_found", Message: "子任务不存在"}, Summary: "未找到子任务"}, nil
			}
			return execution{}, err
		}
		if err := t.svc.tasks.DeleteSubtask(ctx, in.ID, "ai"); err != nil {
			return t.classify(err)
		}
		item, err := t.svc.tasks.GetByID(ctx, taskID)
		if err != nil {
			return t.classify(err)
		}
		view := toTaskView(item)
		return execution{
			Result:  toolResult{OK: true, Action: "updated", Task: view},
			Task:    item,
			Action:  "updated",
			Summary: "删除子任务",
		}, nil

	default:
		return toolError(fmt.Errorf("未知工具 %q", name)), nil
	}
}

func decodeArgs(raw json.RawMessage, dst any) error {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return invalid("arguments", "JSON 参数无法解析")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return invalid("arguments", "JSON 参数后存在多余内容")
	}
	return nil
}

func toolError(err error) execution {
	var ve *task.ValidationError
	code := "invalid_arguments"
	message := err.Error()
	if errors.As(err, &ve) {
		message = ve.Message
	}
	return execution{
		Result:  toolResult{OK: false, Error: code, Message: message},
		Summary: "工具参数有误",
	}
}

func (t *Turn) classify(err error) (execution, error) {
	select {
	case <-t.ctx.Done():
		return execution{}, t.ctx.Err()
	default:
	}
	var ve *task.ValidationError
	var open *task.OpenSubtasksError
	switch {
	case errors.As(err, &ve):
		return toolError(err), nil
	case errors.As(err, &open):
		return execution{
			Result:  toolResult{OK: false, Error: "open_subtasks", Message: fmt.Sprintf("还有 %d 个未完成子任务", open.Count)},
			Summary: "操作未执行",
		}, nil
	case errors.Is(err, task.ErrNotFound):
		return execution{Result: toolResult{OK: false, Error: "not_found", Message: "任务或子任务不存在"}, Summary: "未找到对象"}, nil
	case errors.Is(err, task.ErrConflict):
		return execution{Result: toolResult{OK: false, Error: "conflict", Message: "当前状态不允许该操作"}, Summary: "操作冲突"}, nil
	case errors.Is(err, task.ErrSubtaskLimit):
		return execution{Result: toolResult{OK: false, Error: "subtask_limit", Message: fmt.Sprintf("每个任务最多 %d 个子任务", task.MaxSubtasksPerTask)}, Summary: "子任务已满"}, nil
	default:
		return execution{}, err
	}
}
