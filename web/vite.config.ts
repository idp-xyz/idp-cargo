/// <reference types="vitest/config" />
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';

// The UI is served by cargo-api on the API's own origin (-ui-dir). In development, Vite serves it and proxies the API's
// paths to a running cargo-api (the trial at 127.0.0.1:8097 unless CARGO_API is set), so the browser still sees one
// origin. The proxy reaches cargo-api from this machine, so it would pass POST /dev/sessions on to it for anyone who
// can reach Vite: Vite listens on 127.0.0.1 only, and the dev login through the proxy is refused unless the request
// itself comes from this machine (十之三 M3). Never run it with --host.
const api = process.env.CARGO_API || 'http://127.0.0.1:8097';
const proxied = { target: api, changeOrigin: true, xfwd: false };

const loopback = (addr: string | undefined) => !!addr && (addr === '::1' || addr.startsWith('127.') || addr.startsWith('::ffff:127.'));

/** Refuses /dev/* from anything but this machine, before Vite's proxy sees it. */
function devLoginFromThisMachineOnly(): Plugin {
  return {
    name: 'cargo-dev-login-loopback-only',
    configureServer(server) {
      server.middlewares.use('/dev', (req, res, next) => {
        if (loopback(req.socket.remoteAddress)) return next();
        res.statusCode = 403;
        res.end('the development login is for this machine only');
      });
    },
  };
}

export default defineConfig({
  plugins: [react(), devLoginFromThisMachineOnly()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: { '/v1': proxied, '/ui-config': proxied, '/dev': proxied, '/healthz': proxied, '/readyz': proxied },
  },
  // One chunk for now (about 600 KB, 180 KB gzip); the modules' pages are split off as they come (V2.180 on).
  build: { outDir: 'dist', sourcemap: true, assetsDir: 'assets', chunkSizeWarningLimit: 700 },
  test: { environment: 'jsdom', include: ['src/**/*.test.{ts,tsx}'] },
});
