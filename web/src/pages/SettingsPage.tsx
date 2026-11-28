import { useEffect, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button, Input } from "@heroui/react";
import { errorMessage, type APIClient } from "../lib/api";

export default function SettingsPage({ client }: { client: APIClient }) {
  const queryClient = useQueryClient();
  const [endpoint, setEndpoint] = useState("");
  const [model, setModel] = useState("");
  const [apiKey, setAPIKey] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const settingsQuery = useQuery({
    queryKey: ["llm-settings"],
    queryFn: () => client.getLLMSettings(),
  });

  useEffect(() => {
    const data = settingsQuery.data;
    if (data) {
      setEndpoint(data.endpoint);
      setModel(data.model);
    }
  }, [settingsQuery.data]);

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["llm-settings"] });

  const saveMutation = useMutation({
    mutationFn: () =>
      client.saveLLMSettings({
        endpoint: endpoint.trim(),
        model: model.trim(),
        api_key: apiKey.trim(),
      }),
    onSuccess: () => {
      setAPIKey("");
      setError("");
      setNotice("已保存");
      void invalidate();
    },
    onError: (err: unknown) => {
      setNotice("");
      setError(errorMessage(err));
    },
  });

  const clearMutation = useMutation({
    mutationFn: () => client.clearLLMSettings(),
    onSuccess: () => {
      setEndpoint("");
      setModel("");
      setAPIKey("");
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

  const data = settingsQuery.data;

  return (
    <div className="max-w-2xl space-y-5">
      <header>
        <h1 className="text-xl font-semibold">LLM 设置</h1>
        <p className="mt-1 text-sm text-muted">
          配置用于对话的模型服务。保存时会探测一次 Endpoint 以确定协议。
          {data ? ` 当前状态：${data.has_key ? "已配置 Key" : "未配置 Key"}` : ""}
        </p>
      </header>

      <form className="space-y-4 rounded-xl border border-border bg-surface p-4" onSubmit={submit}>
        <label className="block space-y-1.5">
          <span className="text-sm font-medium">Endpoint</span>
          <Input
            placeholder="https://api.example.com/v1"
            value={endpoint}
            onChange={(event) => setEndpoint(event.target.value)}
          />
        </label>
        <label className="block space-y-1.5">
          <span className="text-sm font-medium">模型</span>
          <Input
            placeholder="例如 gpt-4o / claude-sonnet-4-5 / qwen-max"
            value={model}
            onChange={(event) => setModel(event.target.value)}
          />
        </label>
        <label className="block space-y-1.5">
          <span className="text-sm font-medium">API Key</span>
          <Input
            type="password"
            autoComplete="off"
            placeholder={data?.has_key ? "已保存（留空表示沿用旧 Key）" : "必填"}
            value={apiKey}
            onChange={(event) => setAPIKey(event.target.value)}
          />
        </label>

        {notice ? <p className="text-sm text-success">{notice}</p> : null}
        {error ? (
          <p className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
            {error}
          </p>
        ) : null}

        <div className="flex gap-2">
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
            onPress={() => {
              if (confirm("清除已保存的 LLM 配置？")) clearMutation.mutate();
            }}
            isDisabled={clearMutation.isPending || !data?.endpoint}
          >
            清除
          </Button>
        </div>
      </form>
    </div>
  );
}
