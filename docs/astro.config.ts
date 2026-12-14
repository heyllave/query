import { defineConfig } from "astro/config";

// The site is published as a GitHub Pages project page, so every URL lives
// under /query. Internal links in pages and layouts are written relative
// (../grammar/), which keeps them correct under any base.
export default defineConfig({
  site: "https://heyllave.github.io",
  base: "/query",
});
