<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import type { FileActionSelection } from "@/api/plugins";
import {
  hostToast, notifyHostHeight, notifyHostReady, requestHostAPI, requestHostClose,
  requestHostContext, requestHostTool, setHostBusy,
} from "../../../internal/bridge";

type Config = { rpc: string; secret: string; base_url: string; dir: string };
type Files = FileActionSelection["files"];
type ManageOp = "test" | "save";
type ConnectionTone = "ok" | "error" | "idle";

const selection = ref<FileActionSelection>();
const config = ref<Config>({ rpc: "", secret: "", base_url: "", dir: "" });
const settings = ref(true);
const busy = ref(true);
const pushing = ref(false);
const stopped = ref(false);
const done = ref(false);
const message = ref("");
const error = ref("");
const manageOp = ref<ManageOp | null>(null);
const connectionLabel = ref("等待配置");
const connectionTone = ref<ConnectionTone>("idle");
const content = ref<HTMLElement>();
const observer = new ResizeObserver(() => notifyHostHeight(content.value!.offsetHeight));
onUnmounted(() => observer.disconnect());

const configLead = computed(() => {
  if (!selection.value) return "填写 RPC 地址和可被 Aria2 访问的 LitePan 地址。保存目录按 Aria2 所在路径填写，留空时仅单文件使用下载器默认目录。";
  return config.value.rpc.trim()
    ? "修改 Aria2 配置。保存后会继续当前选择。"
    : "首次推送，请先配置 Aria2。保存后会继续当前选择。";
});
const itemCount = computed(() => selection.value?.files.length ?? 0);
const testLabel = computed(() => manageOp.value === "test" ? "测试中…" : "测试连接");
const saveLabel = computed(() => manageOp.value === "save"
  ? "保存中…"
  : selection.value ? "保存并继续" : "保存配置");
const progressVisible = computed(() => pushing.value || done.value || Boolean(message.value));
const progressLabel = computed(() => message.value || (error.value ? "推送未完成" : ""));
const progressRight = computed(() => {
  if (pushing.value) return "PUSHING";
  if (error.value) return "FAILED";
  if (stopped.value) return "STOPPED";
  return done.value ? "FINISHED" : "24H LINK";
});
const progressClass = computed(() => ({
  "is-running": pushing.value,
  "is-done": !pushing.value && done.value && !stopped.value && !error.value,
  "is-stopped": !pushing.value && !error.value && stopped.value,
  "is-error": !pushing.value && Boolean(error.value),
}));

function describe(e: unknown) {
  return e instanceof Error ? e.message : "操作失败";
}

function setConnection(label: string, tone: ConnectionTone) {
  connectionLabel.value = label;
  connectionTone.value = tone;
}

function markEdited() {
  if (busy.value) return;
  error.value = "";
  setConnection(config.value.rpc.trim() ? "未保存的修改" : "等待配置", "idle");
}

function itemKind(item: Files[number]) {
  if (item.is_dir) return "DIR";
  const dot = item.name.lastIndexOf(".");
  return dot > 0 && dot < item.name.length - 1 ? item.name.slice(dot + 1).toUpperCase() : "FILE";
}

onMounted(async () => {
  try {
    const context = await requestHostContext() as { selection?: FileActionSelection };
    selection.value = context.selection;
    const { data } = await requestHostTool<Config>("manage", { op: "get" });
    if (data) config.value = data;
    config.value.base_url ||= location.origin;
    settings.value = !selection.value || !config.value.rpc;
    if (config.value.rpc.trim()) setConnection("RPC 已配置", "ok");
  } catch (e) {
    error.value = describe(e);
    setConnection("读取失败", "error");
  }
  busy.value = false;
  await nextTick();
  notifyHostReady(content.value!.offsetHeight);
  observer.observe(content.value!);
});

async function manage(op: ManageOp) {
  if (busy.value) return;
  busy.value = true;
  manageOp.value = op;
  message.value = "";
  error.value = "";
  setConnection(op === "test" ? "正在测试" : "正在保存", "idle");
  try {
    const { data } = await requestHostTool<Config>("manage", { op, ...config.value });
    if (op === "test") {
      setConnection("RPC 连接正常", "ok");
      hostToast("success", "Aria2 RPC 连接正常");
    } else {
      if (data) config.value = data;
      setConnection("配置已保存", "ok");
      hostToast("success", selection.value ? "配置已保存，可以继续推送" : "Aria2 配置已保存");
      if (selection.value) settings.value = false;
    }
  } catch (e) {
    const text = describe(e);
    error.value = text;
    setConnection(op === "test" ? "连接异常" : "保存失败", "error");
    hostToast("error", text);
  } finally {
    busy.value = false;
    manageOp.value = null;
  }
}

