/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// The UI is served by cargo-api on the API's own origin (-ui-dir). In development, Vite serves it and proxies the API's
// paths to a running cargo-api (the trial at 127.0.0.1:8097 unless CARGO_API is set), so the browser still sees one
// origin. The proxy adds no forwarding header, so POST /dev/sessions takes it as this machine's.
const api = process.env.CARGO_API || 'http://127.0.0.1:8097';
const proxied = { target: api, changeOrigin: true, xfwd: false };

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: { '/v1': proxied, '/ui-config': proxied, '/dev': proxied, '/healthz': proxied, '/readyz': proxied },
  },
  // One chunk for now (589 KB, 181 KB gzip); the modules' pages are split off as they come (V2.180 on).
  build: { outDir: 'dist', sourcemap: true, assetsDir: 'assets', chunkSizeWarningLimit: 700 },
  test: { environment: 'jsdom', include: ['src/**/*.test.{ts,tsx}'] },
});
