import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";

// 播放诊断插件的自定义界面；单独构建，不进入主程序 bundle。
export default defineConfig({
  root: fileURLToPath(new URL("../plugins/playback-diagnosis/ui", import.meta.url)),
  resolve: {
    alias: [{ find: "@", replacement: fileURLToPath(new URL("./src", import.meta.url)) }],
  },
  base: "./",
  publicDir: false,
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
});
