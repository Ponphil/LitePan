import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// 视频海报生成插件的自定义界面；单独构建，不进入主程序 bundle。
export default defineConfig({
  root: fileURLToPath(new URL("../plugins/cover-extract/ui", import.meta.url)),
  plugins: [vue()],
  resolve: {
    alias: [
      { find: "@", replacement: fileURLToPath(new URL("./src", import.meta.url)) },
      { find: /^vue$/, replacement: fileURLToPath(new URL("./node_modules/vue/dist/vue.runtime.esm-bundler.js", import.meta.url)) },
    ],
  },
  base: "./",
  publicDir: false,
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
});
