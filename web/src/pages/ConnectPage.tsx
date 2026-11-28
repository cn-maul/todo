import { useState, type FormEvent } from "react";
import { Button, Card, Input } from "@heroui/react";
import { errorMessage } from "../lib/api";

export default function ConnectPage({ onConnected }: { onConnected: (token: string) => void }) {
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function connect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = token.trim();
    if (!value) return;
    setBusy(true);
    setError("");
    try {
      const { APIClient } = await import("../lib/api");
      await new APIClient(value).listTasks();
      onConnected(value);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-dvh items-center justify-center bg-background px-4 py-10 text-foreground">
      <main className="w-full max-w-md space-y-8">
        <header className="flex flex-col items-center gap-4 text-center">
          <span className="flex size-14 items-center justify-center rounded-2xl bg-gradient-to-br from-[var(--accent)] to-[var(--primary)] text-white shadow-lg shadow-[var(--accent)]/25">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" strokeLinejoin="round" className="size-7" aria-hidden>
              <path d="M20 6 9 17l-5-5" />
            </svg>
          </span>
          <div className="space-y-1.5">
            <h1 className="text-2xl font-semibold tracking-tight">Todo</h1>
            <p className="text-sm text-muted">
              输入服务端生成的 API Token 开始使用，浏览器会记住它。
            </p>
          </div>
        </header>

        <Card className="rounded-2xl shadow-xl shadow-black/5">
          <Card.Content className="px-6 py-6">
            <form className="space-y-4" onSubmit={connect}>
              <label className="block space-y-1.5">
                <span className="text-sm font-medium">API Token</span>
                <Input
                  type="password"
                  autoComplete="off"
                  autoFocus
                  placeholder="至少 32 个字符"
                  value={token}
                  onChange={(event) => {
                    setToken(event.target.value);
                    setError("");
                  }}
                />
              </label>
              {error ? (
                <p className="rounded-xl border border-danger/30 bg-danger/10 px-3.5 py-2.5 text-sm text-danger">
                  {error}
                </p>
              ) : null}
              <Button
                type="submit"
                variant="primary"
                fullWidth
                isDisabled={busy || token.trim().length < 32}
              >
                {busy ? "连接中…" : "连接"}
              </Button>
            </form>
          </Card.Content>
        </Card>

        <p className="text-center text-xs text-muted">
          忘记 Token？在服务器上运行{" "}
          <code className="rounded bg-surface-secondary px-1.5 py-0.5 font-mono">./bin/todo token</code>
          {" "}查看，文件位于{" "}
          <code className="rounded bg-surface-secondary px-1.5 py-0.5 font-mono">data/token</code>。
        </p>
      </main>
    </div>
  );
}
