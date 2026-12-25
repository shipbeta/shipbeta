import { defineConfig } from "astro/config"

export default defineConfig({ devToolbar: { enabled: false }, markdown: { shikiConfig: { theme: "github-dark-high-contrast" } }, build: { inlineStylesheets: "always" } })
