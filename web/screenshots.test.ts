import { test, expect } from '@playwright/test';

test.use({ browserName: 'firefox' });

const BASE_URL = 'http://127.0.0.1:8787';
const TOKEN = 'cFhe9S7bUhl9gm7pHbVTSARsB8motiUMAgeDCULsbHQ';

test('screenshots of all pages', async ({ page }) => {
  // Helper to set token and navigate
  const goto = async (path: string) => {
    await page.goto(`${BASE_URL}${path}`);
    // Set token in localStorage if on connect page
    if (path === '/' || path === '/connect') {
      await page.evaluate((t) => localStorage.setItem('todo_token', t), TOKEN);
      await page.reload();
    }
  };

  // 1. Connect / Login page
  await goto('/connect');
  await page.waitForSelector('text=连接成功', { timeout: 5000 }).catch(() => {});
  await page.screenshot({ path: 'screenshots/01-connect.png', fullPage: true });

  // 2. Tasks list page
  await goto('/');
  await page.waitForSelector('[data-testid="task-list"], .task-list, table, ul', { timeout: 10000 }).catch(() => {});
  await page.screenshot({ path: 'screenshots/02-tasks-list.png', fullPage: true });

  // 3. Create a test task to have something to show
  await page.evaluate(([baseUrl, t]) => {
    return fetch(`${baseUrl}/api/tasks`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${t}` },
      body: JSON.stringify({ title: '测试任务：部署 Todo 云服务', status: 'todo' })
    });
  }, [BASE_URL, TOKEN]);
  await page.waitForTimeout(500);
  await page.reload();
  await page.screenshot({ path: 'screenshots/03-tasks-with-data.png', fullPage: true });

  // 4. Task detail page (click first task)
  const firstTaskLink = page.locator('a[href^="/task/"]').first();
  if (await firstTaskLink.count() > 0) {
    await firstTaskLink.click();
    await page.waitForURL(/\/task\//);
    await page.waitForTimeout(500);
    await page.screenshot({ path: 'screenshots/04-task-detail.png', fullPage: true });
  }

  // 5. Chat page
  await goto('/chat');
  await page.waitForTimeout(1000);
  await page.screenshot({ path: 'screenshots/05-chat.png', fullPage: true });

  // 6. Settings page
  await goto('/settings');
  await page.waitForTimeout(1000);
  await page.screenshot({ path: 'screenshots/06-settings.png', fullPage: true });

  // 7. Logs page
  await goto('/logs');
  await page.waitForTimeout(1000);
  await page.screenshot({ path: 'screenshots/07-logs.png', fullPage: true });

  // 8. Trash page
  await goto('/trash');
  await page.waitForTimeout(1000);
  await page.screenshot({ path: 'screenshots/08-trash.png', fullPage: true });

  // 9. Mobile view - tasks list
  await page.setViewportSize({ width: 375, height: 667 });
  await goto('/');
  await page.waitForTimeout(500);
  await page.screenshot({ path: 'screenshots/09-mobile-tasks.png', fullPage: true });

  // 10. Mobile view - chat
  await goto('/chat');
  await page.waitForTimeout(500);
  await page.screenshot({ path: 'screenshots/10-mobile-chat.png', fullPage: true });
});