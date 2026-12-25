import { defineConfig } from "astro/config"

export default defineConfig({
  site: "https://getshipbeta.devtownhall.com",
  devToolbar: { enabled: false },
  markdown: { shikiConfig: { theme: "github-dark-high-contrast" } },
  build: { inlineStylesheets: "always" },
})
