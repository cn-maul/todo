// Minimal API client for the slimmed-down backend (13 endpoints).

export interface Task {
  id: number;
  parent_id?: number;
  title: string;
  done: boolean;
  created_at: string;
  updated_at: string;
  subtasks?: Task[];
}

export interface TaskList {
  items: Task[];
  count: number;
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
  role: "user" | "assistant";
  content: string;
  created_at: string;
}

export interface LLMSettings {
  endpoint: string;
  model: string;
  protocol: string;
  has_key: boolean;
  key_hint: string;
}

export interface LLMTestResult {
  ok: boolean;
  latency_ms: number;
  model?: string;
  error?: string;
}

export const LLM_PROTOCOLS = ["auto", "openai-chat", "openai-responses", "anthropic"] as const;

export interface LLMSettingsInput {
  endpoint: string;
  model: string;
  api_key?: string;
  protocol?: string;
}

export class APIError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function errorMessage(err: unknown): string {
  if (err instanceof APIError) return err.message;
  if (err instanceof Error) return err.message;
  return "未知错误";
}

export class APIClient {
  private token: string;
  private onUnauthorized?: (token: string) => void;

  constructor(token: string, onUnauthorized?: (token: string) => void) {
    this.token = token;
    this.onUnauthorized = onUnauthorized;
  }

  private async request(method: string, path: string, body?: unknown): Promise<unknown> {
    const headers: Record<string, string> = {
      Authorization: `Bearer ${this.token}`,
    };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    let res: Response;
    try {
      res = await fetch(path, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
      });
    } catch {
      throw new APIError(0, "network", "无法连接服务端");
    }
    if (res.status === 401) this.onUnauthorized?.(this.token);
    if (res.status === 204) return null;
    let data: unknown = null;
    try {
      data = await res.json();
    } catch {
      // Empty or non-JSON body.
    }
    if (!res.ok) {
      const err = (data as { error?: { code?: string; message?: string } })?.error;
      throw new APIError(res.status, err?.code ?? "error", err?.message ?? `请求失败（${res.status}）`);
    }
    return data;
  }

  // Tasks
  listTasks(query?: string): Promise<TaskList> {
    const q = query?.trim() ? `?q=${encodeURIComponent(query.trim())}` : "";
    return this.request("GET", `/api/v1/tasks${q}`) as Promise<TaskList>;
  }
  createTask(title: string, parentId?: number): Promise<Task> {
    return this.request(
      "POST",
      "/api/v1/tasks",
      parentId ? { title, parent_id: parentId } : { title },
    ) as Promise<Task>;
  }
  updateTask(id: number, patch: { title?: string; done?: boolean }): Promise<Task> {
    return this.request("PATCH", `/api/v1/tasks/${id}`, patch) as Promise<Task>;
  }
  deleteTask(id: number): Promise<void> {
    return this.request("DELETE", `/api/v1/tasks/${id}`) as Promise<void>;
  }

  // Chat
  listSessions(): Promise<{ items: ChatSession[] }> {
    return this.request("GET", "/api/v1/chat/sessions") as Promise<{ items: ChatSession[] }>;
  }
  createSession(): Promise<ChatSession> {
    return this.request("POST", "/api/v1/chat/sessions") as Promise<ChatSession>;
  }
  deleteSession(id: number): Promise<void> {
    return this.request("DELETE", `/api/v1/chat/sessions/${id}`) as Promise<void>;
  }
  listMessages(sessionId: number): Promise<{ items: ChatMessage[] }> {
    return this.request(
      "GET",
      `/api/v1/chat/sessions/${sessionId}/messages`,
    ) as Promise<{ items: ChatMessage[] }>;
  }
  sendMessage(
    sessionId: number,
    content: string,
  ): Promise<{ reply: string; actions?: { tool: string; ok: boolean; summary?: string }[] }> {
    return this.request(
      "POST",
      `/api/v1/chat/sessions/${sessionId}/messages`,
      { content },
    ) as Promise<{ reply: string; actions?: { tool: string; ok: boolean; summary?: string }[] }>;
  }

  // Settings
  getLLMSettings(): Promise<LLMSettings> {
    return this.request("GET", "/api/v1/settings/llm") as Promise<LLMSettings>;
  }
  saveLLMSettings(input: LLMSettingsInput): Promise<LLMSettings> {
    return this.request("PUT", "/api/v1/settings/llm", input) as Promise<LLMSettings>;
  }
  testLLMSettings(): Promise<LLMTestResult> {
    return this.request("POST", "/api/v1/settings/llm/test") as Promise<LLMTestResult>;
  }
  clearLLMSettings(): Promise<void> {
    return this.request("DELETE", "/api/v1/settings/llm") as Promise<void>;
  }
}
