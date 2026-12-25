import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

const server = "http://localhost:8090"

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": path.resolve(import.meta.dirname, "src") } },
  // public/.gitkeep is copied back into dist, which Go needs to exist before the first build.
  build: { emptyOutDir: true, chunkSizeWarningLimit: 700 },
  server: { proxy: { "/api": server, "/i/": server, "/storage": server } },
  test: { include: ["src/**/*.test.ts"] },
})
