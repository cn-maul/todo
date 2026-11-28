import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Card, Input, Spinner } from "@heroui/react";
import SelectNative from "../components/SelectNative";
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
    onSuccess: () => {
      setAPIKeyInput("");
      setError("");
      setNotice("已保存，可以用「测试连接」验证一次真实请求。");
      void invalidate();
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

  const testResult: LLMTestResult | undefined = testMutation.data;
  const hasStoredKey = Boolean(stored?.has_key);

  return (
    <div className="max-w-2xl space-y-6">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">设置</h1>
        <p className="text-sm text-muted">配置 AI 对话使用的模型服务，其余零配置。</p>
      </div>

      {stored && stored.endpoint ? (
        <Card className="rounded-2xl">
          <Card.Content className="flex flex-wrap items-center gap-x-6 gap-y-2 px-5 py-4 text-sm">
            <Stat label="Endpoint" value={stored.endpoint} mono />
            <Stat label="模型" value={stored.model} />
            <Stat label="协议" value={stored.protocol || "auto"} />
            <Stat
              label="Key"
              value={hasStoredKey ? (stored.key_hint || "已保存") : "未设置"}
              danger={!hasStoredKey}
            />
          </Card.Content>
        </Card>
      ) : null}

      <Card className="rounded-2xl">
        <Card.Header className="px-5 pt-5">
          <Card.Title>LLM 服务</Card.Title>
          <Card.Description>保存时会探测一次 Endpoint；对话报 401/404 时先点「测试连接」。</Card.Description>
        </Card.Header>
        <Card.Content className="space-y-5 px-5 py-5">
          <Field label="Endpoint" hint="填到 /v1 为止，不要带 /chat/completions 等请求路径。">
            <Input
              className="w-full"
              placeholder="https://api.deepseek.com/v1"
              value={endpoint}
              onChange={(event) => setEndpointInput(event.target.value)}
            />
          </Field>

          <Field label="模型" hint="服务方的模型 ID，例如 deepseek-chat、qwen-max、gpt-4o。">
            <Input
              className="w-full"
              placeholder="deepseek-chat"
              value={model}
              onChange={(event) => setModelInput(event.target.value)}
            />
          </Field>

          <Field
            label="协议"
            hint="自动探测失败会默认 OpenAI Chat；多数国内兼容服务都选这一项。"
          >
            <SelectNative
              aria-label="协议"
              value={protocol}
              onChange={(event) => setProtocolInput(event.target.value)}
            >
              {LLM_PROTOCOLS.map((p) => (
                <option key={p} value={p}>
                  {protocolLabel(p)}
                </option>
              ))}
            </SelectNative>
          </Field>

          <Field
            label="API Key"
            hint={
              hasStoredKey
                ? `已保存 ${stored?.key_hint}，留空表示沿用旧 Key`
                : "必填（仅本机服务如 Ollama 可留空）。Key 只存本地，永不回传。"
            }
          >
            <Input
              className="w-full"
              type="password"
              autoComplete="off"
              placeholder={hasStoredKey ? "留空沿用旧 Key" : "sk-…"}
              value={apiKeyInput}
              onChange={(event) => setAPIKeyInput(event.target.value)}
            />
          </Field>

          {notice ? <Banner tone="ok">{notice}</Banner> : null}
          {error ? <Banner tone="error">{error}</Banner> : null}

          <div className="flex flex-wrap gap-2 pt-1">
            <Button
              variant="primary"
              onPress={() => saveMutation.mutate()}
              isDisabled={saveMutation.isPending || !endpoint.trim() || !model.trim()}
            >
              {saveMutation.isPending ? "保存中…" : "保存"}
            </Button>
            <Button
              variant="secondary"
              onPress={() => testMutation.mutate()}
              isDisabled={testMutation.isPending || !stored?.endpoint}
            >
              {testMutation.isPending ? (
                <>
                  <Spinner className="size-3.5" /> 测试中…
                </>
              ) : (
                "测试连接"
              )}
            </Button>
            <Button
              variant="ghost"
              className="text-danger hover:bg-danger/10"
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
                {"\n"}若是 401：核对 Key 是否完整、Endpoint 是否只填到 /v1、协议是否选对。
              </Banner>
            )
          ) : null}
        </Card.Content>
      </Card>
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
  children: ReactNode;
}) {
  // A plain div: wrapping react-aria form controls in a native <label>
  // breaks their internal labelling and initial value display.
  return (
    <div className="block space-y-1.5">
      <span className="block text-sm font-medium">{label}</span>
      {children}
      {hint ? <span className="block text-xs text-muted">{hint}</span> : null}
    </div>
  );
}

function Stat({
  label,
  value,
  mono = false,
  danger = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
  danger?: boolean;
}) {
  return (
    <span className="inline-flex min-w-0 items-baseline gap-1.5">
      <span className="shrink-0 text-xs text-muted">{label}</span>
      <span
        className={`min-w-0 truncate text-sm font-medium ${
          danger ? "text-danger" : "text-foreground"
        } ${mono ? "font-mono text-xs" : ""}`}
        title={value}
      >
        {value}
      </span>
    </span>
  );
}

function Banner({ tone, children }: { tone: "ok" | "error"; children: ReactNode }) {
  const cls =
    tone === "ok"
      ? "border-success/30 bg-success/10 text-success"
      : "border-danger/30 bg-danger/10 text-danger";
  return (
    <p className={`rounded-xl border px-3.5 py-2.5 text-sm whitespace-pre-wrap ${cls}`}>
      {children}
    </p>
  );
}
