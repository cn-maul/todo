import { useCallback, useMemo, useState } from "react";
import { Link } from "react-router";
import { Button, Input } from "@heroui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { UseQueryResult } from "@tanstack/react-query";
import type {
  APIClient,
  LLMConfig,
  LLMModel,
  LLMProbeResponse,
  LLMProtocol,
  LLMTestResponse,
  UsageSummary,
} from "../lib/api";
import { errorMessage, formatDateTime } from "../lib/api";
import ErrorBanner from "../components/ErrorBanner";
import PageShell from "../components/PageShell";

const PROTOCOLS: { value: LLMProtocol; label: string }[] = [
  { value: "", label: "自动探测" },
  { value: "openai-chat", label: "OpenAI Chat" },
  { value: "openai-responses", label: "OpenAI Responses" },
  { value: "anthropic", label: "Anthropic" },
];

const PRESETS = [
  {
    id: "deepseek",
    label: "DeepSeek",
    provider: "deepseek",
    endpoint: "https://api.deepseek.com/v1",
    protocol: "openai-chat" as LLMProtocol,
  },
  {
    id: "openai",
    label: "OpenAI",
    provider: "openai",
    endpoint: "https://api.openai.com/v1",
    protocol: "openai-chat" as LLMProtocol,
  },
  {
    id: "anthropic",
    label: "Anthropic",
    provider: "anthropic",
    endpoint: "https://api.anthropic.com",
    protocol: "anthropic" as LLMProtocol,
  },
  {
    id: "ollama",
    label: "本地 Ollama（HTTP）",
    provider: "ollama",
    endpoint: "http://127.0.0.1:11434/v1",
    protocol: "openai-chat" as LLMProtocol,
  },
  {
    id: "custom",
    label: "自定义 / 其他兼容服务",
    provider: "custom",
    endpoint: "",
    protocol: "" as LLMProtocol,
  },
];

function endpointOrigin(value: string): string {
  try {
    const parsed = new URL(value.trim());
    return `${parsed.protocol}//${parsed.host}`.toLowerCase();
  } catch {
    return "";
  }
}

function presetFor(config?: LLMConfig): string {
  if (!config) return "custom";
  const match = PRESETS.find(
    (preset) =>
      preset.id !== "custom" &&
      preset.endpoint !== "" &&
      preset.endpoint === config.endpoint,
  );
  return match?.id ?? "custom";
}

export default function SettingsPage({
  client,
  onLogout,
  onTokenChanged,
  setup = false,
}: {
  client: APIClient;
  onLogout: () => void;
  onTokenChanged: (token: string) => void;
  setup?: boolean;
}) {
  const queryClient = useQueryClient();
  const [notice, setNotice] = useState("");

  const configQuery = useQuery({
    queryKey: ["llm-settings"],
    queryFn: () => client.getLLMSettings(),
    retry: false,
  });
  const metaQuery = useQuery({
    queryKey: ["meta"],
    queryFn: () => client.meta(),
    enabled: !setup,
  });
  const usageQuery = useQuery({
    queryKey: ["llm-usage"],
    queryFn: () => client.llmUsage(30),
    enabled: !setup,
    retry: false,
  });

  const invalidate = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["llm-settings"] });
    void queryClient.invalidateQueries({ queryKey: ["llm-usage"] });
    void queryClient.invalidateQueries({ queryKey: ["setup"] });
  }, [queryClient]);

  const handleDone = useCallback(
    (message: string) => {
      setNotice(message);
      invalidate();
    },
    [invalidate],
  );

  const config = configQuery.data;
  const loadError = configQuery.error ? errorMessage(configQuery.error) : "";

  return (
    <PageShell onLogout={onLogout}>
      <div className="space-y-6">
        <header>
          <h1 className="text-2xl font-semibold tracking-tight">
            {setup ? "连接 AI" : "设置"}
          </h1>
          <p className="mt-1 max-w-2xl text-sm text-muted">
            {setup
              ? "任务本身不依赖 AI。配置模型后，才能在对话里用自然语言增删改任务。"
              : "管理 LLM 供应商、模型与密钥。密钥加密保存在服务端，永不回传。"}
          </p>
        </header>

        {notice ? (
          <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-300">
            {notice}
          </div>
        ) : null}

        <LLMStatus config={config} loadError={loadError} setup={setup} />

        {configQuery.isLoading ? (
          <p className="py-8 text-center text-sm text-muted">读取配置中…</p>
        ) : (
          <LLMForm
            key={config?.updated_at ?? "new"}
            client={client}
            config={config}
            loadError={loadError}
            setup={setup}
            onDone={handleDone}
          />
        )}

        {!setup ? (
          <>
            <UsageCard query={usageQuery} />
            <TokenCard
              client={client}
              managedByEnv={metaQuery.data?.auth?.managed_by_env ?? false}
              onTokenChanged={onTokenChanged}
              onNotice={setNotice}
            />
          </>
        ) : (
          <div className="pt-1">
            <Link
              to="/tasks"
              className="text-sm font-medium text-accent underline-offset-4 hover:underline"
            >
              稍后配置，先使用任务 →
            </Link>
          </div>
        )}
      </div>
    </PageShell>
  );
}

