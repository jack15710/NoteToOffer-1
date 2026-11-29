// 使用本机 Chrome（channel: chrome），不下载 Playwright 浏览器（离线/内网也能跑）。
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  timeout: 60_000,
  retries: 0,
  reporter: [['list']],
  use: {
    channel: 'chrome',
    headless: true,
    baseURL: process.env.BASE_URL ?? 'http://127.0.0.1:18080',
  },
});