async function push() {
  if (!selection.value) return;
  const { files, account_id } = selection.value;
  let dir = config.value.dir.trim();
  const visited = new Set<string>();
  let count = 0;
  let current = "";
  async function send(items: Files, folders: string[]) {
    for (const item of items) {
      if (stopped.value) return;
      current = item.name;
      message.value = "已提交 " + count + " 个文件，正在处理 " + current;
      if (item.is_dir) {
        if (visited.has(item.id)) continue;
        visited.add(item.id);
        const query = new URLSearchParams({ account_id: String(account_id), parent_id: item.id });
        const sub = await requestHostAPI<{ items: Files }>("/api/open/v1/files/list?" + query);
        await send(sub.items, [...folders, item.name]);
      } else {
        const { path, name } = await requestHostAPI<{ path: string; name: string }>(
          "/api/open/v1/files/download-links", "POST", { account_id, file_id: item.id },
        );
        if (stopped.value) return;
        await requestHostTool("push", { path, name, folders, dir });
        count++;
      }
    }
  }

  busy.value = true;
  pushing.value = true;
  stopped.value = false;
  done.value = false;
  error.value = "";
  message.value = "正在连接 Aria2…";
  setHostBusy(true);
  try {
    if (!dir && files.some((item) => item.is_dir)) throw new Error("推送文件夹需要先填写固定的默认保存目录");
    await send(files, []);
    message.value = (stopped.value ? "已停止，" : "") + (count || stopped.value
      ? "已向 Aria2 提交 " + count + " 个文件" : "所选目录中没有文件");
    done.value = true;
    hostToast(count > 0 && !stopped.value ? "success" : "info", message.value);
  } catch (e) {
    message.value = count ? "已向 Aria2 提交 " + count + " 个文件，后续已停止" : "";
    error.value = (current ? current + " · " : "") + describe(e);
    done.value = count > 0;
    hostToast("error", error.value);
  } finally {
    busy.value = false;
    pushing.value = false;
    setHostBusy(false);
  }
}
</script>