function LLMStatus({
  config,
  loadError,
  setup,
}: {
  config?: LLMConfig;
  loadError: string;
  setup: boolean;
}) {
  if (loadError) {
    return (
      <div className="rounded-xl border border-red-500/30 bg-red-500/10 px-4 py-3 text-sm text-red-700 dark:text-red-300">
        已保存的 AI 配置无法读取：{loadError}。可以重新填写并保存，或清除旧配置。
      </div>
    );
  }
  if (!config || config.source === "none") {
    return (
      <div className="rounded-xl border border-border bg-surface px-4 py-3 text-sm text-muted">
        <span className="font-medium text-foreground">AI 未配置。</span>{" "}
        任务功能可正常使用。
        {setup ? "" : "在下方填写供应商信息即可启用对话功能。"}
      </div>
    );
  }
  return (
    <div className="rounded-xl border border-border bg-surface px-4 py-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span
          className={
            config.configured
              ? "rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-300"
              : "rounded-full bg-amber-500/10 px-2 py-0.5 text-xs font-medium text-amber-700 dark:text-amber-300"
          }
        >
          {config.configured ? "已配置" : "配置不完整"}
        </span>
        <span className="text-muted">
          来源：{config.source === "database" ? "网页设置" : "环境变量"}
        </span>
        {config.updated_at ? (
          <span className="text-muted">更新于 {formatDateTime(config.updated_at)}</span>
        ) : null}
      </div>
      <p className="mt-2 break-all text-sm">
        <span className="text-muted">模型：</span>
        {config.provider ? `${config.provider} / ` : ""}
        {config.model || "—"}
      </p>
      {config.endpoint ? (
        <p className="mt-1 break-all text-xs text-muted">{config.endpoint}</p>
      ) : null}
    </div>
  );
}

