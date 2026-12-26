import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";

// 字幕查找插件使用原生 DOM，不依赖 Vue；单独构建为插件包内的 app.js。
export default defineConfig({
  root: fileURLToPath(new URL("../plugins/subtitle-search/ui", import.meta.url)),
  publicDir: false,
  base: "./",
  build: {
    outDir: "dist",
    emptyOutDir: true,
    lib: {
      entry: fileURLToPath(new URL("../plugins/subtitle-search/ui/app.ts", import.meta.url)),
      name: "LitePanSubtitleSearch",
      formats: ["iife"],
      fileName: () => "app.js",
    },
  },
});