<template>
  <main ref="content" class="a2-page" aria-label="Aria2 推送下载">
    <aside class="a2-rail">
      <div class="a2-brand">
        <span class="a2-brand-mark" aria-hidden="true">
          <svg viewBox="0 0 16 16" fill="none"><path d="M8 2.5v8.3m0 0L5 7.8m3 3 3-3M3.5 13h9" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </span>
        <span class="a2-brand-text"><strong>ARIA2</strong><span>下载投递</span></span>
      </div>
      <div class="a2-rail-copy">
        <span class="a2-eyebrow">Remote download engine</span>
        <h1>下载，<br>交给引擎。</h1>
        <p>连接一次，文件列表里的右键菜单就能把文件或整个目录交给 Aria2。</p>
      </div>
      <div class="a2-metrics" aria-label="下载特性">
        <div class="a2-metric"><strong>24 h</strong><span>下载链接</span></div>
        <div class="a2-metric"><strong>原目录</strong><span>结构保留</span></div>
      </div>
    </aside>

    <section class="a2-main">
      <section v-if="settings" class="a2-view" aria-label="配置 Aria2">
        <header class="a2-head">
          <span class="a2-eyebrow">Connection setup</span>
          <div class="a2-title-row">
            <h2>连接这台 Aria2。</h2>
            <span class="a2-conn" :class="`is-${connectionTone}`" aria-live="polite">
              <span class="a2-dot" aria-hidden="true"></span>{{ connectionLabel }}
            </span>
          </div>
          <p>{{ configLead }}</p>
        </header>

        <div class="a2-form">
          <section class="a2-form-group">
            <div class="a2-form-title">
              <svg viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M5.2 5.6a3.4 3.4 0 0 1 5.6 0M6.5 7.3a1.7 1.7 0 0 1 3 0M8 9.2v3.1" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/></svg>
              Aria2 引擎
            </div>
            <div class="a2-grid">
              <div class="a2-field">
                <label for="a2-rpc">Aria2 RPC 地址</label>
                <input id="a2-rpc" v-model="config.rpc" class="is-mono" type="text" spellcheck="false" autocomplete="off" placeholder="http://192.168.1.10:6800/jsonrpc" :disabled="busy" @input="markEdited">
              </div>
              <div class="a2-field">
                <label for="a2-secret">RPC 密钥</label>
                <input id="a2-secret" v-model="config.secret" type="password" autocomplete="new-password" placeholder="未设置可留空" :disabled="busy" @input="markEdited">
              </div>
            </div>
          </section>

          <section class="a2-form-group">
            <div class="a2-form-title">
              <svg viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M2.7 5.1 8 2.5l5.3 2.6v5.8L8 13.5l-5.3-2.6zM2.7 5.1 8 7.7l5.3-2.6M8 7.7v5.8" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/></svg>
              LitePan 交付
            </div>
            <div class="a2-grid">
              <div class="a2-field">
                <label for="a2-base">LitePan 地址</label>
                <input id="a2-base" v-model="config.base_url" class="is-mono" type="text" spellcheck="false" autocomplete="off" placeholder="http://192.168.1.10:5211" :disabled="busy" @input="markEdited">
              </div>
              <div class="a2-field">
                <label for="a2-dir">默认保存目录</label>
                <input id="a2-dir" v-model="config.dir" class="is-mono" type="text" spellcheck="false" autocomplete="off" placeholder="留空时单文件使用 Aria2 默认目录" :disabled="busy" @input="markEdited">
              </div>
            </div>
            <p class="a2-hint">LitePan 地址必须能从 Aria2 所在设备或容器访问；保存目录按 Aria2 所在路径填写，文件夹推送前必须填写。</p>
          </section>

          <p v-if="error" class="a2-alert" role="alert">{{ error }}</p>
        </div>

        <footer class="a2-foot">
          <div class="a2-actions">
            <button type="button" class="a2-btn secondary" :disabled="busy" @click="manage('test')">{{ testLabel }}</button>
            <button type="button" class="a2-btn primary" :disabled="busy" @click="manage('save')">{{ saveLabel }}</button>
          </div>
        </footer>
      </section>

      <section v-else class="a2-view" aria-label="确认推送到 Aria2">
        <header class="a2-head a2-push-head">
          <span class="a2-eyebrow">Delivery ready</span>
          <div class="a2-title-row">
            <h2>确认这次投递。</h2>
            <span class="a2-conn" :class="`is-${connectionTone}`" aria-live="polite">
              <span class="a2-dot" aria-hidden="true"></span>{{ connectionLabel }}
            </span>
          </div>
          <p>已选内容将按原目录结构交给 Aria2。下载进度和队列请在 Aria2 查看。</p>
        </header>

        <div class="a2-push-body">
          <section class="a2-deliver" aria-label="已选择的文件">
            <div class="a2-deliver-head">
              <strong>已选择的项目</strong>
              <span>{{ itemCount }} 项</span>
            </div>
            <div class="a2-deliver-list">
              <div v-for="item in selection?.files ?? []" :key="item.id" class="a2-file">
                <span class="a2-file-glyph" aria-hidden="true">
                  <svg v-if="item.is_dir" viewBox="0 0 16 16" fill="none"><path d="M2.5 4.5h4l1.2 1.4h5.8v6.6h-11z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/></svg>
                  <svg v-else viewBox="0 0 16 16" fill="none"><path d="M4 2.5h5l3 3v8H4z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/><path d="M9 2.5v3h3" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/></svg>
                </span>
                <span class="a2-file-name" :title="item.name">{{ item.name }}</span>
                <span class="a2-file-kind">{{ itemKind(item) }}</span>
              </div>
            </div>
          </section>

          <div class="a2-push-dir">
            <label for="a2-push-dir">本次保存目录</label>
            <input id="a2-push-dir" v-model="config.dir" class="is-mono" type="text" spellcheck="false" autocomplete="off" placeholder="留空时单文件使用 Aria2 默认目录" :disabled="busy || done">
          </div>
          <p class="a2-push-note">文件夹推送需填写保存目录，未填写时仅单文件使用 Aria2 默认目录。下载链接 24 小时有效。</p>

          <div v-if="progressVisible" class="a2-progress" :class="progressClass" role="status" aria-live="polite">
            <div class="a2-progress-head">
              <span>{{ progressLabel }}</span>
              <span>{{ progressRight }}</span>
            </div>
            <div class="a2-progress-track"><div class="a2-progress-bar"></div></div>
          </div>
          <p v-if="error" class="a2-alert" role="alert">{{ error }}</p>
        </div>

        <div class="a2-push-actions">
          <button v-if="!busy && !done" type="button" class="a2-btn ghost" @click="settings = true">修改配置</button>
          <button v-if="done" type="button" class="a2-btn primary" @click="requestHostClose">完成</button>
          <button v-else-if="busy" type="button" class="a2-btn secondary" :disabled="stopped" @click="stopped = true">{{ stopped ? "正在停止…" : "停止推送" }}</button>
          <button v-else type="button" class="a2-btn primary" @click="push">确认推送</button>
        </div>
      </section>
    </section>
  </main>
