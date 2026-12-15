/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import react from "@vitejs/plugin-react";

// The dev server proxies API calls to a locally running pulse-server.
// Ports are fixed: server 4320, Vite 4321.
export default defineConfig({
  plugins: [
    react(),
    {
      // go:embed needs at least one file in dist/ on a fresh clone; keep the
      // tracked placeholder after Vite empties the directory.
      name: "keep-dist-placeholder",
      closeBundle() {
        writeFileSync(resolve(import.meta.dirname, "../internal/webui/dist/.gitkeep"), "");
      },
    },
  ],
  server: {
    host: "127.0.0.1",
    port: 4321,
    strictPort: true,
    proxy: {
      "/api": { target: "http://127.0.0.1:4320", changeOrigin: true },
      "/health": { target: "http://127.0.0.1:4320", changeOrigin: true },
    },
  },
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0,
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    css: false,
  },
});
