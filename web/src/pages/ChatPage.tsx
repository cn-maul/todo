import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { Link } from "react-router";
import { Button } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { APIClient, ChatMessage, ChatSession, PendingAction } from "../lib/api";
import { APIError, errorMessage } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";

const TOOL_LABELS: Record<string, string> = {
  list_tasks: "查询任务",
  get_task: "读取任务",
  create_task: "新建任务",
  update_task: "修改任务",
  complete_task: "完成任务",
  block_task: "标记受阻",
  unblock_task: "解除受阻",
  cancel_task: "取消任务",
  delete_task: "删除任务",
  restore_task: "恢复任务",
  reopen_task: "重新打开任务",
  add_subtask: "添加子任务",
  update_subtask: "修改子任务",
  set_subtask_done: "勾选子任务",
  delete_subtask: "删除子任务",
};

const TOOL_STATE_LABELS: Record<string, string> = {
  running: "执行中",
  done: "完成",
  error: "失败",
  rejected: "已取消",
  skipped: "跳过",
};

type ToolEvent = {
  name: string;
  state: string;
  summary?: string;
  error?: string;
};

type RunState = {
  phase: "streaming" | "awaiting" | "error";
  userContent: string;
  assistant: string;
  thinking: string;
  tools: ToolEvent[];
  stopReason?: string;
  error?: string;
  usage?: { prompt: number; completion: number };
};

