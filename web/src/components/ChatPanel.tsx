import { useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, ScrollShadow, Spinner, TextArea, Tooltip } from "@heroui/react";
import SelectNative from "./SelectNative";
import { errorMessage, type APIClient, type ChatMessage } from "../lib/api";
import { PlusIcon, SendIcon, SparklesIcon, TrashIcon } from "./icons";

export default function ChatPanel({ client }: { client: APIClient }) {
  const queryClient = useQueryClient();
  const [content, setContent] = useState("");
  const [error, setError] = useState("");
  const bottomRef = useRef<HTMLDivElement>(null);

  const sessionsQuery = useQuery({
    queryKey: ["chat-sessions"],
    queryFn: () => client.listSessions(),
  });

  const [selectedSessionId, setSelectedSessionId] = useState<number | null>(null);
  const sessions = useMemo(() => sessionsQuery.data?.items ?? [], [sessionsQuery.data]);
  // No explicit selection yet → fall back to the most recent session.
  const sessionId = selectedSessionId ?? sessions[0]?.id ?? null;
  const setSessionId = setSelectedSessionId;

  const messagesQuery = useQuery({
    queryKey: ["chat-messages", sessionId],
    queryFn: () => client.listMessages(sessionId!),
    enabled: sessionId !== null,
  });

  const createSessionMutation = useMutation({
    mutationFn: () => client.createSession(),
    onSuccess: (session) => {
      queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
      setSessionId(session.id);
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  // Never require the user to press "new session": create the first one
  // automatically. The ref guards against StrictMode double-invocation.
  const autoCreated = useRef(false);
  useEffect(() => {
    if (autoCreated.current || sessionsQuery.isLoading) return;
    if (sessions.length === 0 && !createSessionMutation.isPending) {
      autoCreated.current = true;
      createSessionMutation.mutate();
    }
  }, [sessionsQuery.isLoading, sessions.length, createSessionMutation]);

  const deleteSessionMutation = useMutation({
    mutationFn: (id: number) => client.deleteSession(id),
    onSuccess: (_data, id) => {
      queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
      if (sessionId === id) setSessionId(null);
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  const sendMutation = useMutation({
    mutationFn: (text: string) => client.sendMessage(sessionId!, text),
    onMutate: () => {
      setError("");
    },
    onSuccess: (data) => {
      setContent("");
      queryClient.invalidateQueries({ queryKey: ["chat-messages", sessionId] });
      queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
      // The AI may have created/updated/deleted tasks via tools — refresh
      // the task list immediately so changes appear without a manual reload.
      if (data.actions?.length) {
        queryClient.invalidateQueries({ queryKey: ["tasks"] });
      }
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messagesQuery.data, sendMutation.isPending]);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const text = content.trim();
    if (!text || sessionId === null || sendMutation.isPending) return;
    sendMutation.mutate(text);
  }

  // Enter sends, Shift+Enter inserts a newline; no manual line breaks needed
  // for this use case.
  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      submit(event as unknown as FormEvent<HTMLFormElement>);
    }
  }

  const messages = messagesQuery.data?.items ?? [];


  return (
    <div className="flex h-full flex-col gap-3">
      <div className="flex items-center gap-1.5">
        <SelectNative
          aria-label="选择会话"
          className="min-w-0 flex-1"
          value={sessionId !== null ? String(sessionId) : ""}
          onChange={(event) => {
            const v = event.target.value;
            if (v !== "") setSessionId(Number(v));
          }}
        >
          {sessions.length === 0 ? <option value="">暂无会话</option> : null}
          {sessions.map((session) => (
            <option key={session.id} value={String(session.id)}>
              {session.title || `会话 ${session.id}`}
            </option>
          ))}
        </SelectNative>
        <Tooltip>
          <Button
            isIconOnly
            aria-label="新建会话"
            variant="ghost"
            onPress={() => createSessionMutation.mutate()}
            isDisabled={createSessionMutation.isPending}
          >
            <PlusIcon className="size-4" />
          </Button>
          <Tooltip.Content>新建会话</Tooltip.Content>
        </Tooltip>
        {sessionId !== null ? (
          <Tooltip>
            <Button
              isIconOnly
              aria-label="删除当前会话"
              variant="ghost"
              className="text-danger hover:bg-danger/10"
              onPress={() => {
                if (confirm("删除当前会话及其全部消息？")) {
                  deleteSessionMutation.mutate(sessionId);
                }
              }}
            >
              <TrashIcon className="size-4" />
            </Button>
            <Tooltip.Content>删除当前会话</Tooltip.Content>
          </Tooltip>
        ) : null}
      </div>

      {sessions.length === 0 && !sessionsQuery.isLoading ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border px-6 text-center">
          <div className="flex size-11 items-center justify-center rounded-2xl bg-surface-secondary text-muted">
            <SparklesIcon className="size-5" />
          </div>
          <p className="text-sm text-muted">正在准备会话…</p>
        </div>
      ) : (
        <ScrollShadow className="min-h-0 flex-1 rounded-2xl border border-border bg-background">
          <div className="flex flex-col gap-2.5 p-3">
            {messagesQuery.isLoading ? (
              <div className="flex justify-center py-8">
                <Spinner />
              </div>
            ) : (
              messages.map((message) => (
                <Bubble key={message.id} message={message} />
              ))
            )}
            {sendMutation.isPending ? (
              <div className="flex items-center gap-2 self-start rounded-2xl rounded-bl-md bg-surface-secondary px-3.5 py-2.5 text-sm text-muted">
                <Spinner className="size-3.5" />
                AI 正在思考（可能正在操作任务）…
              </div>
            ) : null}
            <div ref={bottomRef} />
          </div>
        </ScrollShadow>
      )}

      {error ? (
        <p className="rounded-xl border border-danger/30 bg-danger/10 px-3 py-2 text-xs text-danger">
          {error}
        </p>
      ) : null}

      <form className="relative" onSubmit={submit}>
        <TextArea
          aria-label="消息内容"
          rows={2}
          placeholder="例如：帮我加一个明天交房租的任务（回车发送）"
          value={content}
          onChange={(event) => setContent(event.target.value)}
          onKeyDown={onKeyDown}
          className="w-full pr-12"
        />
        <Button
          type="submit"
          isIconOnly
          aria-label="发送"
          variant="primary"
          className="absolute bottom-2.5 right-2"
          isDisabled={!content.trim() || sessionId === null || sendMutation.isPending}
        >
          <SendIcon className="size-4" />
        </Button>
      </form>
    </div>
  );
}

function Bubble({ message }: { message: ChatMessage }) {
  const isUser = message.role === "user";
  return (
    <div className={`flex ${isUser ? "justify-end" : "justify-start"}`}>
      <div
        className={`max-w-[88%] rounded-2xl px-3.5 py-2.5 text-sm leading-relaxed whitespace-pre-wrap ${
          isUser
            ? "rounded-br-md bg-[var(--accent)] text-white"
            : "rounded-bl-md bg-surface-secondary text-foreground"
        }`}
      >
        {message.content}
      </div>
    </div>
  );
}
