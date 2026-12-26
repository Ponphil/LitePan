import assert from "node:assert/strict";
import { createServer } from "vite";

const server = await createServer({ server: { middlewareMode: true, hmr: false } });
try {
  const { filesApi } = await server.ssrLoadModule("/src/api/files.ts");
  const { buildUploadTaskBreadcrumb } = await server.ssrLoadModule("/src/composables/upload/uploadTaskFormatters.ts");
  const { useOfflineDownloads } = await server.ssrLoadModule("/src/composables/useOfflineDownloads.ts");
  const { createSSRApp, h } = await import("vue");
  const { renderToString } = await import("vue/server-renderer");
  let offline, opened;
  await renderToString(createSSRApp({
    setup() {
      offline = useOfflineDownloads({ openDirectory: async (...args) => { opened = args; } });
      return () => h("div");
    },
  }));
  const root = { id: "", name: "根目录" }, short = [root, { id: "target", name: "当前目录" }];
  for (const upload of [true, false]) {
    for (const [mode, expected, parents] of [
      ["完整", [root, { id: "a", name: "甲" }, { id: "b", name: "乙" }, { id: "target", name: "丙" }], ["", "a", "b"]],
      ["缺失", short, ["", "a"]], ["异常", short, ["", "a"]], ["替换", short, ["", "a", "b"]],
      ["根目录", [root], []],
    ]) {
      const calls = [];
      filesApi.list = async (account, parent, opts) => {
        assert.equal(account, 7);
        assert.equal(opts?.forceRefresh, upload ? true : undefined);
        calls.push(parent);
        if (parent === "a" && mode === "异常") throw Error("读取失败");
        if (parent === "a" && mode === "缺失") return { items: [] };
        const [name, id] = { "": ["甲", "a"], a: ["乙", "b"], b: ["丙", mode === "替换" ? "other" : "target"] }[parent];
        return { items: [{ is_dir: true, name, id }] };
      };
      const target = mode === "根目录" ? (upload ? "custom-root" : "0") : "target";
      const path = "甲/乙/丙";
      if (upload) {
        assert.deepEqual(await buildUploadTaskBreadcrumb({ id: 7 }, { target_path: target, target_display_path: path }, () => "custom-root"), expected);
      } else {
        assert.equal(await offline.handlePrimaryAction({ account_id: 7, status: "success", target_parent_id: target, target_display_path: path }), true);
        assert.deepEqual(opened, [7, expected, { forceRefresh: true }]);
      }
      assert.deepEqual(calls, parents);
    }
  }
  console.log("上传和离线任务目录导航：10 组通过");
} finally {
  await server.close();
}
