export type TaskStatus = "active" | "todo" | "done" | "cancelled";

export const STATUS_LABELS: Record<TaskStatus, string> = {
  active: "进行中",
  todo: "待办",
  done: "已完成",
  cancelled: "已取消",
};

export interface Subtask {
  id: number;
  title: string;
  done: boolean;
  sort_order: number;
}

export interface TaskSummary {
  id: number;
  ref: string;
  title: string;
  status: TaskStatus;
  next_step: string;
  blocked_reason: string;
  cancel_reason: string;
  subtask_total: number;
  subtask_done: number;
  created_at: string;
  updated_at: string;
  completed_at: string | null;
  deleted_at: string | null;
}

export interface Task extends TaskSummary {
  subtasks: Subtask[];
}

export interface TaskList {
  items: TaskSummary[];
  count: number;
  server_time: string;
}

export interface AuditLog {
  id: number;
  task_id: number | null;
  action: string;
  detail: string;
  actor: "user" | "ai" | "system";
  created_at: string;
}

export interface AuditLogList {
  items: AuditLog[];
  count: number;
  has_more: boolean;
}

export interface Health {
  status: string;
  version: string;
  api_version: number;
}

export interface Meta {
  api_version: number;
  server_version: string;
  capabilities: string[];
  limits: Record<string, number>;
  auth?: {
    scheme: string;
    managed_by_env?: boolean;
  };
}

export type LLMProtocol = "" | "openai-chat" | "openai-responses" | "anthropic";

export interface LLMConfig {
  provider: string;
  endpoint: string;
  model: string;
  protocol: LLMProtocol;
  api_key_set: boolean;
  api_key_hint: string;
  source: "database" | "env" | "none";
  configured: boolean;
  updated_at?: string;
}

export interface LLMModel {
  id: string;
  display_name?: string;
  type?: string;
  context_window?: number;
}

export interface LLMProbeResponse {
  protocol: Exclude<LLMProtocol, "">;
  detected_auto: boolean;
  models: LLMModel[];
  warning?: string;
}

export interface LLMTestResponse {
  ok: boolean;
  latency_ms: number;
  protocol: string;
  model: string;
  reply?: string;
  error?: string;
}

export interface ModelUsage {
  model: string;
  prompt_tokens: number;
  completion_tokens: number;
}

export interface UsageSummary {
  days: number;
  total_prompt_tokens: number;
  total_completion_tokens: number;
  by_model: ModelUsage[];
}

export interface ChatSession {
  id: number;
  title: string;
  created_at: string;
  updated_at: string;
}

export interface ChatMessage {
  id: number;
  session_id: number;
  role: "user" | "assistant" | "tool";
  content: string;
  created_at: string;
}

export interface PendingAction {
  action_id: string;
  session_id?: number;
  tool: string;
  args: Record<string, unknown>;
  summary: string;
  status?: string;
  created_at?: string;
  expires_at?: string;
}

export type ChatStreamHandler = (event: string, data: unknown) => void;

export interface SetupStatus {
  token_valid: boolean;
  token_managed_by_env?: boolean;
  llm_configured: boolean;
  llm_source: "database" | "env" | "none";
  app_version: string;
  llm_error?: string;
}

export interface LLMSaveInput {
  provider?: string;
  endpoint: string;
  model: string;
  protocol?: LLMProtocol;
  api_key?: string;
}

export interface LLMProbeInput {
  endpoint?: string;
  api_key?: string;
  protocol?: LLMProtocol;
  model?: string;
  force?: boolean;
}

export interface TaskCreateInput {
  title: string;
  next_step?: string;
  status?: "active" | "todo";
}

export interface TaskPatchInput {
  title?: string;
  next_step?: string;
  status?: "active" | "todo";
  sort_order?: number;
  /** Optimistic concurrency: reject the write if the task changed since this version. */
  expected_updated_at?: string;
}

export interface TaskListParams {
  status?: TaskStatus;
  q?: string;
  updated_since?: string;
  include_deleted?: boolean;
}

export interface LogListParams {
  task?: string;
  limit?: number;
  before?: number;
}

export class APIError extends Error {
  readonly status: number;
  readonly code: string;
  readonly openSubtasks?: number;
  readonly action?: PendingAction;

  constructor(
    status: number,
    code: string,
    message: string,
    openSubtasks?: number,
    action?: PendingAction,
  ) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
    this.openSubtasks = openSubtasks;
    this.action = action;
  }
}

export function errorMessage(err: unknown): string {
  if (err instanceof APIError) return err.message;
  if (err instanceof Error) return err.message;
  return err ? String(err) : "";
}

type ErrorBody = {
  error?: { code?: string; message?: string };
  open_subtasks?: number;
  action?: PendingAction;
};

const BASE = "/api/v1";

export class APIClient {
  private readonly token: string;
  private readonly onUnauthorized?: (usedToken: string) => void;

  constructor(token: string, onUnauthorized?: (usedToken: string) => void) {
    this.token = token;
    this.onUnauthorized = onUnauthorized;
  }

