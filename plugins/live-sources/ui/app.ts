import {
  hostConfirm,
  hostToast,
  notifyHostHeight,
  notifyHostReady,
  requestHostContext,
  requestHostTool,
  setHostPluginProxy,
  type HostPluginProxy,
} from "../../internal/bridge";

type Summary = { name: string; count: number; groups: number; sample: string[]; skipped: number; updated?: string };
type ManualChannel = { name: string; group: string };
type ListData = { subscriptions: Summary[]; manual_channels: ManualChannel[] };
type Tab = "subscriptions" | "manual";

const field = (id: string) => document.getElementById(id) as HTMLInputElement;
const app = document.querySelector<HTMLElement>("#console")!;
const saveButton = document.querySelector<HTMLButtonElement>("#save")!;
const previewButton = document.querySelector<HTMLButtonElement>("#preview")!;
const previewBox = document.querySelector<HTMLElement>("#preview-box")!;
const previewMeta = document.querySelector<HTMLElement>("#preview-meta")!;
const previewText = document.querySelector<HTMLElement>("#preview-text")!;
const settingsMenu = document.querySelector<HTMLElement>("#settings-menu")!;
const settingsMenuToggle = document.querySelector<HTMLButtonElement>("#settings-menu-toggle")!;
const settingsMenuPanel = document.querySelector<HTMLElement>("#settings-menu-panel")!;
const settingsMenuHint = document.querySelector<HTMLElement>("#settings-menu-hint")!;
const globalProxySwitch = document.querySelector<HTMLButtonElement>("#global-proxy-switch")!;
let working = false;
let proxyState: HostPluginProxy | null = null;
let proxyUpdating = false;
let currentTab: Tab = "subscriptions";
let currentList: ListData | null = null;

const SUBSCRIPTION_GLYPH = `<svg viewBox="0 0 16 16" fill="none"><rect x="2.3" y="3.4" width="11.4" height="8.4" rx="1.3" stroke="currentColor" stroke-width="1.35"/><path d="m6.7 5.9 2.9 1.9-2.9 1.9z" fill="currentColor"/><path d="M5.8 13.3h4.4" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/></svg>`;

