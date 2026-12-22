import react from "@vitejs/plugin-react";
import { type Plugin, defineConfig } from "vite";

/** Fetches the main font along with the styles, so text does not change shape after it appears. */
const preloadFont: Plugin = {
  name: "preload-font",
  transformIndexHtml: {
    order: "post",
    handler(_, { bundle }) {
      const font = Object.keys(bundle ?? {}).find((f) => f.includes("nunito-latin-wght"));
      return font ? [{ tag: "link", attrs: { rel: "preload", href: `/${font}`, as: "font", type: "font/woff2", crossorigin: true }, injectTo: "head" }] : [];
    },
  },
};

// The build lands inside the Go host, which embeds it.
export default defineConfig({
  plugins: [react(), preloadFont],
  build: { outDir: "../host/dist", emptyOutDir: true, target: ["es2022", "safari16"] },
  server: { proxy: { "/api": "http://localhost:8787" } },
});
