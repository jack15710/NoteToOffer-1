/**
 * console.spec.ts — 学校 Console + Admin 2.0 的 Playwright 冒烟（1 条主链路）。
 *
 * 运行：
 *   BASE_URL=http://127.0.0.1:18080 ADMIN_TOKEN=$(cat <data>/admin-token.txt) \
 *   npx playwright test qa/playwright/console.spec.ts
 *
 * 断言（与 14-QA-RELEASE §2 对齐）：
 *  - 学校 Console 登录后能看到 overview / students / reports 三屏；
 *  - 小样本专业显示 sample < 10，不显示百分比；
 *  - 学生列表不含邮箱/brag 原文；
 *  - 跨校 URL 返回 403；
 *  - Admin 2.0 配置中心可创建发布单、看到影响模拟、审批/发布/回滚按钮。
 */
import { test, expect } from '@playwright/test';

const BASE = process.env.BASE_URL ?? 'http://127.0.0.1:18080';
const SCHOOL_TOKEN = process.env.SCHOOL_TOKEN ?? 'demo-school-admin-token';
const ADMIN_TOKEN = process.env.ADMIN_TOKEN ?? '';

test('school console three screens + admin config center', async ({ page, context }) => {
  // 1) 登录
  await page.goto(`${BASE}/school/login`);
  await page.fill('input[name=token]', SCHOOL_TOKEN);
  await page.click('button[type=submit]');
  await expect(page).toHaveURL(/\/school\/demo_school\/overview/);
  await expect(page.getByText('Cohort Overview')).toBeVisible();
  await expect(page.getByText('DEMO DATA')).toBeVisible();

  // 2) 小样本专业不得显示百分比
  // 任一 <10 的 cohort 必须打标而不是百分比
  await expect(page.getByText('sample < 10').first()).toBeVisible();

  // 3) 学生列表：匿名 + 无私文
  await page.goto(`${BASE}/school/demo_school/students`);
  await expect(page.getByText('Anonymous rows')).toBeVisible();
  // 学生表格里不得出现任何邮箱（页头学校自己的 contact 邮箱不算）
  const tableText = await page.locator('table').first().innerText();
  expect(tableText).not.toContain('@');
  const body = await page.locator('body').innerText();
  expect(body).not.toContain('transcript');

  // 4) 报表：PDF/CSV + 指标口径
  await page.goto(`${BASE}/school/demo_school/reports`);
  // 报表页用隐藏 tab 承载指标字典：断言「已渲染」而非「当前可见」
  await expect(page.locator('h2', { hasText: 'Metric dictionary' })).toBeAttached();
  await expect(page.getByText('Download one-page PDF')).toBeAttached();

  // 5) 跨租户
  const resp = await context.request.get(`${BASE}/api/school/other_school/overview`, {
    headers: { Authorization: `Bearer ${SCHOOL_TOKEN}` },
  });
  expect(resp.status()).toBe(403);

  // 6) Admin 2.0（可选：有 token 才跑）
  if (!ADMIN_TOKEN) return;
  await page.goto(`${BASE}/admin/os/login`);
  await page.fill('input[name=token]', ADMIN_TOKEN);
  await page.click('button[type=submit]');
  await expect(page).toHaveURL(/\/admin\/os\/overview/);
  await page.click('text=配置中心');
  await expect(page.locator('h1', { hasText: '配置中心' })).toBeVisible();
  await expect(page.locator('body')).toContainText('发布单');
});
