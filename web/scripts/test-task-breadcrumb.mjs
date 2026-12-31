import assert from "node:assert/strict";
import { mock } from "node:test";
import { createServer } from "vite";
import { effectScope } from "vue";

const server = await createServer({ server: { middlewareMode: true, hmr: false, ws: false } });
try {
  const { filesApi } = await server.ssrLoadModule("/src/api/files.ts");
  const { buildUploadTaskBreadcrumb } = await server.ssrLoadModule("/src/composables/upload/uploadTaskFormatters.ts");
  const { useOfflineDownloads } = await server.ssrLoadModule("/src/composables/useOfflineDownloads.ts");
  const scope = effectScope();
  let opened;
  const offline = scope.run(() => useOfflineDownloads({ openDirectory: async (...args) => { opened = args; } }));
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

  const { useUploadTasks } = await server.ssrLoadModule("/src/composables/useUploadTasks.ts");
  const { uploadApi } = await server.ssrLoadModule("/src/api/upload.ts");
  const { offlineDownloadApi } = await server.ssrLoadModule("/src/api/offlineDownload.ts");
  const deps = { selectedAccountId: { value: 7 }, currentPath: { value: "" }, refreshOfflineTasks: offline.fetchTasks };
  const home = useUploadTasks(deps);
  const panel = useUploadTasks(deps);
  const fallback = useUploadTasks(deps);
  const list = mock.fn(async () => [{ task_id: "1", status: "running" }]);
  uploadApi.listTasks = offlineDownloadApi.listTasks = list;
  uploadApi.getRuntime = async () => ({ concurrency: 3 });
  const timers = new Set();
  for (const method of ["setTimeout", "setInterval"]) {
    mock.method(globalThis, method, (callback) => { timers.add(callback); return callback; });
  }
  for (const method of ["clearTimeout", "clearInterval"]) {
    mock.method(globalThis, method, (callback) => timers.delete(callback));
  }
  globalThis.window = globalThis;
  const sources = [];
  globalThis.EventSource = class extends EventTarget {
    constructor() { super(); sources.push(this); }
    close() { this.closed = true; }
  };
  await panel.openUploadTaskPanel();
  assert.equal(sources.length, 1);
  assert.equal(timers.size, 1, "离线任务正常轮询");
  sources[0].onerror();
  assert.ok(sources[0].closed);
  assert.equal(timers.size, 3, "断流后开始上传轮询并安排重连");

  // 首屏和任务面板分别发起请求，在响应处理前卸载。
  const previousOfflineTasks = offline.tasks.value;
  const pending = Promise.all([home.fetchUploadTasks(), panel.openUploadTaskPanel()]);
  scope.stop();
  home.cleanupUploadTasks();
  panel.cleanupUploadTasks();
  await pending;
  sources[0].onerror();
  assert.equal(home.displayUploadTasks.value.length, 0, "忽略首屏迟到的快照");
  assert.equal(offline.tasks.value, previousOfflineTasks, "忽略离线列表的迟到响应");
  assert.equal(sources.length, 1, "面板请求返回后不得恢复 SSE");
  assert.equal(timers.size, 0, "清理后不得恢复轮询或重连");
  delete globalThis.EventSource;
  const calls = list.mock.callCount();
  home.afterLocalUploadCreated();
  await panel.openUploadTaskPanel();
  assert.equal(list.mock.callCount(), calls, "卸载后迟到的调用不得发出任务请求");
  assert.equal(timers.size, 0, "无 SSE 时也不得重新轮询");
  await fallback.fetchUploadTasks();
  assert.equal(timers.size, 1, "新页面仍可降级到轮询");
  fallback.cleanupUploadTasks();
  assert.equal(timers.size, 0);
  console.log("上传和离线任务卸载：首屏、面板、重连与降级轮询通过");
} finally {
  mock.restoreAll();
  delete globalThis.window;
  delete globalThis.EventSource;
  await server.close();
}
