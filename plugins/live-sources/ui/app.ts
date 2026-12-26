export {};
type Summary = { name: string; count: number; groups: number; sample: string[]; skipped: number; updated?: string };
type ManualChannel = { name: string; group: string };
type ListData = { subscriptions: Summary[]; manual_channels: ManualChannel[] };
type Reply = { ok: boolean; summary?: string; data?: unknown };
const hostWindow = window.parent;
const originURL = location.origin;
const field = (id: string) => document.getElementById(id) as HTMLInputElement;
const saveButton = document.querySelector<HTMLButtonElement>("#save")!;
const main = document.querySelector("main")!;
const waiters = new Map<number, { resolve: (x: unknown) => void; reject: (e: Error) => void }>();
let seq = 0, working = false;

(() => {
  const queryTheme = new URLSearchParams(location.search).get("theme");
  document.documentElement.dataset.theme = queryTheme === "dark" || queryTheme === "light"
    ? queryTheme
    : (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
  try {
    if (window.parent !== window) {
      const parentRoot = window.parent.document.documentElement;
      const syncTheme = () => {
        const theme = parentRoot.dataset.theme;
        if (theme === "dark" || theme === "light") document.documentElement.dataset.theme = theme;
      };
      syncTheme();
      new MutationObserver(syncTheme).observe(parentRoot, {attributes: true, attributeFilter: ["data-theme"]});
    }
  } catch { /* cross-origin embed: keep query/system theme */ }
})();

function post(type: string, fields: Record<string, unknown> = {}) {
  hostWindow.postMessage({type, ...fields}, originURL);
}
function request<T>(type: string, fields: Record<string, unknown> = {}): Promise<T> {
  if (hostWindow === window) return Promise.reject(new Error("请在 LitePan 增强工具中打开"));
  const id = ++seq;
  return new Promise((resolve, reject) => {
    waiters.set(id, {resolve: value => resolve(value as T), reject});
    post(type, {...fields, id});
  });
}
window.addEventListener("message", e => {
  if (e.origin !== originURL || e.source !== hostWindow || e.data?.type !== "litepan:reply") return;
  const waiter = waiters.get(e.data.id);
  if (!waiter) return;
  waiters.delete(e.data.id);
  if (e.data.ok) waiter.resolve(e.data.data);
  else waiter.reject(new Error(e.data.error || "宿主请求失败"));
});
async function manage<T>(action: string, extra: Record<string,string> = {}): Promise<T> {
  const r = await request<Reply>("litepan:tool", {tool:"manage",input:{action,...extra}});
  if (!r.ok) throw new Error(r.summary || "订阅操作失败");
  return r.data as T;
}
function status(text: string, error = false, target = "status") {
  const el = document.getElementById(target);
  if (!el) return;
  el.textContent = text;
  el.classList.toggle("error", error);
}
async function run(fn: () => Promise<void>, statusID = "status") {
  if (working) return;
  working = true;
  const toggle = (value: boolean) => main.querySelectorAll<HTMLInputElement | HTMLButtonElement>("button,input").forEach(el => el.disabled = value);
  toggle(true);
  try { await fn(); } catch(e) { status(e instanceof Error ? e.message : "操作失败", true, statusID); }
  finally { working = false; toggle(false); }
}
function setText(id: string, text: string) {
  const el = document.getElementById(id);
  if (el) el.textContent = text;
}
function pad2(value: number) { return String(value).padStart(2, "0"); }
function formatUpdated(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 2000) return "";
  const hm = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
  const now = new Date();
  if (date.getFullYear() === now.getFullYear() && date.getMonth() === now.getMonth() && date.getDate() === now.getDate()) {
    return `今天 ${hm} 更新`;
  }
  return `${date.getMonth() + 1}月${date.getDate()}日 ${hm} 更新`;
}
function emptyState(text: string) {
  const p = document.createElement("p");
  p.className = "empty";
  p.textContent = text;
  return p;
}
function switchTab(tab: "subscriptions" | "manual") {
  document.getElementById("panel-subscriptions")!.hidden = tab !== "subscriptions";
  document.getElementById("panel-manual")!.hidden = tab !== "manual";
  const subscriptions = document.getElementById("tab-subscriptions")!;
  const manual = document.getElementById("tab-manual")!;
  subscriptions.classList.toggle("is-on", tab === "subscriptions");
  manual.classList.toggle("is-on", tab === "manual");
  subscriptions.setAttribute("aria-pressed", String(tab === "subscriptions"));
  manual.setAttribute("aria-pressed", String(tab === "manual"));
}
function render(data: ListData) {
  const list = data.subscriptions;
  const el = field("sources");
  el.replaceChildren();
  if (!list.length) el.append(emptyState("暂无订阅。添加后，可在「虚拟媒体源 → 电视直播」中查看。"));
  for (const s of list) {
    const row = document.createElement("div"); row.className = "source-row";
    const badge = document.createElement("span"); badge.className = "source-badge"; badge.textContent = "订阅";
    const text = document.createElement("div"); text.className = "source-main";
    const title = document.createElement("div"); title.className = "source-title"; title.textContent = s.name;
    text.append(title);
    const meta = document.createElement("div"); meta.className = "source-sub";
    meta.textContent = `${s.groups} 个分组 · ${s.count} 个频道` + (s.skipped ? ` · 跳过 ${s.skipped} 条` : "") + (s.updated ? ` · ${formatUpdated(s.updated)}` : "");
    text.append(meta);
    if (s.sample.length) {
      const sample = document.createElement("div"); sample.className = "source-sub";
      sample.textContent = `例如：${s.sample.join("、")}`;
      text.append(sample);
    }
    row.append(badge, text);
    const actions = document.createElement("div"); actions.className = "source-actions";
    for (const [action,label] of [["refresh","刷新"],["remove","移除"]]) {
      const button = document.createElement("button"); button.type = "button"; button.className = action === "remove" ? "link danger" : "link"; button.textContent = label;
      button.onclick = () => void run(async () => {
        if (action === "remove" && !await request<boolean>("litepan:confirm", {options:{title:"移除直播订阅",message:`移除「${s.name}」及它的频道目录？`,danger:true,confirmText:"移除"}})) return;
        status(`${label}中…`);
        render(await manage<ListData>(action,{name:s.name}));
        status(action === "remove" ? "订阅已移除" : "频道表已更新");
      });
      actions.append(button);
    }
    row.append(actions);
    el.append(row);
  }
  const manualEl = document.getElementById("manual")!;
  manualEl.replaceChildren();
  if (!data.manual_channels.length) manualEl.append(emptyState("暂无手动频道。"));
  for (const channel of data.manual_channels) {
    const row = document.createElement("div"); row.className = "manual-row";
    const badge = document.createElement("span"); badge.className = "source-badge"; badge.textContent = "频道";
    const text = document.createElement("div"); text.className = "source-main";
    const title = document.createElement("div"); title.className = "source-title"; title.textContent = channel.name;
    const meta = document.createElement("div"); meta.className = "source-sub"; meta.textContent = channel.group;
    text.append(title, meta);
    const button = document.createElement("button"); button.type = "button"; button.className = "link danger"; button.textContent = "移除";
    button.onclick = () => void run(async () => {
      if (!await request<boolean>("litepan:confirm", {options:{title:"移除手动频道",message:`移除「${channel.group} / ${channel.name}」？`,danger:true,confirmText:"移除"}})) return;
      render(await manage<ListData>("remove-channel", {group: channel.group, name: channel.name}));
      status("手动频道已移除", false, "channel-status");
    }, "channel-status");
    row.append(badge, text, button);
    manualEl.append(row);
  }
  setText("subscription-count", String(list.length));
  setText("manual-count", String(data.manual_channels.length));
  setText("subscription-summary", `${list.length} 个订阅 · ${list.reduce((total, s) => total + s.count, 0)} 个频道`);
  setText("manual-summary", `${data.manual_channels.length} 个频道`);
}
function inputs() {
  const name = field("name").value.trim(), url = field("url").value.trim();
  if (!name || !url) throw new Error("请填写订阅名称和 M3U / 频道列表 JSON 地址");
  return {name,url};
}
document.getElementById("tab-subscriptions")!.addEventListener("click", () => switchTab("subscriptions"));
document.getElementById("tab-manual")!.addEventListener("click", () => switchTab("manual"));
document.getElementById("focus-subscription")!.addEventListener("click", () => {
  switchTab("subscriptions");
  field("name").focus();
});
main.addEventListener("input", () => { saveButton.hidden = true; status(""); status("", false, "channel-status"); });
field("preview").onclick = () => void run(async () => {
  saveButton.hidden = true;
  const data = inputs();
  status("正在读取频道表…");
  const preview = await manage<Summary>("preview",data);
  status(`${preview.groups} 个分组 · ${preview.count} 个频道${preview.skipped ? ` · 跳过 ${preview.skipped} 条` : ""}。例如：${preview.sample.join("、")}`);
  saveButton.hidden = false;
});
saveButton.onclick = () => void run(async () => {
  const data = await manage<ListData>("add",inputs());
  render(data); field("name").value = ""; field("url").value = ""; saveButton.hidden = true;
  status("已保存，可前往虚拟媒体源播放。");
});
document.getElementById("add-channel")!.onclick = () => void run(async () => {
  const name = field("channel-name").value.trim();
  const group = field("channel-group").value.trim();
  const url = field("channel-url").value.trim();
  if (!name || !url) throw new Error("请填写频道名称和播放地址");
  render(await manage<ListData>("add-channel", {name, group, url}));
  field("channel-name").value = ""; field("channel-group").value = ""; field("channel-url").value = "";
  status("频道已添加，可前往虚拟媒体源播放。", false, "channel-status");
}, "channel-status");
const height = () => Math.ceil(main.getBoundingClientRect().height);
new ResizeObserver(() => post("litepan:resize",{height:height()})).observe(main);
post("litepan:ready",{height:height()});
void run(async () => render(await manage<ListData>("list")));
void request<{virtual_media:{active_accounts:number}}>("litepan:context").then(x => {
  if (x.virtual_media.active_accounts) return;
  const el = field("account"); el.hidden = false; el.textContent = "请在存储管理中添加或启用一个「虚拟媒体源」账号。";
}).catch(() => {});