function LLMForm({
  client,
  config,
  loadError,
  setup,
  onDone,
}: {
  client: APIClient;
  config?: LLMConfig;
  loadError: string;
  setup: boolean;
  onDone: (message: string) => void;
}) {
  const [presetId, setPresetId] = useState(() => presetFor(config));
  const [provider, setProvider] = useState(config?.provider || "custom");
  const [endpoint, setEndpoint] = useState(config?.endpoint || "");
  const [model, setModel] = useState(config?.model || "");
  const [protocol, setProtocol] = useState<LLMProtocol>(config?.protocol || "");
  const [apiKey, setApiKey] = useState("");
  const [models, setModels] = useState<LLMModel[]>([]);
  const [probeInfo, setProbeInfo] = useState<LLMProbeResponse | null>(null);
  const [testResult, setTestResult] = useState<LLMTestResponse | null>(null);

  const savedKeySet = Boolean(config?.api_key_set) && !loadError;
  const savedEndpoint = config?.endpoint ?? "";
  const originChanged =
    savedEndpoint !== "" &&
    endpoint.trim() !== "" &&
    endpointOrigin(endpoint) !== "" &&
    endpointOrigin(endpoint) !== endpointOrigin(savedEndpoint);
  // The backend refuses to reuse a stored key across origins. Reflect that
  // rule in the form instead of letting the user discover it via an error.
  const needsKey = !savedKeySet || originChanged;
  const httpEndpoint = endpoint.trim().toLowerCase().startsWith("http://");

  const probe = useMutation({
    mutationFn: () =>
      client.probeLLM({
        endpoint: endpoint.trim(),
        api_key: apiKey.trim(),
        protocol,
        force: true,
      }),
    onSuccess: (result) => {
      setModels(result.models);
      setProbeInfo(result);
      setTestResult(null);
    },
  });

  const test = useMutation({
    mutationFn: () =>
      client.testLLM({
        endpoint: endpoint.trim(),
        api_key: apiKey.trim(),
        protocol,
        model: model.trim(),
      }),
    onSuccess: (result) => setTestResult(result),
  });

  const save = useMutation({
    mutationFn: () =>
      client.saveLLMSettings({
        provider: provider.trim(),
        endpoint: endpoint.trim(),
        model: model.trim(),
        protocol,
        api_key: apiKey.trim(),
      }),
    onSuccess: () => {
      setApiKey("");
      onDone(setup ? "AI 配置已保存，可以开始使用了" : "AI 配置已更新");
    },
  });

  const clear = useMutation({
    mutationFn: () => client.clearLLMSettings(),
    onSuccess: () => onDone("已清除数据库中的 AI 配置"),
  });

  const canSave =
    endpoint.trim() !== "" &&
    model.trim() !== "" &&
    (!needsKey || apiKey.trim() !== "") &&
    !save.isPending;
  const canProbe =
    endpoint.trim() !== "" && (!needsKey || apiKey.trim() !== "") && !probe.isPending;
  const canTest =
    endpoint.trim() !== "" &&
    model.trim() !== "" &&
    (!needsKey || apiKey.trim() !== "") &&
    !test.isPending;
  const pageError =
    errorMessage(save.error) ||
    errorMessage(clear.error) ||
    errorMessage(probe.error) ||
    errorMessage(test.error);

  function applyPreset(id: string) {
    setPresetId(id);
    const preset = PRESETS.find((item) => item.id === id);
    if (!preset || preset.id === "custom") return;
    setProvider(preset.provider);
    setEndpoint(preset.endpoint);
    setProtocol(preset.protocol);
    setModel("");
    setModels([]);
    setProbeInfo(null);
    setTestResult(null);
  }

  return (
    <form
      className="space-y-4 rounded-xl border border-border bg-surface p-4"
      onSubmit={(event) => {
        event.preventDefault();
        if (canSave) save.mutate();
      }}
    >
      {loadError ? (
        <p className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
          读取旧配置失败。重新填写全部字段（包括 API Key）并保存即可覆盖。
        </p>
      ) : null}

      <ErrorBanner message={pageError} />

      <div className="grid gap-4 sm:grid-cols-2">
        <label className="space-y-1.5 sm:col-span-2">
          <span className="text-sm font-medium">预设</span>
          <select
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm outline-none focus:border-accent"
            value={presetId}
            onChange={(event) => applyPreset(event.target.value)}
          >
            {PRESETS.map((preset) => (
              <option key={preset.id} value={preset.id}>
                {preset.label}
              </option>
            ))}
          </select>
        </label>

        <label className="space-y-1.5">
          <span className="text-sm font-medium">供应商名称</span>
          <Input
            className="w-full"
            aria-label="供应商名称"
            placeholder="custom"
            maxLength={64}
            value={provider}
            onChange={(event) => setProvider(event.target.value)}
          />
        </label>

        <label className="space-y-1.5">
          <span className="text-sm font-medium">协议</span>
          <select
            className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm outline-none focus:border-accent"
            value={protocol}
            onChange={(event) => setProtocol(event.target.value as LLMProtocol)}
          >
            {PROTOCOLS.map((item) => (
              <option key={item.value || "auto"} value={item.value}>
                {item.label}
              </option>
            ))}
          </select>
        </label>

        <label className="space-y-1.5 sm:col-span-2">
          <span className="text-sm font-medium">Endpoint</span>
          <Input
            className="w-full"
            aria-label="LLM Endpoint"
            placeholder="https://api.deepseek.com/v1"
            value={endpoint}
            onChange={(event) => {
              setEndpoint(event.target.value);
              setPresetId("custom");
              setModels([]);
              setProbeInfo(null);
              setTestResult(null);
            }}
          />
          {httpEndpoint ? (
            <span className="block text-xs text-amber-600 dark:text-amber-400">
              本地 HTTP 端点需要服务端设置 TODO_ALLOW_HTTP_LLM=true；Ollama
              的 API Key 可填任意占位值。
            </span>
          ) : null}
        </label>

        <label className="space-y-1.5">
          <span className="text-sm font-medium">模型</span>
          <Input
            className="w-full"
            aria-label="模型 ID"
            placeholder="deepseek-chat"
            maxLength={200}
            value={model}
            onChange={(event) => setModel(event.target.value)}
          />
        </label>

        <label className="space-y-1.5">
          <span className="text-sm font-medium">API Key</span>
          <Input
            className="w-full"
            aria-label="API Key"
            type="password"
            autoComplete="off"
            placeholder={
              originChanged
                ? "Endpoint 已更换，请重新输入 API Key"
                : savedKeySet
                  ? `已保存（末 4 位 ${config?.api_key_hint || "****"}），留空不修改`
                  : "请输入 API Key"
            }
            value={apiKey}
            onChange={(event) => setApiKey(event.target.value)}
          />
          {originChanged ? (
            <span className="text-xs text-amber-600 dark:text-amber-400">
              更换 Endpoint 的协议/主机/端口后，已保存的 Key 不会被复用；请重新输入。
            </span>
          ) : null}
        </label>

        {models.length > 0 ? (
          <label className="space-y-1.5 sm:col-span-2">
            <span className="text-sm font-medium">
              探测到的模型（{models.length}）
            </span>
            <select
              className="w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm outline-none focus:border-accent"
              value=""
              onChange={(event) => {
                if (event.target.value) setModel(event.target.value);
              }}
            >
              <option value="">选择后填入上方模型</option>
              {models.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.id}
                  {item.context_window
                    ? ` · ${Math.round(item.context_window / 1000)}k ctx`
                    : ""}
                </option>
              ))}
            </select>
          </label>
        ) : null}
      </div>

      {probeInfo ? (
        <div className="rounded-lg border border-border bg-surface-secondary px-3 py-2 text-sm">
          <p>
            协议：
            <code className="text-foreground">{probeInfo.protocol}</code>
            {probeInfo.detected_auto ? "（自动探测）" : ""}
          </p>
          {probeInfo.warning ? (
            <p className="mt-1 text-xs text-amber-600 dark:text-amber-400">
              {probeInfo.warning}
            </p>
          ) : null}
        </div>
      ) : null}

      {testResult ? (
        <div
          className={
            testResult.ok
              ? "rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-300"
              : "rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-sm text-red-700 dark:text-red-300"
          }
        >
          <p className="font-medium">
            {testResult.ok ? "连接成功" : "连接失败"} · {testResult.latency_ms} ms
          </p>
          <p className="mt-1 break-all text-xs">
            {testResult.protocol} / {testResult.model}
          </p>
          {testResult.reply ? (
            <p className="mt-1 break-all text-xs">回复：{testResult.reply}</p>
          ) : null}
          {testResult.error ? (
            <p className="mt-1 break-all text-xs">{testResult.error}</p>
          ) : null}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
        <Button
          type="button"
          variant="secondary"
          isDisabled={!canProbe}
          onPress={() => probe.mutate()}
        >
          {probe.isPending ? "探测中…" : "探测模型"}
        </Button>
        <Button
          type="button"
          variant="secondary"
          isDisabled={!canTest}
          onPress={() => test.mutate()}
        >
          {test.isPending ? "测试中…" : "测试连接"}
        </Button>
        <Button type="submit" variant="primary" isDisabled={!canSave}>
          {save.isPending ? "保存中…" : "保存配置"}
        </Button>
        {config?.source === "database" || loadError ? (
          <Button
            type="button"
            variant="danger-soft"
            className="ml-auto"
            isDisabled={clear.isPending}
            onPress={() => {
              if (
                !window.confirm(
                  "清除数据库中的 AI 配置？环境变量配置（若存在）会重新生效。",
                )
              ) {
                return;
              }
              clear.mutate();
            }}
          >
            {clear.isPending ? "清除中…" : "清除配置"}
          </Button>
        ) : null}
      </div>
    </form>
  );
}

