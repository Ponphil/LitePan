import assert from "node:assert/strict";
import test from "node:test";

test("只接收同源宿主回复，并按编号匹配乱序返回的工具与确认请求", async () => {
  const origin = "https://litepan.test";
  const sent = [];
  const parent = { postMessage(message, target) {
    assert.equal(target, origin);
    sent.push(message);
  } };
  let receive;
  globalThis.window = { parent, location: { origin }, addEventListener: (_, fn) => { receive = fn; } };
  const { requestHostTool, hostConfirm, notifyHostReady, setHostPluginProxy } = await import("./bridge.ts");
  const tool = requestHostTool("manage", { action: "list" });
  const confirm = hostConfirm({ title: "清理", message: "继续？", confirmText: "清理", danger: true });
  notifyHostReady(240);
  const proxy = setHostPluginProxy(true);
  assert.deepEqual(sent[0], { type: "litepan:tool", tool: "manage", input: { action: "list" }, id: 1 });
  assert.equal(sent[1].type, "litepan:confirm");
  assert.deepEqual(sent[2], { type: "litepan:ready", height: 240 });
  assert.deepEqual(sent[3], { type: "litepan:set-plugin-proxy", enabled: true, id: 3 });
  const reply = { origin, source: parent, data: { type: "litepan:reply", id: sent[1].id, ok: true, data: false } };
  receive({ ...reply, source: {}, data: { ...reply.data, data: true } });
  receive({ ...reply, origin: "https://other.test", data: { ...reply.data, data: true } });
  receive(reply);
  assert.equal(await confirm, false);
  receive({ origin, source: parent, data: { type: "litepan:reply", id: sent[0].id, ok: false, error: "调用失败" } });
  await assert.rejects(tool, /调用失败/);
  receive({
    origin,
    source: parent,
    data: {
      type: "litepan:reply",
      id: sent[3].id,
      ok: true,
      data: { supported: true, use_global_proxy: true, global_proxy_ready: true },
    },
  });
  assert.equal((await proxy).use_global_proxy, true);
});