(() => {
  const params = new URLSearchParams(location.search);
  const queryTheme = params.get("theme");
  document.documentElement.dataset.theme = queryTheme === "dark" || queryTheme === "light"
    ? queryTheme
    : (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
  document.documentElement.dataset.skin = params.get("skin") === "brutal" ? "brutal" : "default";
  try {
    if (window.parent !== window) {
      const parentRoot = window.parent.document.documentElement;
      const syncTheme = () => {
        const theme = parentRoot.dataset.theme;
        if (theme === "dark" || theme === "light") document.documentElement.dataset.theme = theme;
      };
      const syncSkin = () => {
        document.documentElement.dataset.skin = parentRoot.dataset.skin === "brutal" ? "brutal" : "default";
      };
      syncTheme();
      syncSkin();
      new MutationObserver(syncTheme).observe(parentRoot, {attributes: true, attributeFilter: ["data-theme"]});
      new MutationObserver(syncSkin).observe(parentRoot, {attributes: true, attributeFilter: ["data-skin"]});
    }
  } catch { /* cross-origin embed: keep query/system theme */ }
})();

async function manage<T>(action: string, extra: Record<string,string> = {}): Promise<T> {
  const r = await requestHostTool<T>("manage", {action,...extra});
  if (!r.ok) throw new Error(r.summary || "订阅操作失败");
  return r.data as T;
}
function status(text: string, error = false, target = "status") {
  const el = document.getElementById(target);
  if (!el) return;
  el.textContent = text;
  el.classList.toggle("is-error", error);
}
async function run(fn: () => Promise<void>, statusID = "status") {
  if (working) return;
  working = true;
  const toggle = (value: boolean) => {
    app.querySelectorAll<HTMLInputElement | HTMLButtonElement>("button,input").forEach((el) => {
      if (el.closest("#settings-menu")) return;
      el.disabled = value;
    });
  };
  toggle(true);
  try { await fn(); } catch(e) { status(e instanceof Error ? e.message : "操作失败", true, statusID); }
  finally { working = false; toggle(false); }
}
function renderProxyControl() {
  if (!proxyState?.supported) {
    settingsMenu.hidden = true;
    setProxyMenu(false);
    return;
  }
  settingsMenu.hidden = false;
  const ready = proxyState.global_proxy_ready;
  settingsMenuHint.textContent = ready ? "由系统设置统一配置" : "请先在系统设置开启全局代理";
  globalProxySwitch.setAttribute("aria-checked", String(proxyState.use_global_proxy));
  globalProxySwitch.disabled = !ready || proxyUpdating;
}
function setProxyMenu(open: boolean) {
  settingsMenuPanel.hidden = !open;
  settingsMenuToggle.setAttribute("aria-expanded", String(open));
}
async function toggleGlobalProxy() {
  const current = proxyState;
  if (!current?.global_proxy_ready || proxyUpdating) return;
  proxyUpdating = true;
  renderProxyControl();
  try {
    const next = await setHostPluginProxy(!current.use_global_proxy);
    if (next.supported) proxyState = next;
  } catch (error) {
    hostToast("error", error instanceof Error ? error.message : "修改全局代理失败");
  } finally {
    proxyUpdating = false;
    renderProxyControl();
  }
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
  p.className = "empty-state";
  p.textContent = text;
  return p;
}
function subscriptionChannels(list: Summary[]) {
  return list.reduce((total, item) => total + item.count, 0);
}
function updateHead() {
  const subscriptions = currentTab === "subscriptions";
  setText("head-eyebrow", subscriptions ? "SUBSCRIPTIONS" : "MANUAL CHANNELS");
  setText("head-title", subscriptions ? "我的订阅" : "手动频道");
  setText("head-copy", subscriptions
    ? "订阅随源刷新，只更新流地址，原虚拟路径仍可播放。"
    : "手动频道固定放在「手动频道」目录下，不依赖订阅刷新。");
  if (!currentList) return;
  const present = subscriptions ? currentList.subscriptions.length > 0 : currentList.manual_channels.length > 0;
  setText("head-status-text", subscriptions
    ? `${currentList.subscriptions.length} 个订阅 · ${subscriptionChannels(currentList.subscriptions)} 个频道`
    : `${currentList.manual_channels.length} 个频道`);
  const statusEl = document.getElementById("head-status")!;
  statusEl.classList.toggle("is-ok", present);
  statusEl.classList.toggle("is-idle", !present);
}
function switchTab(tab: Tab) {
  currentTab = tab;
  document.getElementById("panel-subscriptions")!.hidden = tab !== "subscriptions";
  document.getElementById("panel-manual")!.hidden = tab !== "manual";
  const subscriptions = document.getElementById("tab-subscriptions")!;
  const manual = document.getElementById("tab-manual")!;
  subscriptions.classList.toggle("is-on", tab === "subscriptions");
  manual.classList.toggle("is-on", tab === "manual");
  if (tab === "subscriptions") {
    subscriptions.setAttribute("aria-current", "page");
    manual.removeAttribute("aria-current");
  } else {
    manual.setAttribute("aria-current", "page");
    subscriptions.removeAttribute("aria-current");
  }
  updateHead();
}
function setPreviewVisible(visible: boolean) {
  previewBox.hidden = !visible;
  saveButton.hidden = !visible;
  saveButton.classList.toggle("primary", visible);
  saveButton.classList.toggle("secondary", !visible);
  previewButton.classList.toggle("primary", !visible);
  previewButton.classList.toggle("secondary", visible);
}
function render(data: ListData) {
  currentList = data;
  const list = data.subscriptions;
  const el = field("sources");
  el.replaceChildren();
  if (!list.length) el.append(emptyState("暂无订阅。添加后，可在「虚拟媒体源 → 电视直播」中查看。"));
  for (const s of list) {
    const row = document.createElement("div"); row.className = "entry-row";
    const badge = document.createElement("span"); badge.className = "entry-glyph"; badge.setAttribute("aria-hidden", "true"); badge.innerHTML = SUBSCRIPTION_GLYPH;
    const text = document.createElement("div"); text.className = "entry-main";
    const title = document.createElement("div"); title.className = "entry-title"; title.textContent = s.name;
    text.append(title);
    const meta = document.createElement("div"); meta.className = "entry-meta";
    meta.textContent = `${s.groups} 个分组 · ${s.count} 个频道` + (s.skipped ? ` · 跳过 ${s.skipped} 条` : "");
    text.append(meta);
    if (s.sample.length) {
      const sample = document.createElement("div"); sample.className = "entry-sample";
      sample.textContent = `例如：${s.sample.join("、")}`;
      text.append(sample);
    }
    row.append(badge, text);
    const side = document.createElement("div"); side.className = "entry-side";
    const updated = formatUpdated(s.updated);
    if (updated) {
      const time = document.createElement("span"); time.className = "entry-time"; time.textContent = updated;
      side.append(time);
    }
    const actions = document.createElement("div"); actions.className = "entry-actions";
    for (const [action,label] of [["refresh","刷新"],["remove","移除"]]) {
      const button = document.createElement("button"); button.type = "button"; button.className = action === "remove" ? "text-btn danger" : "text-btn"; button.textContent = label;
      button.onclick = () => void run(async () => {
        if (action === "remove" && !await hostConfirm({title:"移除直播订阅",message:`移除「${s.name}」及它的频道目录？`,danger:true,confirmText:"移除"})) return;
        status(`${label}中…`);
        render(await manage<ListData>(action,{name:s.name}));
        status(action === "remove" ? "订阅已移除" : "频道表已更新");
      });
      actions.append(button);
    }
    side.append(actions);
    row.append(side);
    el.append(row);
  }
  const manualEl = document.getElementById("manual")!;
  manualEl.replaceChildren();
  if (!data.manual_channels.length) manualEl.append(emptyState("暂无手动频道。"));
  for (const channel of data.manual_channels) {
    const row = document.createElement("div"); row.className = "entry-row";
    const badge = document.createElement("span"); badge.className = "entry-glyph entry-glyph--channel"; badge.setAttribute("aria-hidden", "true"); badge.textContent = "CH";
    const text = document.createElement("div"); text.className = "entry-main";
    const title = document.createElement("div"); title.className = "entry-title"; title.textContent = channel.name;
    const meta = document.createElement("div"); meta.className = "entry-meta"; meta.textContent = channel.group || "未分组";
    text.append(title, meta);
    const side = document.createElement("div"); side.className = "entry-side";
    const actions = document.createElement("div"); actions.className = "entry-actions";
    const button = document.createElement("button"); button.type = "button"; button.className = "text-btn danger"; button.textContent = "移除";
    button.onclick = () => void run(async () => {
      if (!await hostConfirm({title:"移除手动频道",message:`移除「${channel.group} / ${channel.name}」？`,danger:true,confirmText:"移除"})) return;
      render(await manage<ListData>("remove-channel", {group: channel.group, name: channel.name}));
      status("手动频道已移除", false, "channel-status");
    }, "channel-status");
    actions.append(button);
    side.append(actions);
    row.append(badge, text, side);
    manualEl.append(row);
  }
  setText("subscription-count", `${list.length} 个`);
  setText("manual-count", `${data.manual_channels.length} 个`);
  setText("subscription-summary", `${list.length} 个订阅 · ${subscriptionChannels(list)} 个频道`);
  setText("manual-summary", `${data.manual_channels.length} 个频道`);
  setText("rail-channels", String(subscriptionChannels(list) + data.manual_channels.length));
  setText("rail-subscriptions", `${list.length} 个`);
  updateHead();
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
for (const id of ["name", "url"]) field(id).addEventListener("input", () => {
  setPreviewVisible(false);
  status("");
});
for (const id of ["channel-name", "channel-group", "channel-url"]) field(id).addEventListener("input", () => {
  status("", false, "channel-status");
});
settingsMenuToggle.addEventListener("click", () => setProxyMenu(settingsMenuPanel.hidden !== false));
globalProxySwitch.addEventListener("click", () => void toggleGlobalProxy());
document.addEventListener("pointerdown", (event) => {
  if (settingsMenuPanel.hidden) return;
  const target = event.target;
  if (target instanceof Node && !settingsMenu.contains(target)) setProxyMenu(false);
}, true);
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape" || settingsMenuPanel.hidden) return;
  setProxyMenu(false);
  settingsMenuToggle.focus();
});
previewButton.onclick = () => void run(async () => {
  setPreviewVisible(false);
  const data = inputs();
  status("正在读取频道表…");
  const preview = await manage<Summary>("preview",data);
  const sample = preview.sample || [];
  previewMeta.textContent = `${preview.groups} 个分组 · ${preview.count} 个频道${preview.skipped ? ` · 跳过 ${preview.skipped} 条` : ""}`;
  previewText.textContent = sample.length ? `例如：${sample.join("、")}。保存后可前往虚拟媒体源播放。` : "保存后可前往虚拟媒体源播放。";
  setPreviewVisible(true);
  status("预览已生成，核对后保存。");
});
saveButton.onclick = () => void run(async () => {
  const data = await manage<ListData>("add",inputs());
  render(data); field("name").value = ""; field("url").value = ""; setPreviewVisible(false);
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
const height = () => Math.ceil(app.getBoundingClientRect().height);
let readySent = false;
new ResizeObserver(() => {
  if (readySent) notifyHostHeight(height());
}).observe(app);
void (async () => {
  await Promise.all([
    run(async () => render(await manage<ListData>("list"))),
    requestHostContext().then(x => {
      const context = x.virtual_media;
      if (context && !context.active_accounts) {
        const el = field("account"); el.hidden = false; el.textContent = "请在存储管理中添加或启用一个「虚拟媒体源」账号。";
      }
      if (x.plugin_proxy?.supported) {
        proxyState = x.plugin_proxy;
        renderProxyControl();
      }
    }).catch(() => {}),
  ]);
  if (!currentList) {
    for (const id of ["head-status-text", "subscription-summary", "manual-summary"]) setText(id, "读取失败");
    for (const id of ["sources", "manual"]) field(id).replaceChildren(emptyState("读取失败，请重新打开插件。"));
  }
  requestAnimationFrame(() => {
    readySent = true;
    const h = height();
    notifyHostHeight(h);
    notifyHostReady(h);
  });
})();