type DisplayMessage = {
  key: string;
  role: "user" | "assistant";
  content: string;
};

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function asString(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function asNumber(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function pendingFrom(value: unknown): PendingAction | null {
  const obj = asRecord(value);
  const actionID = asString(obj.action_id);
  if (!actionID) return null;
  return {
    action_id: actionID,
    session_id: typeof obj.session_id === "number" ? obj.session_id : undefined,
    tool: asString(obj.tool),
    summary: asString(obj.summary),
    args: asRecord(obj.args),
    status: asString(obj.status) || undefined,
    expires_at: asString(obj.expires_at) || undefined,
  };
}

function mergeMessages(messages: ChatMessage[]): DisplayMessage[] {
  const out: DisplayMessage[] = [];
  for (const message of messages) {
    if (message.role === "user") {
      out.push({ key: `m${message.id}`, role: "user", content: message.content });
      continue;
    }
    if (message.role !== "assistant" || !message.content.trim()) continue;
    const last = out[out.length - 1];
    if (last?.role === "assistant") {
      last.content = `${last.content}\n\n${message.content}`;
    } else {
      out.push({ key: `m${message.id}`, role: "assistant", content: message.content });
    }
  }
  return out;
}

const initialRun = (userContent: string): RunState => ({
  phase: "streaming",
  userContent,
  assistant: "",
  thinking: "",
  tools: [],
});

export default function ChatPage({
  client,
  onLogout,
}: {
  client: APIClient;
  onLogout: () => void;
}) {
  const queryClient = useQueryClient();
  const [sessionID, setSessionID] = useState<number | null>(null);
  const [input, setInput] = useState("");
  const [run, setRun] = useState<RunState | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [pageError, setPageError] = useState("");
  const [confirming, setConfirming] = useState(false);

  const runRef = useRef<RunState | null>(null);
  const pendingRef = useRef<PendingAction | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);

  const sessionsQuery = useQuery({
    queryKey: ["chat-sessions"],
    queryFn: () => client.listChatSessions(),
  });
  const setupQuery = useQuery({
    queryKey: ["setup"],
    queryFn: () => client.setupStatus(),
    retry: false,
  });

  const sessions = sessionsQuery.data?.items ?? [];
  const activeSessionID = sessionID ?? sessions[0]?.id ?? null;
  const busy = run?.phase === "streaming" || confirming;

  const messagesQuery = useQuery({
    queryKey: ["chat-messages", activeSessionID],
    queryFn: () => client.listChatMessages(activeSessionID!),
    enabled: activeSessionID !== null,
    retry: false,
  });

  // The server is the source of truth for a pending confirmation. Local
  // sessionStorage makes the card appear instantly; this query recovers it on
  // a different tab, device or after storage was cleared.
  const pendingQuery = useQuery({
    queryKey: ["chat-pending", activeSessionID],
    queryFn: () => client.getPendingAction(activeSessionID!),
    enabled: activeSessionID !== null,
    retry: false,
  });

  useEffect(() => {
    return () => abortRef.current?.abort();
  }, []);

  // Keep the updater pure; StrictMode may invoke it twice. The ref is synced
  // from the committed state instead of inside the updater.
  const patchRun = useCallback((patch: Partial<RunState> | ((prev: RunState) => RunState)) => {
    setRun((prev) => {
      if (!prev) return prev;
      return typeof patch === "function" ? patch(prev) : { ...prev, ...patch };
    });
  }, []);

  useEffect(() => {
    runRef.current = run;
  }, [run]);

  const setPendingAction = useCallback((value: PendingAction | null) => {
    pendingRef.current = value;
    setPending(value);
  }, []);

  const pendingStorageKey = useCallback(
    (id: number) => `todo.pending.${id}`,
    [],
  );

  // A pending confirmation is server-side state; keep a per-session copy so a
  // refresh or a session switch does not make the confirm card disappear.
  useEffect(() => {
    if (activeSessionID === null) return;
    try {
      const raw = sessionStorage.getItem(pendingStorageKey(activeSessionID));
      if (!raw) return;
      const stored = pendingFrom(JSON.parse(raw));
      if (!stored) return;
      // Defer the state update so the effect stays a pure synchronization
      // step instead of triggering a synchronous cascading render.
      const timer = window.setTimeout(() => setPendingAction(stored), 0);
      return () => window.clearTimeout(timer);
    } catch {
      // Ignore malformed/blocked storage; the server remains authoritative.
    }
  }, [activeSessionID, pendingStorageKey, setPendingAction]);

  useEffect(() => {
    if (activeSessionID === null) return;
    const key = pendingStorageKey(activeSessionID);
    try {
      if (pending) {
        sessionStorage.setItem(key, JSON.stringify(pending));
      } else {
        sessionStorage.removeItem(key);
      }
    } catch {
      // Storage may be unavailable; in-memory state still works.
    }
  }, [activeSessionID, pending, pendingStorageKey]);

  useEffect(() => {
    const action = pendingQuery.data?.action;
    if (!action || pendingRef.current) return;
    const timer = window.setTimeout(() => {
      if (!pendingRef.current) setPendingAction(action);
    }, 0);
    return () => window.clearTimeout(timer);
  }, [pendingQuery.data, setPendingAction]);

  const settle = useCallback(
    async (id: number) => {
      await queryClient.refetchQueries({ queryKey: ["chat-messages", id] });
      void queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["chat-pending", id] });
      runRef.current = null;
      setRun(null);
      pendingRef.current = null;
      setPending(null);
    },
    [queryClient],
  );

  const handleEvent = useCallback(
    (event: string, data: unknown) => {
      const obj = asRecord(data);
      switch (event) {
        case "text": {
          const delta = asString(obj.delta);
          if (delta) {
            patchRun((prev) => ({ ...prev, assistant: prev.assistant + delta }));
          }
          break;
        }
        case "thinking": {
          const delta = asString(obj.delta);
          if (delta) {
            patchRun((prev) => ({ ...prev, thinking: prev.thinking + delta }));
          }
          break;
        }
        case "tool": {
          const name = asString(obj.name);
          if (!name) break;
          const next: ToolEvent = {
            name,
            state: asString(obj.state) || "done",
            summary: asString(obj.summary) || undefined,
            error: asString(obj.error) || undefined,
          };
          patchRun((prev) => {
            const tools = [...prev.tools];
            let index = -1;
            for (let i = tools.length - 1; i >= 0; i -= 1) {
              if (tools[i].name === name) {
                index = i;
                break;
              }
            }
            if (next.state === "running" || index < 0 || tools[index].state !== "running") {
              tools.push(next);
            } else {
              tools[index] = next;
            }
            return { ...prev, tools };
          });
          break;
        }
        case "task": {
          void queryClient.invalidateQueries({ queryKey: ["tasks"] });
          break;
        }
        case "confirm": {
          const action = pendingFrom(obj);
          if (action) {
            setPendingAction(action);
            patchRun({ phase: "awaiting" });
          }
          break;
        }
        case "usage": {
          patchRun({
            usage: {
              prompt: asNumber(obj.prompt_tokens),
              completion: asNumber(obj.completion_tokens),
            },
          });
          break;
        }
        case "done": {
          patchRun({ stopReason: asString(obj.stop_reason) || "end_turn" });
          break;
        }
        case "error": {
          const message = asString(obj.message) || "生成失败";
          setPageError(message);
          patchRun({ phase: "error", error: message });
          break;
        }
        default:
          break;
      }
    },
    [patchRun, queryClient, setPendingAction],
  );

  const createSession = useMutation({
    mutationFn: () => client.createChatSession(),
    onSuccess: (session) => {
      setRun(null);
      runRef.current = null;
      setPendingAction(null);
      setSessionID(session.id);
      queryClient.setQueryData<{ items: ChatSession[] }>(["chat-sessions"], (prev) => ({
        items: [session, ...(prev?.items.filter((item) => item.id !== session.id) ?? [])],
      }));
      void queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
    },
    onError: (err) => setPageError(errorMessage(err)),
  });

  async function send() {
    if (!activeSessionID || busy || pendingRef.current) return;
    const content = input.trim();
    if (!content) return;
    setInput("");
    setPageError("");
    const initial = initialRun(content);
    runRef.current = initial;
    setRun(initial);
    const controller = new AbortController();
    abortRef.current = controller;
    const requestID =
      typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
        ? crypto.randomUUID()
        : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
    try {
      await client.sendChatMessage(
        activeSessionID,
        content,
        handleEvent,
        controller.signal,
        requestID,
      );
      if (!pendingRef.current) {
        await settle(activeSessionID);
      } else {
        patchRun({ phase: "awaiting" });
      }
    } catch (err) {
      if (controller.signal.aborted) return;
      if (err instanceof APIError && err.code === "duplicate_request") {
        // A retry of a request that already reached the server: the original
        // turn is authoritative, so just refresh instead of showing an error.
        await settle(activeSessionID);
      } else if (err instanceof APIError && err.code === "awaiting_confirmation" && err.action) {
        setPendingAction(err.action);
        runRef.current = null;
        setRun(null);
        await queryClient.refetchQueries({ queryKey: ["chat-messages", activeSessionID] });
      } else if (pendingRef.current) {
        setPageError(errorMessage(err));
        patchRun({ phase: "awaiting" });
      } else {
        setPageError(errorMessage(err));
        await settle(activeSessionID);
      }
    } finally {
      abortRef.current = null;
    }
  }

  async function resolvePending(approve: boolean) {
    const action = pendingRef.current;
    if (!action || !activeSessionID || confirming) return;
    setConfirming(true);
    setPageError("");
    setPendingAction(null);
    if (!runRef.current) {
      const initial = initialRun("");
      runRef.current = initial;
      setRun(initial);
    } else if (runRef.current.phase !== "streaming") {
      patchRun({ phase: "streaming" });
    }
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      await client.confirmChatAction(action.action_id, approve, handleEvent, controller.signal);
      if (pendingRef.current) {
        patchRun({ phase: "awaiting" });
      } else {
        await settle(activeSessionID);
      }
    } catch (err) {
      if (controller.signal.aborted) return;
      const code = err instanceof APIError ? err.code : "";
      if (code !== "action_used" && code !== "action_expired") {
        setPendingAction(action);
      }
      setPageError(errorMessage(err));
      if (code === "action_used" || code === "action_expired") {
        await settle(activeSessionID);
      }
    } finally {
      setConfirming(false);
      abortRef.current = null;
    }
  }

  async function stop() {
    if (!activeSessionID) return;
    const id = activeSessionID;
    try {
      await client.cancelChat(id);
      // The server has stopped the turn; abort the local reader as well so a
      // stalled connection cannot leave the UI stuck in "streaming".
      abortRef.current?.abort();
      await settle(id);
    } catch (err) {
      setPageError(errorMessage(err));
    }
  }

  function switchSession(id: number) {
    if (busy) return;
    setRun(null);
    runRef.current = null;
    setPendingAction(null);
    setPageError("");
    setSessionID(id);
  }

  function onInputKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      void send();
    }
  }

  const display = useMemo(
    () => mergeMessages(messagesQuery.data?.items ?? []),
    [messagesQuery.data?.items],
  );

  useEffect(() => {
    const node = scrollRef.current;
    if (!node) return;
    // Follow new output unless the user is reading older messages.
    if (stickToBottomRef.current) node.scrollTop = node.scrollHeight;
  }, [display, run?.assistant, run?.tools, pending, messagesQuery.dataUpdatedAt]);

  function onMessagesScroll() {
    const node = scrollRef.current;
    if (!node) return;
    stickToBottomRef.current =
      node.scrollHeight - node.scrollTop - node.clientHeight < 120;
  }

  const llmReady = setupQuery.data?.llm_configured !== false;
  const inputDisabled = !activeSessionID || busy || !llmReady;

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-4">
        <header className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">对话</h1>
            <p className="mt-1 text-sm text-muted">
              用自然语言管理任务；危险操作会在对话里请你确认。
            </p>
          </div>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={busy || createSession.isPending}
            onPress={() => createSession.mutate()}
          >
            {createSession.isPending ? "创建中…" : "新建对话"}
          </Button>
        </header>

        {sessions.length > 0 ? (
          <div className="-mx-1 flex gap-1 overflow-x-auto px-1 pb-1">
            {sessions.map((session: ChatSession) => (
              <button
                key={session.id}
                type="button"
                disabled={busy}
                onClick={() => switchSession(session.id)}
                className={`max-w-56 shrink-0 truncate rounded-lg px-3 py-1.5 text-sm transition ${
                  activeSessionID === session.id
                    ? "bg-surface-secondary font-medium text-foreground"
                    : "text-muted hover:bg-surface-secondary hover:text-foreground"
                } disabled:opacity-60`}
                title={session.title}
              >
                {session.title || "新对话"}
              </button>
            ))}
          </div>
        ) : null}

        {setupQuery.data && !setupQuery.data.llm_configured ? (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-800 dark:text-amber-200">
            <span>AI 尚未配置，暂时不能对话。</span>
            <Link to="/setup" className="shrink-0 font-medium underline underline-offset-4">
              去配置
            </Link>
          </div>
        ) : null}

        <ErrorBanner message={pageError || errorMessage(sessionsQuery.error ?? messagesQuery.error)} />

        <section className="overflow-hidden rounded-xl border border-border bg-surface">
          <div
            ref={scrollRef}
            className="max-h-[56vh] min-h-80 overflow-y-auto px-4 py-5"
            onScroll={onMessagesScroll}
          >
            {sessions.length === 0 ? (
              <div className="flex min-h-64 flex-col items-center justify-center gap-3 text-center">
                <p className="text-sm text-muted">还没有对话。新建一个，试着说“帮我建一个任务”。</p>
                <Button
                  variant="primary"
                  size="sm"
                  isDisabled={createSession.isPending}
                  onPress={() => createSession.mutate()}
                >
                  开始新对话
                </Button>
              </div>
            ) : messagesQuery.isLoading && !run ? (
              <p className="py-10 text-center text-sm text-muted">加载中…</p>
            ) : display.length === 0 && !run ? (
              <div className="flex min-h-64 flex-col items-center justify-center gap-2 text-center">
                <p className="text-sm font-medium">说点什么</p>
                <p className="max-w-sm text-sm text-muted">
                  例如：“新建任务：周五前整理会考冲刺资料”“把 T001 标记完成”“T002 还有哪些子任务？”
                </p>
              </div>
            ) : (
              <div className="space-y-4">
                {display.map((message) => (
                  <MessageBubble
                    key={message.key}
                    role={message.role}
                    content={message.content}
                  />
                ))}

                {run ? (
                  <>
                    {run.userContent ? (
                      <MessageBubble role="user" content={run.userContent} />
                    ) : null}
                    <div className="flex justify-start">
                      <div className="max-w-[88%] space-y-2">
                        {run.thinking ? (
                          <details className="rounded-lg border border-border bg-surface-secondary/60 px-3 py-2 text-xs text-muted">
                            <summary className="cursor-pointer select-none">思考过程</summary>
                            <pre className="mt-2 whitespace-pre-wrap break-words font-sans">
                              {run.thinking}
                            </pre>
                          </details>
                        ) : null}
                        {run.assistant ? (
                          <div className="rounded-2xl rounded-tl-md bg-surface-secondary px-3.5 py-2.5 text-sm">
                            <p className="whitespace-pre-wrap break-words">{run.assistant}</p>
                          </div>
                        ) : run.phase === "streaming" && run.tools.length === 0 ? (
                          <div className="rounded-2xl rounded-tl-md bg-surface-secondary px-3.5 py-2.5 text-sm text-muted">
                            正在思考…
                          </div>
                        ) : null}
                        {run.tools.length > 0 ? (
                          <div className="flex flex-wrap gap-1.5">
                            {run.tools.map((tool, index) => (
                              <ToolChip key={`${tool.name}-${index}`} tool={tool} />
                            ))}
                          </div>
                        ) : null}
                        {run.usage && run.phase !== "streaming" ? (
                          <p className="text-xs text-muted">
                            本轮 tokens：输入 {run.usage.prompt} / 输出 {run.usage.completion}
                          </p>
                        ) : null}
                        {run.stopReason === "max_iterations" ? (
                          <p className="text-xs text-amber-700 dark:text-amber-300">
                            已达到本轮工具调用上限。
                          </p>
                        ) : null}
                      </div>
                    </div>
                  </>
                ) : null}

                {pending ? (
                  <ConfirmCard
                    action={pending}
                    busy={confirming}
                    onApprove={() => void resolvePending(true)}
                    onReject={() => void resolvePending(false)}
                  />
                ) : null}
              </div>
            )}
          </div>

          <div className="border-t border-border bg-surface p-3">
            <textarea
              className="min-h-20 w-full resize-y rounded-lg border border-border bg-surface px-3 py-2 text-sm outline-none placeholder:text-muted focus:border-accent disabled:opacity-60"
              aria-label="聊天消息"
              rows={3}
              maxLength={8000}
              value={input}
              disabled={inputDisabled || Boolean(pending)}
              placeholder={
                !activeSessionID
                  ? "先新建一个对话"
                  : pending
                    ? "请先确认上方的操作"
                    : !llmReady
                      ? "请先在设置里配置 AI"
                      : "输入消息，Enter 发送，Shift+Enter 换行"
              }
              onChange={(event) => setInput(event.target.value)}
              onKeyDown={onInputKeyDown}
            />
            <div className="mt-2 flex items-center justify-between gap-2">
              <span className="text-xs text-muted">{input.length}/8000</span>
              <div className="flex gap-2">
                {run?.phase === "streaming" ? (
                  <Button size="sm" variant="secondary" onPress={() => void stop()}>
                    停止
                  </Button>
                ) : null}
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={
                    inputDisabled || Boolean(pending) || !input.trim() ||
                    run?.phase === "streaming"
                  }
                  onPress={() => void send()}
                >
                  发送
                </Button>
              </div>
            </div>
          </div>
        </section>
      </div>
    </PageShell>
  );
}

