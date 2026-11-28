import { useEffect, useState, type FormEvent } from "react";
import { Button, Card, Input } from "@heroui/react";
import { APIClient, errorMessage, fetchHealth, type Health } from "../lib/api";

export default function ConnectPage({ onConnected }: { onConnected: (token: string) => void }) {
  const [token, setToken] = useState("");
  const [health, setHealth] = useState<Health | null>(null);
  const [healthError, setHealthError] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    fetchHealth(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setHealth(data);
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) setHealthError(errorMessage(err));
      });
    return () => controller.abort();
  }, []);

  async function connect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = token.trim();
    if (!value) return;
    setBusy(true);
    setError("");
    try {
      await new APIClient(value).meta();
      onConnected(value);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-h-dvh items-center justify-center bg-background px-4 py-10 text-foreground">
      <main className="w-full max-w-md space-y-5">
        <header className="space-y-2">
          <p className="text-sm text-muted">自托管 · Go + React + rosetta</p>
          <h1 className="text-3xl font-semibold tracking-tight">Todo 云服务</h1>
          <p className="text-sm text-muted">
            输入服务端的 API Token（保存在 data/token，可在服务器运行 ./todo token
            查看）。网页与安卓客户端共用同一套版本化 API。
          </p>
        </header>

        <Card>
          <Card.Header>
            <Card.Title>连接服务</Card.Title>
            <Card.Description>
              {health
                ? `服务端 ${health.version} · API v${health.api_version}`
                : healthError
                  ? `无法连接：${healthError}`
                  : "正在检测服务状态…"}
            </Card.Description>
          </Card.Header>
          <Card.Content>
            <form className="space-y-3" onSubmit={connect}>
              <label className="block text-sm font-medium" htmlFor="token">
                API Token
              </label>
              <Input
                id="token"
                type="password"
                autoComplete="off"
                autoFocus
                className="w-full"
                placeholder="至少 32 个字符"
                value={token}
                onChange={(event) => {
                  setToken(event.target.value);
                  setError("");
                }}
              />
              <div className="flex flex-wrap items-center gap-3">
                <Button
                  type="submit"
                  variant="primary"
                  isDisabled={busy || token.trim().length < 32}
                >
                  {busy ? "连接中…" : "连接"}
                </Button>
                {error ? <span className="text-sm text-danger">{error}</span> : null}
              </div>
            </form>
            <p className="mt-4 text-xs text-muted">
              忘记 Token？在服务器上运行 <code className="rounded bg-surface-secondary px-1 py-0.5">./bin/todo token</code>{" "}
              查看，文件位于 <code className="rounded bg-surface-secondary px-1 py-0.5">data/token</code>。
            </p>
          </Card.Content>
        </Card>
      </main>
    </div>
  );
}
