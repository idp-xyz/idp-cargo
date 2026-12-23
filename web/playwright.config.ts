import { defineConfig } from '@playwright/test';

// The browser walks (验收标准_阶段11_界面.md 十 24): against a real cargo-api serving the built UI on this machine
// (CARGO_UI, default http://127.0.0.1:8191), with the tenants a walk made (see e2e/README.md).
export default defineConfig({
  testDir: 'e2e',
  timeout: 60_000,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: process.env.CARGO_UI || 'http://127.0.0.1:8191',
    locale: 'zh-CN',
    timezoneId: 'Asia/Shanghai',
    viewport: { width: 1440, height: 900 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
});