function MessageBubble({ role, content }: { role: "user" | "assistant"; content: string }) {
  if (role === "user") {
    return (
      <div className="flex justify-end">
        <div className="max-w-[88%] rounded-2xl rounded-tr-md bg-accent px-3.5 py-2.5 text-sm text-accent-foreground">
          <p className="whitespace-pre-wrap break-words">{content}</p>
        </div>
      </div>
    );
  }
  return (
    <div className="flex justify-start">
      <div className="max-w-[88%] rounded-2xl rounded-tl-md bg-surface-secondary px-3.5 py-2.5 text-sm">
        <p className="whitespace-pre-wrap break-words">{content}</p>
      </div>
    </div>
  );
}

function ToolChip({ tool }: { tool: ToolEvent }) {
  const tone =
    tool.state === "error"
      ? "border-danger/30 bg-danger-soft text-danger-soft-foreground"
      : tool.state === "running"
        ? "border-sky-500/30 bg-sky-500/10 text-sky-800 dark:text-sky-200"
        : tool.state === "rejected" || tool.state === "skipped"
          ? "border-border bg-surface-secondary text-muted"
          : "border-emerald-500/30 bg-emerald-500/10 text-emerald-800 dark:text-emerald-200";
  return (
    <span className={`rounded-full border px-2.5 py-1 text-xs ${tone}`} title={tool.summary ?? tool.error}>
      {TOOL_LABELS[tool.name] ?? tool.name} · {TOOL_STATE_LABELS[tool.state] ?? tool.state}
      {tool.summary ? `：${tool.summary}` : ""}
    </span>
  );
}

