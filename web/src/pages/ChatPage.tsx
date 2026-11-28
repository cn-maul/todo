import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Input } from "@heroui/react";
import { errorMessage, type APIClient, type ChatMessage } from "../lib/api";

export default function ChatPage({ client }: { client: APIClient }) {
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
    onSuccess: () => {
      setContent("");
      queryClient.invalidateQueries({ queryKey: ["chat-messages", sessionId] });
      queryClient.invalidateQueries({ queryKey: ["chat-sessions"] });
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

  const messages: (ChatMessage | { id: number; role: string; content: string })[] =
    messagesQuery.data?.items ?? [];

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <select
          value={sessionId ?? ""}
          onChange={(event) => setSessionId(Number(event.target.value))}
          className="rounded-lg border border-border bg-surface px-2 py-1.5 text-sm"
          aria-label="选择会话"
        >
          {sessions.map((session) => (
            <option key={session.id} value={session.id}>
              {session.title || `会话 #${session.id}`}
            </option>
          ))}
        </select>
        <Button
          size="sm"
          variant="ghost"
          onPress={() => createSessionMutation.mutate()}
          isDisabled={createSessionMutation.isPending}
        >
          新建会话
        </Button>
        {sessionId !== null ? (
          <Button
            size="sm"
            variant="ghost"
            onPress={() => {
              if (confirm("删除当前会话及其全部消息？")) {
                deleteSessionMutation.mutate(sessionId);
              }
            }}
          >
            删除会话
          </Button>
        ) : null}
      </div>

      {sessions.length === 0 && !sessionsQuery.isLoading ? (
        <p className="py-8 text-center text-sm text-muted">
          还没有会话，点「新建会话」开始和 AI 对话管理任务。
        </p>
      ) : (
        <div className="flex min-h-[40vh] flex-col gap-3 rounded-xl border border-border bg-surface p-4">
          {messagesQuery.isLoading ? (
            <p className="py-8 text-center text-sm text-muted">加载中…</p>
          ) : (
            messages.map((message) => (
              <div
                key={message.id}
                className={`max-w-[85%] rounded-xl px-3 py-2 text-sm whitespace-pre-wrap ${
                  message.role === "user"
                    ? "self-end bg-accent text-accent-foreground"
                    : "self-start bg-surface-secondary text-foreground"
                }`}
              >
                {message.content}
              </div>
            ))
          )}
          {sendMutation.isPending ? (
            <div className="self-start rounded-xl bg-surface-secondary px-3 py-2 text-sm text-muted">
              AI 正在思考（可能需要操作任务）…
            </div>
          ) : null}
          <div ref={bottomRef} />
        </div>
      )}

      {error ? (
        <p className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
          {error}
        </p>
      ) : null}

      <form className="flex gap-2" onSubmit={submit}>
        <Input
          className="flex-1"
          placeholder="例如：帮我加一个明天交房租的任务"
          value={content}
          onChange={(event) => setContent(event.target.value)}
        />
        <Button
          type="submit"
          variant="primary"
          isDisabled={!content.trim() || sessionId === null || sendMutation.isPending}
        >
          发送
        </Button>
      </form>
    </div>
  );
}
