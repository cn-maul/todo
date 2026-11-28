import process from "node:process";
import { test, expect } from "@playwright/test";

const TOKEN = process.env.TODO_TEST_TOKEN;
const BASE_URL = process.env.TODO_E2E_BASE_URL ?? "http://127.0.0.1:8799";

test("core pages render with a valid token", async ({ page, request }) => {
  if (!TOKEN) {
    throw new Error("TODO_TEST_TOKEN is not set; run via playwright.config.ts");
  }

  const auth = { Authorization: `Bearer ${TOKEN}` };
  const title = `E2E 任务 ${Date.now()}`;

  const created = await request.post("/api/v1/tasks", {
    headers: auth,
    data: { title, status: "active" },
  });
  expect(created.status()).toBe(201);

  const body = (await created.json()) as { ref: string };
  expect(body.ref).toMatch(/^T\d{3,}$/);

  await page.addInitScript(
    ([key, value]) => localStorage.setItem(key, value),
    ["todo.token", TOKEN],
  );

  await page.goto("/tasks");
  await expect(page.getByRole("heading", { name: "任务", exact: true })).toBeVisible();
  await expect(page.getByText(title)).toBeVisible();

  // A task deleted from "todo" must be visible in the trash. This is the
  // regression guard for the old status=cancelled-only query.
  const deleted = await request.delete(`/api/v1/tasks/${body.ref}`, {
    headers: auth,
  });
  expect(deleted.status()).toBe(204);

  await page.goto("/trash");
  await expect(page.getByRole("heading", { name: "回收站", exact: true })).toBeVisible();
  await expect(page.getByText(title)).toBeVisible();

  await page.goto("/logs");
  await expect(page.getByRole("heading", { name: "审计日志", exact: true })).toBeVisible();

  await page.goto("/settings");
  await expect(page.getByRole("heading", { name: "设置", exact: true })).toBeVisible();

  await page.goto("/chat");
  await expect(page.getByRole("heading", { name: "对话", exact: true })).toBeVisible();

  // The API base URL is used only by the request fixture above; keep the
  // assertion explicit so a misconfigured baseURL fails loudly.
  expect(BASE_URL).toContain("127.0.0.1");
});

test("a completed task can be reopened from the detail page", async ({ page, request }) => {
  if (!TOKEN) {
    throw new Error("TODO_TEST_TOKEN is not set; run via playwright.config.ts");
  }
  const auth = { Authorization: `Bearer ${TOKEN}` };
  const created = await request.post("/api/v1/tasks", {
    headers: auth,
    data: { title: `重开任务 ${Date.now()}`, status: "active" },
  });
  expect(created.status()).toBe(201);
  const { ref } = (await created.json()) as { ref: string };

  await page.addInitScript(
    ([key, value]) => localStorage.setItem(key, value),
    ["todo.token", TOKEN],
  );
  await page.goto(`/tasks/${ref}`);
  await expect(page.getByRole("button", { name: "完成", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "完成", exact: true }).click();
  await expect(page.getByText("已完成", { exact: true })).toBeVisible();

  await page.getByRole("button", { name: "重新打开", exact: true }).click();
  await expect(page.getByText("待办", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "重新打开", exact: true })).toHaveCount(0);
});