function ConfirmCard({
  action,
  busy,
  onApprove,
  onReject,
}: {
  action: PendingAction;
  busy: boolean;
  onApprove: () => void;
  onReject: () => void;
}) {
  const dangerous = action.tool === "delete_task" || action.tool === "cancel_task";
  const approveLabel =
    action.tool === "delete_task"
      ? "确认删除"
      : action.tool === "cancel_task"
        ? "确认取消"
        : "确认完成";
  return (
    <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3">
      <p className="text-sm font-medium text-amber-900 dark:text-amber-100">需要确认</p>
      <p className="mt-1 text-sm text-amber-900/90 dark:text-amber-100/90">
        {action.summary || `${TOOL_LABELS[action.tool] ?? action.tool}？`}
      </p>
      {action.args && Object.keys(action.args).length > 0 ? (
        <details className="mt-2 text-xs text-amber-900/80 dark:text-amber-100/80">
          <summary className="cursor-pointer select-none">查看参数</summary>
          <pre className="mt-1 overflow-x-auto rounded-md bg-amber-950/5 p-2">
            {JSON.stringify(action.args, null, 2)}
          </pre>
        </details>
      ) : null}
      <div className="mt-3 flex gap-2">
        <Button
          size="sm"
          variant={dangerous ? "danger" : "primary"}
          isDisabled={busy}
          onPress={onApprove}
        >
          {busy ? "处理中…" : approveLabel}
        </Button>
        <Button size="sm" variant="secondary" isDisabled={busy} onPress={onReject}>
          取消
        </Button>
      </div>
    </div>
  );
}
