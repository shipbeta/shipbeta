import { readFileSync } from "node:fs"
import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

const server = "http://localhost:8090"

/** The install pages are made by the server and use one font file, under a name that stays the same. */
const installFont = {
  name: "install-font",
  generateBundle(this: { emitFile: (f: { type: "asset"; fileName: string; source: Uint8Array }) => string }) {
    const font = "node_modules/@fontsource-variable/archivo"
    this.emitFile({ type: "asset", fileName: "assets/archivo-v1.woff2", source: readFileSync(`${font}/files/archivo-latin-wdth-normal.woff2`) })
    this.emitFile({ type: "asset", fileName: "assets/archivo-license.txt", source: readFileSync(`${font}/LICENSE`) })
  },
}

export default defineConfig({
  plugins: [react(), tailwindcss(), installFont],
  resolve: { alias: { "@": path.resolve(import.meta.dirname, "src") } },
  // public/.gitkeep is copied back into dist, which Go needs to exist before the first build.
  build: { emptyOutDir: true, chunkSizeWarningLimit: 700 },
  server: { proxy: { "/api": server, "/i/": server, "/storage": server } },
  test: { include: ["src/**/*.test.ts"] },
})