  private async request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers = new Headers(init.headers);
    headers.set("Authorization", `Bearer ${this.token}`);
    headers.set("Accept", "application/json");
    if (init.body) {
      headers.set("Content-Type", "application/json");
    }

    // Bound ordinary requests so a stalled connection cannot hang the UI.
    // SSE streams manage their own lifetime and are not routed through here.
    const timeout =
      typeof AbortSignal.timeout === "function" ? AbortSignal.timeout(60_000) : undefined;
    const signal =
      init.signal && timeout && typeof AbortSignal.any === "function"
        ? AbortSignal.any([init.signal, timeout])
        : (init.signal ?? timeout);

    let res: Response;
    try {
      res = await fetch(`${BASE}${path}`, { ...init, headers, cache: "no-store", signal });
    } catch (err) {
      if (err instanceof DOMException && err.name === "TimeoutError") {
        throw new APIError(0, "timeout", "请求超时，请检查网络后重试");
      }
      throw err;
    }
    if (res.status === 204) {
      return undefined as T;
    }

    const text = await res.text();
    let body: unknown = null;
    if (text) {
      try {
        body = JSON.parse(text);
      } catch {
        body = null;
      }
    }

    if (!res.ok) {
      const err = body as ErrorBody | null;
      if (res.status === 401) {
        this.onUnauthorized?.(this.token);
      }
      throw new APIError(
        res.status,
        err?.error?.code ?? "http_error",
        err?.error?.message ?? `HTTP ${res.status}`,
        err?.open_subtasks,
        err?.action,
      );
    }
    return body as T;
  }

  meta(): Promise<Meta> {
    return this.request<Meta>("/meta");
  }

  listTasks(params?: TaskListParams): Promise<TaskList> {
    const sp = new URLSearchParams();
    if (params?.status) sp.set("status", params.status);
    if (params?.q) sp.set("q", params.q);
    if (params?.updated_since) sp.set("updated_since", params.updated_since);
    if (params?.include_deleted !== undefined) {
      sp.set("include_deleted", String(params.include_deleted));
    }
    const query = sp.toString();
    return this.request<TaskList>(`/tasks${query ? `?${query}` : ""}`);
  }

  getTask(ref: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}`);
  }

  createTask(input: TaskCreateInput): Promise<Task> {
    return this.request<Task>("/tasks", {
      method: "POST",
      body: JSON.stringify(input),
    });
  }

  updateTask(ref: string, input: TaskPatchInput): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    });
  }

  completeTask(ref: string, force: boolean): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/complete`, {
      method: "POST",
      body: JSON.stringify({ force }),
    });
  }

  blockTask(ref: string, reason: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/block`, {
      method: "POST",
      body: JSON.stringify({ reason }),
    });
  }

  unblockTask(ref: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/unblock`, {
      method: "POST",
    });
  }

  cancelTask(ref: string, reason: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/cancel`, {
      method: "POST",
      body: JSON.stringify({ reason }),
    });
  }

  deleteTask(ref: string): Promise<void> {
    return this.request<void>(`/tasks/${encodeURIComponent(ref)}`, { method: "DELETE" });
  }

  purgeTask(ref: string): Promise<void> {
    return this.request<void>(`/tasks/${encodeURIComponent(ref)}/purge`, {
      method: "DELETE",
    });
  }

  restoreTask(ref: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/restore`, {
      method: "POST",
    });
  }

  reopenTask(ref: string): Promise<Task> {
    return this.request<Task>(`/tasks/${encodeURIComponent(ref)}/reopen`, {
      method: "POST",
    });
  }

  addSubtask(ref: string, title: string): Promise<Subtask> {
    return this.request<Subtask>(`/tasks/${encodeURIComponent(ref)}/subtasks`, {
      method: "POST",
      body: JSON.stringify({ title }),
    });
  }

  updateSubtask(id: number, input: { title?: string; done?: boolean; sort_order?: number }): Promise<Subtask> {
    return this.request<Subtask>(`/subtasks/${id}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    });
  }

  deleteSubtask(id: number): Promise<void> {
    return this.request<void>(`/subtasks/${id}`, { method: "DELETE" });
  }

  listLogs(params?: LogListParams): Promise<AuditLogList> {
    const sp = new URLSearchParams();
    if (params?.task) sp.set("task", params.task);
    if (params?.limit) sp.set("limit", String(params.limit));
    if (params?.before) sp.set("before", String(params.before));
    const query = sp.toString();
    return this.request<AuditLogList>(`/logs${query ? `?${query}` : ""}`);
  }

  getLLMSettings(): Promise<LLMConfig> {
    return this.request<LLMConfig>("/settings/llm");
  }

  saveLLMSettings(input: LLMSaveInput): Promise<LLMConfig> {
    return this.request<LLMConfig>("/settings/llm", {
      method: "PUT",
      body: JSON.stringify(input),
    });
  }

  clearLLMSettings(): Promise<void> {
    return this.request<void>("/settings/llm", { method: "DELETE" });
  }

  probeLLM(input: LLMProbeInput): Promise<LLMProbeResponse> {
    return this.request<LLMProbeResponse>("/settings/llm/probe", {
      method: "POST",
      body: JSON.stringify(input),
    });
  }

  testLLM(input: LLMProbeInput): Promise<LLMTestResponse> {
    return this.request<LLMTestResponse>("/settings/llm/test", {
      method: "POST",
      body: JSON.stringify(input),
    });
  }

  llmUsage(days = 30): Promise<UsageSummary> {
    return this.request<UsageSummary>(`/settings/llm/usage?days=${days}`);
  }

  setupStatus(): Promise<SetupStatus> {
    return this.request<SetupStatus>("/setup/status");
  }

  rotateToken(): Promise<{ token: string }> {
    return this.request<{ token: string }>("/token/rotate", { method: "POST" });
  }

  listChatSessions(): Promise<{ items: ChatSession[] }> {
    return this.request<{ items: ChatSession[] }>("/chat/sessions?limit=50");
  }

  createChatSession(title?: string): Promise<ChatSession> {
    return this.request<ChatSession>("/chat/sessions", {
      method: "POST",
      body: JSON.stringify({ title: title ?? "" }),
    });
  }

  listChatMessages(sessionID: number): Promise<{ items: ChatMessage[] }> {
    return this.request<{ items: ChatMessage[] }>(`/chat/sessions/${sessionID}/messages`);
  }

  getPendingAction(
    sessionID: number,
  ): Promise<{ action: PendingAction | null }> {
    return this.request<{ action: PendingAction | null }>(
      `/chat/sessions/${sessionID}/pending`,
    );
  }

  sendChatMessage(
    sessionID: number,
    content: string,
    onEvent: ChatStreamHandler,
    signal?: AbortSignal,
    requestID?: string,
  ): Promise<void> {
    return this.streamSSE(
      `/chat/sessions/${sessionID}/messages`,
      { content, request_id: requestID ?? "" },
      onEvent,
      signal,
    );
  }

  confirmChatAction(
    actionID: string,
    approve: boolean,
    onEvent: ChatStreamHandler,
    signal?: AbortSignal,
  ): Promise<void> {
    return this.streamSSE("/chat/confirm", { action_id: actionID, approve }, onEvent, signal);
  }

  cancelChat(sessionID: number): Promise<void> {
    return this.request<void>(`/chat/sessions/${sessionID}/cancel`, { method: "POST" });
  }

  private async streamSSE(
    path: string,
    body: unknown,
    onEvent: ChatStreamHandler,
    signal?: AbortSignal,
  ): Promise<void> {
    const res = await fetch(`${BASE}${path}`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${this.token}`,
        Accept: "text/event-stream",
        "Content-Type": "application/json",
        "Cache-Control": "no-cache",
      },
      body: JSON.stringify(body),
      signal,
      cache: "no-store",
    });

    if (!res.ok) {
      if (res.status === 401) this.onUnauthorized?.(this.token);
      const text = await res.text();
      let parsed: ErrorBody | null;
      try {
        parsed = text ? (JSON.parse(text) as ErrorBody) : null;
      } catch {
        parsed = null;
      }
      throw new APIError(
        res.status,
        parsed?.error?.code ?? "http_error",
        parsed?.error?.message ?? `HTTP ${res.status}`,
        parsed?.open_subtasks,
        parsed?.action,
      );
    }
    if (!res.body) {
      throw new APIError(res.status, "stream_error", "浏览器不支持流式响应");
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        buffer = (buffer + decoder.decode(value, { stream: true })).replace(/\r\n/g, "\n");
        let boundary = buffer.indexOf("\n\n");
        while (boundary >= 0) {
          dispatchSSE(buffer.slice(0, boundary), onEvent);
          buffer = buffer.slice(boundary + 2);
          boundary = buffer.indexOf("\n\n");
        }
      }
      buffer = (buffer + decoder.decode()).replace(/\r\n/g, "\n");
      if (buffer.trim()) dispatchSSE(buffer, onEvent);
    } finally {
      reader.releaseLock();
    }
  }
}

function dispatchSSE(chunk: string, onEvent: ChatStreamHandler) {
  let event = "message";
  const dataLines: string[] = [];
  for (const rawLine of chunk.split("\n")) {
    const line = rawLine.replace(/\r$/, "");
    if (!line || line.startsWith(":")) continue;
    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") {
      event = value;
    } else if (field === "data") {
      dataLines.push(value);
    }
  }
  if (dataLines.length === 0) return;
  const raw = dataLines.join("\n");
  let data: unknown;
  try {
    data = JSON.parse(raw);
  } catch {
    data = raw;
  }
  onEvent(event, data);
}

export async function fetchHealth(signal?: AbortSignal): Promise<Health> {
  const res = await fetch(`${BASE}/health`, {
    headers: { Accept: "application/json" },
    cache: "no-store",
    signal,
  });
  if (!res.ok) throw new APIError(res.status, "http_error", `HTTP ${res.status}`);
  return (await res.json()) as Health;
}

export function formatDateTime(value: string | null | undefined): string {
  if (!value) return "";
  const normalized = value.replace(/(\.\d{3})\d+/, "$1");
  const date = new Date(normalized);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}
