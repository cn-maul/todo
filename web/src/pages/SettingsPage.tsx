import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Input } from "@heroui/react";
import {
  errorMessage,
  LLM_PROTOCOLS,
  type APIClient,
  type LLMTestResult,
} from "../lib/api";

export default function SettingsPage({ client }: { client: APIClient }) {
  const queryClient = useQueryClient();
  // Local edits; null means "show the value stored on the server".
  const [endpointInput, setEndpointInput] = useState<string | null>(null);
  const [modelInput, setModelInput] = useState<string | null>(null);
  const [protocolInput, setProtocolInput] = useState<string | null>(null);
  const [apiKeyInput, setAPIKeyInput] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const settingsQuery = useQuery({
    queryKey: ["llm-settings"],
    queryFn: () => client.getLLMSettings(),
  });

  const stored = settingsQuery.data;
  const endpoint = endpointInput ?? stored?.endpoint ?? "";
  const model = modelInput ?? stored?.model ?? "";
  const protocol = protocolInput ?? stored?.protocol ?? "auto";

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["llm-settings"] });

  const saveMutation = useMutation({
    mutationFn: () =>
      client.saveLLMSettings({
        endpoint: endpoint.trim(),
        model: model.trim(),
        api_key: apiKeyInput.trim(),
        protocol,
      }),
    onSuccess: (data) => {
      setAPIKeyInput("");
      setError("");
      setNotice("已保存。可以用「测试连接」验证一次真实请求。");
      void invalidate();
      void data;
    },
    onError: (err: unknown) => {
      setNotice("");
      setError(errorMessage(err));
    },
  });

  const testMutation = useMutation({
    mutationFn: () => client.testLLMSettings(),
    onMutate: () => {
      setError("");
      setNotice("");
    },
    onError: (err: unknown) => setError(errorMessage(err)),
  });

  const clearMutation = useMutation({
    mutationFn: () => client.clearLLMSettings(),
    onSuccess: () => {
      setEndpointInput(null);
      setModelInput(null);
      setProtocolInput(null);
      setAPIKeyInput("");
      setError("");
      setNotice("已清除配置");
      void invalidate();
    },
    onError: (err: unknown) => {
      setNotice("");
      setError(errorMessage(err));
    },
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    saveMutation.mutate();
  }

  const testResult: LLMTestResult | undefined = testMutation.data;
  const hasStoredKey = Boolean(stored?.has_key);

  return (
    <div className="max-w-2xl space-y-5">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold">LLM 设置</h1>
        <p className="text-sm text-muted">
          配置用于 AI 对话的模型服务。保存后点「测试连接」做一次真实请求验证。
        </p>
      </header>

      {stored && stored.endpoint ? (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 rounded-xl border border-border bg-surface px-4 py-3 text-xs">
          <span className="text-muted">
            当前：<code className="rounded bg-surface-secondary px-1 py-0.5">{stored.endpoint}</code>
          </span>
          <span className="text-muted">
            模型 <span className="font-medium text-foreground">{stored.model}</span>
          </span>
          <span className="text-muted">
            协议 <span className="font-medium text-foreground">{stored.protocol || "auto"}</span>
          </span>
          <span className="text-muted">
            Key{" "}
            {hasStoredKey ? (
              <span className="font-medium text-foreground">{stored.key_hint}</span>
            ) : (
              <span className="font-medium text-danger">未设置</span>
            )}
          </span>
        </div>
      ) : null}

      <form className="space-y-5 rounded-xl border border-border bg-surface p-5" onSubmit={submit}>
        <Field
          label="Endpoint"
          hint="填到 /v1 为止，不要带 /chat/completions 等请求路径。"
        >
          <Input
            placeholder="https://api.deepseek.com/v1"
            value={endpoint}
            onChange={(event) => setEndpointInput(event.target.value)}
          />
        </Field>

        <Field label="模型" hint="服务方的模型 ID，例如 deepseek-chat、qwen-max、gpt-4o。">
          <Input
            placeholder="deepseek-chat"
            value={model}
            onChange={(event) => setModelInput(event.target.value)}
          />
        </Field>

        <Field
          label="协议"
          hint="自动探测失败会默认 OpenAI Chat。对话报 401/404 时，手动选「OpenAI Chat」再试。"
        >
          <select
            value={protocol}
            onChange={(event) => setProtocolInput(event.target.value)}
            className="h-10 w-full rounded-lg border border-border bg-surface px-3 text-sm"
          >
            {LLM_PROTOCOLS.map((p) => (
              <option key={p} value={p}>
                {protocolLabel(p)}
              </option>
            ))}
          </select>
        </Field>

        <Field
          label="API Key"
          hint={
            hasStoredKey
              ? `已保存 ${stored?.key_hint}（留空表示沿用旧 Key）`
              : "必填（本机服务如 Ollama 可留空）"
          }
        >
          <Input
            type="password"
            autoComplete="off"
            placeholder={hasStoredKey ? "留空沿用旧 Key" : "sk-…"}
            value={apiKeyInput}
            onChange={(event) => setAPIKeyInput(event.target.value)}
          />
        </Field>

        {notice ? <Banner tone="ok">{notice}</Banner> : null}
        {error ? <Banner tone="error">{error}</Banner> : null}

        <div className="flex flex-wrap gap-2">
          <Button
            type="submit"
            variant="primary"
            isDisabled={saveMutation.isPending || !endpoint.trim() || !model.trim()}
          >
            {saveMutation.isPending ? "保存中…" : "保存"}
          </Button>
          <Button
            type="button"
            variant="ghost"
            onPress={() => testMutation.mutate()}
            isDisabled={testMutation.isPending || !stored?.endpoint}
          >
            {testMutation.isPending ? "测试中…" : "测试连接"}
          </Button>
          <Button
            type="button"
            variant="ghost"
            className="text-danger"
            onPress={() => {
              if (confirm("清除已保存的 LLM 配置？")) clearMutation.mutate();
            }}
            isDisabled={clearMutation.isPending || !stored?.endpoint}
          >
            清除
          </Button>
        </div>

        {testResult ? (
          testResult.ok ? (
            <Banner tone="ok">
              连接成功：{testResult.model}，耗时 {testResult.latency_ms}ms
            </Banner>
          ) : (
            <Banner tone="error">
              连接失败：{testResult.error}
              <span className="mt-1 block text-xs opacity-80">
                若是 401：请核对 Key 是否完整、Endpoint 是否只填到 /v1、协议是否选对。
              </span>
            </Banner>
          )
        ) : null}
      </form>
    </div>
  );
}

function protocolLabel(p: string): string {
  switch (p) {
    case "auto":
      return "自动探测";
    case "openai-chat":
      return "OpenAI Chat（多数兼容服务）";
    case "openai-responses":
      return "OpenAI Responses";
    case "anthropic":
      return "Anthropic";
    default:
      return p;
  }
}

function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: React.ReactNode;
}) {
  return (
    <label className="block space-y-1.5">
      <span className="text-sm font-medium">{label}</span>
      {children}
      {hint ? <span className="block text-xs text-muted">{hint}</span> : null}
    </label>
  );
}

function Banner({ tone, children }: { tone: "ok" | "error"; children: React.ReactNode }) {
  const cls =
    tone === "ok"
      ? "border-success/30 bg-success/10 text-success"
      : "border-danger/30 bg-danger/10 text-danger";
  return (
    <p className={`rounded-lg border px-3 py-2 text-sm whitespace-pre-wrap ${cls}`}>{children}</p>
  );
}
