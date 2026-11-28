package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cn-maul/rosetta"
	"github.com/cn-maul/todo/internal/task"
)

// toolResult is the JSON payload handed back to the model.
type toolResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// JSON renders the payload for the model.
func (r toolResult) JSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func okResult(message string, data any) toolResult {
	return toolResult{OK: true, Message: message, Data: data}
}

// errResult renders an error the model can relay verbatim: known domain
// errors become concise Chinese explanations with a suggested next step.
func errResult(err error) toolResult {
	return toolResult{OK: false, Error: friendlyError(err)}
}

func friendlyError(err error) string {
	var open *task.OpenSubtasksError
	switch {
	case errors.As(err, &open):
		return fmt.Sprintf("该任务还有 %d 个未完成的子任务，先完成或删除它们再标记完成", open.Count)
	case errors.Is(err, task.ErrNotFound):
		return "任务不存在（可能刚被删除，请向用户确认后重查列表）"
	case errors.Is(err, task.ErrDepthLimit):
		return "子任务下不能再建子任务（任务最多两级）"
	case errors.Is(err, task.ErrOpenSubtasks):
		return "还有未完成的子任务，先完成它们"
	default:
		return err.Error()
	}
}

func toolDef(name, description, parameters string) rosetta.ToolDefinition {
	return rosetta.ToolDefinition{
		Name:        name,
		Description: description,
		Parameters:  json.RawMessage(parameters),
	}
}

func toolDefinitions() []rosetta.ToolDefinition {
	return []rosetta.ToolDefinition{
		toolDef("list_tasks", "按关键词查询任务（含子任务与完成状态）。system 消息已附任务快照，通常无需调用；仅在怀疑快照过期或需要关键词过滤时使用。", `{
			"type": "object",
			"properties": {"query": {"type": "string", "description": "可选，标题关键词"}},
			"required": []
		}`),
		toolDef("create_task", "新建任务。默认建为顶级任务；传 parent_id（必须来自任务快照或工具结果）则建为该任务的子任务。任务最多两级。", `{
			"type": "object",
			"properties": {
				"title":     {"type": "string", "description": "任务标题"},
				"parent_id": {"type": "integer", "description": "可选，父任务 id；不传则为顶级任务"}
			},
			"required": ["title"]
		}`),
		toolDef("update_task", "修改任务：改标题或标记完成/未完成，只传需要修改的字段。id 必须来自任务快照或工具结果。", `{
			"type": "object",
			"properties": {
				"id":    {"type": "integer", "description": "任务 id"},
				"title": {"type": "string"},
				"done":  {"type": "boolean"}
			},
			"required": ["id"]
		}`),
		toolDef("delete_task", "永久删除任务（含其子任务），立即生效、不可恢复。仅在用户明确要求删除时调用。", `{
			"type": "object",
			"properties": {"id": {"type": "integer", "description": "任务 id"}},
			"required": ["id"]
		}`),
	}
}

// executeTool runs one tool call against the task service. The returned
// payload is JSON for the model; Summary (when non-empty) is surfaced to
// clients as a tool action.
func (s *Service) executeTool(ctx context.Context, name string, args json.RawMessage) toolResult {
	switch name {
	case "list_tasks":
		var in struct {
			Query string `json:"query"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return errResult(err)
		}
		items, err := s.tasks.List(ctx, in.Query)
		if err != nil {
			return errResult(err)
		}
		return okResult("", items)

	case "create_task":
		var in struct {
			Title    string `json:"title"`
			ParentID *int64 `json:"parent_id"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return errResult(err)
		}
		t, err := s.tasks.Create(ctx, in.Title, in.ParentID)
		if err != nil {
			return errResult(err)
		}
		return okResult(fmt.Sprintf("已创建任务 #%d", t.ID), t)

	case "update_task":
		var in struct {
			ID    int64   `json:"id"`
			Title *string `json:"title"`
			Done  *bool   `json:"done"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return errResult(err)
		}
		if in.Title == nil && in.Done == nil {
			return errResult(fmt.Errorf("title 与 done 至少提供一个"))
		}
		t, err := s.tasks.Update(ctx, in.ID, in.Title, in.Done)
		if err != nil {
			return errResult(err)
		}
		return okResult(fmt.Sprintf("已更新任务 #%d", t.ID), t)

	case "delete_task":
		var in struct {
			ID int64 `json:"id"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return errResult(err)
		}
		if err := s.tasks.Delete(ctx, in.ID); err != nil {
			return errResult(err)
		}
		return okResult(fmt.Sprintf("已删除任务 #%d", in.ID), nil)
	}
	return errResult(fmt.Errorf("未知工具 %q", name))
}

// decodeArgs strictly decodes tool arguments.
func decodeArgs(args json.RawMessage, v any) error {
	if len(args) == 0 {
		args = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("参数格式错误: %w", err)
	}
	return nil
}