</template>

<style>
html, body, #app { height: auto; min-height: 0; }
body { margin: 0; overflow: hidden; background: var(--surface); color: var(--text); }
.a2-page {
  --a2-mono: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  --a2-faint: color-mix(in srgb, var(--text-muted) 62%, transparent);
  display: grid;
  grid-template-columns: 254px minmax(0, 1fr);
  min-height: 570px;
  overflow-wrap: anywhere;
  color: var(--text);
  background: var(--surface);
  font-family: var(--font-sans);
  font-size: 13px;
  line-height: 1.6;
}
.a2-page button, .a2-page input { font: inherit; }
.a2-page button { cursor: pointer; }
.a2-rail {
  position: relative;
  display: flex;
  flex-direction: column;
  padding: 30px 24px 24px;
  overflow: hidden;
  border-right: 1px solid var(--border-soft);
  background: color-mix(in srgb, var(--brand) 3%, var(--surface-sunken));
}
.a2-rail::after {
  position: absolute;
  z-index: 0;
  top: 166px;
  left: 10px;
  color: var(--brand);
  content: "ARIA2";
  font-family: var(--a2-mono);
  font-size: 88px;
  font-weight: 600;
  letter-spacing: -.07em;
  line-height: .8;
  opacity: .055;
  pointer-events: none;
  user-select: none;
  white-space: nowrap;
  -webkit-mask-image: linear-gradient(135deg, #000 0, #000 56%, transparent 100%);
  mask-image: linear-gradient(135deg, #000 0, #000 56%, transparent 100%);
}
.a2-brand { position: relative; z-index: 1; display: flex; align-items: center; gap: 10px; }
.a2-brand-mark {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border: 1px solid color-mix(in srgb, var(--brand) 24%, transparent);
  border-radius: var(--radius-control);
  background: color-mix(in srgb, var(--brand) 11%, var(--surface));
  color: var(--brand-strong);
}
.a2-brand-mark svg { width: 17px; height: 17px; }
.a2-brand-text { display: grid; gap: 1px; }
.a2-brand-text strong { color: var(--text); font-family: var(--a2-mono); font-size: 12px; font-weight: 600; letter-spacing: .18em; }
.a2-brand-text span { color: var(--text-muted); font-size: 10.5px; letter-spacing: .05em; }
.a2-rail-copy { position: relative; z-index: 1; margin-top: 45px; }
.a2-eyebrow { color: var(--text-muted); font-family: var(--a2-mono); font-size: 10.5px; letter-spacing: .14em; line-height: 1.5; text-transform: uppercase; }
.a2-rail-copy .a2-eyebrow { color: var(--text-muted); }
.a2-rail-copy h1 {
  margin: 14px 0 12px;
  color: var(--text);
  font-size: 30px;
  font-weight: 660;
  line-height: 1.27;
  letter-spacing: -.035em;
}
.a2-rail-copy p { max-width: 205px; margin: 0; color: var(--text-muted); font-size: 13px; line-height: 1.75; }
.a2-metrics { position: relative; z-index: 1; display: flex; gap: 22px; margin-top: auto; padding-top: 24px; }
.a2-metric { display: grid; gap: 2px; }
.a2-metric strong { color: var(--text); font-size: 16px; font-weight: 620; letter-spacing: -.02em; }
.a2-metric span { color: var(--text-muted); font-size: 11.5px; }

.a2-main { display: flex; flex-direction: column; min-width: 0; min-height: 0; padding: 35px 34px 26px; background: var(--surface); }
.a2-view { display: flex; flex: 1; flex-direction: column; min-width: 0; }
.a2-head .a2-eyebrow { color: var(--brand); }
.a2-head h2 { margin: 0; color: var(--text); font-size: 25px; font-weight: 680; line-height: 1.25; letter-spacing: -.035em; }
.a2-title-row { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px 14px; margin: 11px 0 8px; }
.a2-conn { display: inline-flex; align-items: center; gap: 7px; flex: none; color: var(--text-muted); font-size: 12px; white-space: nowrap; }
.a2-conn .a2-dot { width: 6px; height: 6px; border-radius: 50%; background: color-mix(in srgb, var(--text-muted) 42%, transparent); box-shadow: none; flex: none; }
.a2-conn.is-ok .a2-dot { background: var(--success); box-shadow: 0 0 0 3px color-mix(in srgb, var(--success) 16%, transparent); }
.a2-conn.is-error .a2-dot { background: var(--danger); box-shadow: 0 0 0 3px color-mix(in srgb, var(--danger) 16%, transparent); }
.a2-head p { max-width: 430px; margin: 0; color: var(--text-muted); font-size: 13px; line-height: 1.75; }

.a2-form { margin-top: 25px; margin-bottom: 23px; }
.a2-form-group + .a2-form-group { margin-top: 20px; padding-top: 18px; border-top: 1px solid var(--border-soft); }
.a2-form-title { display: flex; align-items: center; gap: 8px; margin-bottom: 11px; color: var(--text); font-size: 13px; font-weight: 650; }
.a2-form-title svg { width: 14px; height: 14px; color: var(--brand); }
.a2-grid { display: grid; grid-template-columns: minmax(0, 1.25fr) minmax(150px, .75fr); gap: 10px 12px; }
.a2-field { display: grid; gap: 5px; min-width: 0; }
.a2-field label { color: var(--text-muted); font-size: 13px; }
.a2-field input, .a2-push-dir input {
  width: 100%;
  height: 38px;
  padding: 0 11px;
  border: 1px solid transparent;
  border-radius: var(--radius-control);
  background: var(--surface-sunken);
  color: var(--text);
  font-size: 14px;
  outline: 0;
  transition: border-color .16s ease, box-shadow .16s ease, background-color .16s ease;
}
.a2-field input:hover, .a2-push-dir input:hover { border-color: var(--border); }
.a2-field input:focus, .a2-push-dir input:focus { border-color: color-mix(in srgb, var(--brand) 54%, var(--border)); background: var(--surface); box-shadow: 0 0 0 3px var(--accent-soft); }
.a2-field input.is-mono, .a2-push-dir input.is-mono { font-family: var(--a2-mono); font-size: 13px; letter-spacing: -.02em; }
.a2-field input:disabled, .a2-push-dir input:disabled { opacity: .55; cursor: not-allowed; }
.a2-hint { margin: 8px 0 0; color: var(--a2-faint); font-size: 12px; line-height: 1.55; }
.a2-alert { margin: 11px 0 0; color: var(--danger); font-size: 12px; line-height: 1.65; }

.a2-foot { display: flex; align-items: center; justify-content: flex-end; gap: 16px; margin-top: auto; padding-top: 16px; border-top: 1px solid var(--border-soft); }
.a2-actions { display: flex; gap: 8px; flex: none; }
.a2-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 34px;
  padding: 0 14px;
  border: 1px solid transparent;
  border-radius: var(--radius-control);
  font-size: 13px;
  font-weight: 550;
  white-space: nowrap;
  transition: background-color .16s ease, border-color .16s ease, color .16s ease, opacity .16s ease;
}
.a2-btn.secondary { border-color: var(--border); background: var(--surface); color: var(--text-regular); }
.a2-btn.secondary:hover:not(:disabled) { border-color: color-mix(in srgb, var(--brand) 34%, var(--border)); color: var(--brand-strong); }
.a2-btn.primary { background: var(--brand-gradient-h); color: var(--text-on-brand); box-shadow: 0 4px 12px rgba(42, 104, 212, .2); }
.a2-btn.primary:hover:not(:disabled) { background: var(--brand-gradient-h-hover); }
.a2-btn.ghost { padding: 0 6px; background: transparent; color: var(--text-muted); }
.a2-btn.ghost:hover:not(:disabled) { background: transparent; color: var(--brand-strong); }
.a2-btn:disabled { opacity: .55; cursor: not-allowed; }
.a2-btn:focus-visible { outline: 2px solid color-mix(in srgb, var(--brand) 55%, transparent); outline-offset: 2px; }

.a2-push-body { margin-top: 22px; padding-bottom: 17px; }
.a2-deliver { overflow: hidden; border: 1px solid var(--border-soft); border-radius: var(--radius-md); background: var(--surface-sunken); }
.a2-deliver-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 11px 13px 9px; color: var(--a2-faint); font-family: var(--a2-mono); font-size: 10.5px; letter-spacing: .06em; text-transform: uppercase; }
.a2-deliver-head strong { color: var(--text-regular); font-family: var(--font-sans); font-size: 12.5px; font-weight: 600; letter-spacing: 0; text-transform: none; }
.a2-deliver-list { max-height: 228px; overflow-y: auto; }
.a2-file { display: flex; align-items: center; gap: 9px; padding: 9px 13px; border-top: 1px solid var(--border); background: var(--surface); }
.a2-file-glyph { display: grid; place-items: center; width: 25px; height: 25px; border-radius: var(--radius-sm); background: var(--accent-soft); color: var(--brand-strong); flex: none; }
.a2-file-glyph svg { width: 13px; height: 13px; }
.a2-file-name { min-width: 0; overflow: hidden; color: var(--text-regular); font-size: 13px; text-overflow: ellipsis; white-space: nowrap; }
.a2-file-kind { margin-left: auto; color: var(--a2-faint); font-family: var(--a2-mono); font-size: 10.5px; }
.a2-push-dir { display: grid; gap: 6px; margin-top: 16px; }
.a2-push-dir label { color: var(--text-muted); font-size: 13px; }
.a2-push-note { margin: 11px 0 0; color: var(--text-muted); font-size: 12px; line-height: 1.65; }
.a2-progress { margin-top: 16px; padding: 12px 13px; border: 1px solid var(--border-soft); border-radius: var(--radius-control); background: var(--surface-muted); }
.a2-progress.is-error { border-color: color-mix(in srgb, var(--danger) 28%, var(--border-soft)); }
.a2-progress-head { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; color: var(--text-muted); font-size: 12px; line-height: 1.6; }
.a2-progress-head span:first-child { min-width: 0; }
.a2-progress-head span:last-child { flex: none; color: var(--a2-faint); font-family: var(--a2-mono); font-size: 10px; letter-spacing: .06em; }
.a2-progress-track { height: 4px; margin-top: 9px; overflow: hidden; border-radius: 99px; background: var(--border); }
.a2-progress-bar { width: 0; height: 100%; border-radius: inherit; background: var(--brand-gradient-h); transition: width .28s ease, background-color .2s ease; }
.a2-progress.is-running .a2-progress-bar { width: 38%; animation: a2-progress 1.15s ease-in-out infinite; }
.a2-progress.is-done .a2-progress-bar { width: 100%; }
.a2-progress.is-stopped .a2-progress-bar { width: 100%; background: var(--text-muted); }
.a2-progress.is-error .a2-progress-bar { width: 100%; background: var(--danger); }
.a2-push-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: auto; }
.a2-push-actions .a2-btn.ghost { margin-right: auto; }