function UsageCard({ query }: { query: UseQueryResult<UsageSummary> }) {
  if (query.isLoading) {
    return (
      <section className="rounded-xl border border-border bg-surface p-4 text-sm text-muted">
        读取用量…
      </section>
    );
  }
  if (query.error) {
    return (
      <section className="rounded-xl border border-border bg-surface p-4">
        <h2 className="text-sm font-semibold">用量</h2>
        <p className="mt-2 text-sm text-muted">
          暂时无法读取用量：{errorMessage(query.error)}
        </p>
      </section>
    );
  }
  const usage = query.data;
  if (!usage) return null;
  return (
    <section className="rounded-xl border border-border bg-surface p-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-sm font-semibold">近 {usage.days} 天用量</h2>
        <p className="text-xs text-muted">
          输入 {usage.total_prompt_tokens.toLocaleString("zh-CN")} tok · 输出{" "}
          {usage.total_completion_tokens.toLocaleString("zh-CN")} tok
        </p>
      </div>
      {usage.by_model.length === 0 ? (
        <p className="mt-2 text-sm text-muted">暂无调用记录。</p>
      ) : (
        <ul className="mt-3 divide-y divide-border text-sm">
          {usage.by_model.map((item) => (
            <li key={item.model} className="flex flex-wrap justify-between gap-2 py-1.5">
              <span className="break-all">{item.model}</span>
              <span className="tabular-nums text-muted">
                {item.prompt_tokens.toLocaleString("zh-CN")} /{" "}
                {item.completion_tokens.toLocaleString("zh-CN")}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function TokenCard({
  client,
  managedByEnv,
  onTokenChanged,
  onNotice,
}: {
  client: APIClient;
  managedByEnv: boolean;
  onTokenChanged: (token: string) => void;
  onNotice: (message: string) => void;
}) {
  const [newToken, setNewToken] = useState("");
  const [copied, setCopied] = useState(false);

  const rotate = useMutation({
    mutationFn: () => client.rotateToken(),
    onSuccess: (data) => {
      setNewToken(data.token);
      setCopied(false);
      onTokenChanged(data.token);
      onNotice("API Token 已轮换，旧 Token 已失效");
    },
  });

  const copy = useCallback(async () => {
    try {
      await navigator.clipboard.writeText(newToken);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }, [newToken]);

  const error = useMemo(() => errorMessage(rotate.error), [rotate.error]);

  return (
    <section className="rounded-xl border border-border bg-surface p-4">
      <h2 className="text-sm font-semibold">API Token</h2>
      <p className="mt-1 text-sm text-muted">
        网页与安卓客户端都用这个 Token 鉴权。轮换后旧 Token
        立即失效，需要在所有客户端重新输入。
      </p>
      {managedByEnv ? (
        <p className="mt-2 text-xs text-amber-600 dark:text-amber-400">
          当前 Token 由 TODO_TOKEN 环境变量管理，无法在网页轮换。
        </p>
      ) : null}
      <ErrorBanner message={error} />
      <div className="mt-3">
        <Button
          type="button"
          variant="danger"
          isDisabled={managedByEnv || rotate.isPending}
          onPress={() => {
            if (!window.confirm("轮换 Token？所有已连接的客户端会立即退出。")) {
              return;
            }
            rotate.mutate();
          }}
        >
          {rotate.isPending ? "轮换中…" : "轮换 Token"}
        </Button>
      </div>
      {newToken ? (
        <div className="mt-3 space-y-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3">
          <p className="text-sm font-medium text-amber-800 dark:text-amber-200">
            新 Token 只显示这一次，请现在复制保存：
          </p>
          <code className="block break-all rounded bg-background/60 px-2 py-1.5 text-xs">
            {newToken}
          </code>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" size="sm" variant="secondary" onPress={() => void copy()}>
              {copied ? "已复制" : "复制 Token"}
            </Button>
            <span className="text-xs text-amber-700 dark:text-amber-300">
              也可在服务端运行 ./bin/todo token 查看
            </span>
          </div>
        </div>
      ) : null}
    </section>
  );
}