@keyframes a2-progress {
  from { transform: translateX(-110%); }
  to { transform: translateX(300%); }
}

@media (max-width: 760px) {
  .a2-page { grid-template-columns: 1fr; min-height: 0; }
  .a2-rail { min-height: 0; padding: 25px 22px 20px; border-right: 0; border-bottom: 1px solid var(--border-soft); }
  .a2-rail::after { top: 22px; left: 14px; font-size: 96px; }
  .a2-rail-copy { margin-top: 25px; }
  .a2-rail-copy h1 { margin: 9px 0 7px; font-size: 25px; }
  .a2-rail-copy p { max-width: 365px; font-size: 12.5px; line-height: 1.6; }
  .a2-metrics { display: none; }
  .a2-main { padding: 26px 22px 22px; }
}
@media (max-width: 560px) {
  .a2-grid { grid-template-columns: 1fr; }
  .a2-foot { align-items: flex-start; flex-direction: column; gap: 12px; }
  .a2-actions { width: 100%; justify-content: flex-end; }
  .a2-head h2 { font-size: 23px; }
  .a2-rail-copy p { display: none; }
  .a2-rail-copy { margin-top: 21px; }
  .a2-file-kind { display: none; }
  .a2-progress-head span:last-child { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .a2-progress.is-running .a2-progress-bar { animation: none; transform: none; }
  .a2-btn, .a2-field input, .a2-push-dir input, .a2-progress-bar { transition: none; }
}
</style>
