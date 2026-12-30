<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import AppInput from "@/components/base/AppInput.vue";
import FormField from "@/components/base/FormField.vue";
import {
  hostToast,
  notifyHostHeight,
  notifyHostReady,
  requestHostContext,
  requestHostTool,
  setHostBusy,
  setHostPluginProxy,
  type HostPluginProxy,
} from "../../../internal/bridge";
import PlatformIcon from "./PlatformIcon.vue";
import type { ChannelItem, DeliveryLogItem, NotifyState, ProviderType, ScopeConfig } from "./types";

interface ProviderField {
  key: string;
  label: string;
  placeholder: string;
  hint?: string;
  password?: boolean;
  full?: boolean;
}

interface ProviderMeta {
  label: string;
  desc: string;
  shortDesc: string;
  fields: ProviderField[];
}

const PROVIDERS: Record<ProviderType, ProviderMeta> = {
  telegram: {
    label: "Telegram",
    desc: "Bot 机器人消息推送",
    shortDesc: "Bot 机器人推送",
    fields: [
      { key: "bot_token", label: "Bot Token", placeholder: "123456:ABC-DEF...", password: true },
      { key: "chat_id", label: "Chat ID", placeholder: "-1001234567890" },
      { key: "api_host", label: "反代地址（国内可选）", placeholder: "留空使用官方 api.telegram.org", full: true },
    ],
  },
  bark: {
    label: "Bark",
    desc: "iOS 原生强提醒推送",
    shortDesc: "iOS 原生强提醒",
    fields: [
      {
        key: "url",
        label: "Bark 推送地址",
        placeholder: "https://api.day.app/你的Key",
        hint: "复制 Bark 首页的示例地址，保留到 Key 即可，勿填 Device Token。",
        full: true,
      },
    ],
  },
  wecom: {
    label: "企业微信",
    desc: "群机器人 Webhook 推送",
    shortDesc: "群机器人 Webhook",
    fields: [
      {
        key: "webhook",
        label: "群机器人 Webhook",
        placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...",
        full: true,
      },
    ],
  },
  feishu: {
    label: "飞书",
    desc: "群机器人与安全加签",
    shortDesc: "机器人与安全加签",
    fields: [
      {
        key: "webhook",
        label: "机器人 Webhook",
        placeholder: "https://open.feishu.cn/open-apis/bot/v2/hook/...",
        full: true,
      },
      { key: "secret", label: "签名密钥（如开启了签名校验）", placeholder: "可选", password: true, full: true },
    ],
  },
  webhook: {
    label: "Webhook",
    desc: "自定义 HTTP POST 回调",
    shortDesc: "自定义 HTTP 回调",
    fields: [
      { key: "url", label: "POST 地址", placeholder: "https://example.com/hook", full: true },
      { key: "header", label: "鉴权 Header（可选）", placeholder: "Authorization: Bearer xxx", full: true },
    ],
  },
};

const PROVIDER_ORDER: ProviderType[] = ["telegram", "bark", "wecom", "feishu", "webhook"];

const SCOPE_ITEMS: Array<{ key: keyof ScopeConfig; title: string; desc: string }> = [
  {
    key: "alerts",
    title: "异常与账号失效告警",
    desc: "网盘授权失效、STRM / 刮削失败、删源待确认、挂载异常等需要及时处理的提醒。",
  },
  {
    key: "automation",
    title: "自动化规则主动通知",
    desc: "在「自动联动」规则中添加「发送通知」动作时推送（成功仅外推不打扰站内铃铛）。",
  },
  {
    key: "completed",
    title: "媒体整理与离线下载完成",
    desc: "手动整理成功且有变更、离线下载完成时推送。自动联动请添加「发送通知」动作。",
  },
];

function defaultScopes(): ScopeConfig {
  return { alerts: true, automation: true, completed: false };
}

const rootRef = ref<HTMLElement | null>(null);
const activeTab = ref<"platforms" | "logs">("platforms");
const loading = ref(true);
const working = ref(false);
const testing = ref(false);
const channels = ref<ChannelItem[]>([]);
const logs = ref<DeliveryLogItem[]>([]);
const selectedPlatform = ref<ProviderType | null>(null);
const formName = ref("");
const formEnabled = ref(true);
const formConfig = ref<Record<string, string>>({});
const formScopes = ref<ScopeConfig>(defaultScopes());
const proxyMenuRef = ref<HTMLElement | null>(null);
const proxyMenuToggleRef = ref<HTMLButtonElement | null>(null);
const proxyMenuOpen = ref(false);
const proxyState = ref<HostPluginProxy | null>(null);
const proxyUpdating = ref(false);

let resizeObserver: ResizeObserver | null = null;
let readySent = false;

const enabledPlatformCount = computed(() => channels.value.filter((channel) => channel.enabled).length);

const activePlatformMeta = computed(() =>
  selectedPlatform.value ? PROVIDERS[selectedPlatform.value] : null,
);

const activeChannel = computed(() =>
  selectedPlatform.value
    ? channels.value.find((channel) => channel.type === selectedPlatform.value) ?? null
    : null,
);

const hasSelectedScopes = computed(
  () => formScopes.value.alerts || formScopes.value.automation || formScopes.value.completed,
);

const proxyHint = computed(() => {
  if (!proxyState.value) return "";
  return proxyState.value.global_proxy_ready ? "由系统设置统一配置" : "请先在系统设置开启全局代理";
});

function channelFor(type: ProviderType): ChannelItem | undefined {
  return channels.value.find((channel) => channel.type === type);
}

function platformStatus(type: ProviderType): "enabled" | "paused" | "empty" {
  const channel = channelFor(type);
  if (!channel) return "empty";
  return channel.enabled ? "enabled" : "paused";
}

function platformStatusText(type: ProviderType): string {
  return { enabled: "已启用", paused: "已停用", empty: "未配置" }[platformStatus(type)];
}

function errorMessage(err: unknown, fallback: string) {
  return err instanceof Error && err.message ? err.message : fallback;
}

function applyState(data?: NotifyState) {
  if (!data) return;
  channels.value = Array.isArray(data.channels) ? data.channels : [];
  logs.value = Array.isArray(data.logs) ? data.logs : [];
}

async function callManage(input: Record<string, unknown>) {
  const res = await requestHostTool<NotifyState>("manage", input);
  if (res.data) applyState(res.data);
  if (res.notes?.length) res.summary = [res.summary, ...res.notes].join("，");
  if (!res.ok) throw new Error(res.summary || "操作失败");
  return res;
}

function measureHeight() {
  if (!rootRef.value) return 0;
  return Math.ceil(rootRef.value.getBoundingClientRect().height);
}

function reportHeight() {
  if (!readySent) return;
  const height = measureHeight();
  if (height > 0) notifyHostHeight(height);
}

async function loadInitial() {
  loading.value = true;
  try {
    await callManage({ action: "get" });
  } catch (err) {
    hostToast("error", errorMessage(err, "读取推送配置失败"));
  } finally {
    loading.value = false;
  }
}

async function loadHostProxy() {
  try {
    const context = await requestHostContext();
    if (context.plugin_proxy?.supported) proxyState.value = context.plugin_proxy;
  } catch {
    // 旧宿主或独立打开时没有插件代理状态，菜单保持隐藏。
  }
}

function toggleProxyMenu() {
  proxyMenuOpen.value = !proxyMenuOpen.value;
}

function handleProxyPointerDown(event: PointerEvent) {
  if (!proxyMenuOpen.value) return;
  const target = event.target;
  if (target instanceof Node && proxyMenuRef.value?.contains(target)) return;
  proxyMenuOpen.value = false;
}

function handleProxyKeydown(event: KeyboardEvent) {
  if (event.key !== "Escape" || !proxyMenuOpen.value) return;
  proxyMenuOpen.value = false;
  proxyMenuToggleRef.value?.focus();
}

async function togglePluginProxy() {
  const current = proxyState.value;
  if (!current?.global_proxy_ready || proxyUpdating.value) return;
  proxyUpdating.value = true;
  try {
    const next = await setHostPluginProxy(!current.use_global_proxy);
    if (next.supported) proxyState.value = next;
  } catch (error) {
    hostToast("error", errorMessage(error, "修改全局代理失败"));
  } finally {
    proxyUpdating.value = false;
  }
}

function loadDraftFromChannel(channel: ChannelItem) {
  formName.value = channel.name;
  formEnabled.value = channel.enabled;
  formConfig.value = { ...(channel.config || {}) };
  formScopes.value = { ...channel.scopes };
}

function resetDraft(type: ProviderType) {
  formName.value = "";
  formEnabled.value = true;
  formConfig.value = Object.fromEntries(PROVIDERS[type].fields.map((field) => [field.key, ""]));
  formScopes.value = defaultScopes();
}

function openPlatform(type: ProviderType) {
  selectedPlatform.value = type;
  const channel = channelFor(type);
  if (channel) {
    loadDraftFromChannel(channel);
  } else {
    resetDraft(type);
  }
}

function backToPlatforms() {
  selectedPlatform.value = null;
}

function switchTab(tab: "platforms" | "logs") {
  activeTab.value = tab;
  if (tab === "platforms") {
    selectedPlatform.value = null;
  } else {
    void runBusy(async () => {
      await callManage({ action: "get" });
    });
  }
}

async function runBusy(fn: () => Promise<void>) {
  if (working.value) return;
  working.value = true;
  setHostBusy(true);
  try {
    await fn();
  } catch (err) {
    hostToast("error", errorMessage(err, "操作失败"));
  } finally {
    working.value = false;
    setHostBusy(false);
  }
}

function buildPayloadChannel() {
  const type = selectedPlatform.value!;
  return {
    type,
    name: formName.value.trim(),
    enabled: formEnabled.value,
    config: { ...formConfig.value },
    scopes: { ...formScopes.value },
  };
}

async function savePlatformConfig() {
  if (!selectedPlatform.value) return;
  await runBusy(async () => {
    const res = await callManage({
      action: "save_channel",
      channel: buildPayloadChannel(),
    });
    selectedPlatform.value = null;
    hostToast("success", res.summary || "推送配置已保存");
  });
}

async function toggleEnabled() {
  if (!selectedPlatform.value) return;
  if (!activeChannel.value) {
    formEnabled.value = !formEnabled.value;
    return;
  }
  const targetType = selectedPlatform.value;
  await runBusy(async () => {
    await callManage({ action: "toggle_channel", type: targetType });
    const updated = channelFor(targetType);
    if (updated) {
      formEnabled.value = updated.enabled;
      hostToast("success", updated.enabled ? "已启用推送" : "已暂停推送");
    }
  });
}

async function testCurrentDraft() {
  if (!selectedPlatform.value) return;
  await runBusy(async () => {
    testing.value = true;
    try {
      const res = await callManage({
        action: "test_channel",
        channel: buildPayloadChannel(),
      });
      hostToast(res.notes?.length ? "warning" : "success", res.summary || "测试消息已发送");
    } finally {
      testing.value = false;
    }
  });
}

async function clearLogs() {
  await runBusy(async () => {
    const res = await callManage({ action: "clear_logs" });
    hostToast("success", res.summary || "发送记录已清空");
  });
}

onMounted(async () => {
  document.addEventListener("pointerdown", handleProxyPointerDown, true);
  document.addEventListener("keydown", handleProxyKeydown);
  if (rootRef.value) {
    resizeObserver = new ResizeObserver(reportHeight);
    resizeObserver.observe(rootRef.value);
  }
  void loadHostProxy();
  await loadInitial();
  await nextTick();
  requestAnimationFrame(() => {
    if (readySent) return;
    readySent = true;
    const height = measureHeight();
    if (height > 0) {
      notifyHostHeight(height);
      notifyHostReady(height);
    } else {
      notifyHostReady(360);
    }
  });
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  document.removeEventListener("pointerdown", handleProxyPointerDown, true);
  document.removeEventListener("keydown", handleProxyKeydown);
});
</script>

<template>
  <main ref="rootRef" class="np-page" :class="{ 'has-settings-menu': proxyState?.supported }">
    <header class="np-topbar">
      <div class="np-tabs" role="tablist" aria-label="消息推送页面">
        <button
          type="button"
          role="tab"
          class="np-tab"
          :class="{ 'is-active': activeTab === 'platforms' }"
          :aria-selected="activeTab === 'platforms'"
          :disabled="working"
          @click="switchTab('platforms')"
        >
          推送渠道
        </button>
        <button
          type="button"
          role="tab"
          class="np-tab"
          :class="{ 'is-active': activeTab === 'logs' }"
          :aria-selected="activeTab === 'logs'"
          :disabled="working"
          @click="switchTab('logs')"
        >
          发送记录
          <span v-if="logs.length" class="np-tab-count">{{ logs.length }}</span>
        </button>
      </div>
      <button
        v-if="activeTab === 'logs' && logs.length"
        type="button"
        class="np-clear-logs"
        :disabled="working"
        @click="clearLogs"
      >
        清空记录
      </button>
    </header>

    <div v-if="proxyState?.supported" ref="proxyMenuRef" class="np-settings-menu">
      <button
        ref="proxyMenuToggleRef"
        class="np-settings-menu__toggle"
        type="button"
        aria-label="设置"
        aria-haspopup="dialog"
        :aria-expanded="proxyMenuOpen"
        aria-controls="np-proxy-menu"
        title="设置"
        @click="toggleProxyMenu"
      >
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
        </svg>
      </button>
      <div v-if="proxyMenuOpen" id="np-proxy-menu" class="np-settings-menu__panel" role="dialog" aria-label="设置">
        <div class="np-settings-menu__row">
          <span class="np-settings-menu__copy">
            <span class="np-settings-menu__title">使用全局代理</span>
            <span class="np-settings-menu__hint">{{ proxyHint }}</span>
          </span>
          <button
            class="np-proxy-switch"
            type="button"
            role="switch"
            :aria-checked="proxyState?.use_global_proxy"
            aria-label="使用全局代理"
            :disabled="!proxyState?.global_proxy_ready || proxyUpdating"
            @click="togglePluginProxy"
          ></button>
        </div>
      </div>
    </div>

    <div v-if="loading" class="np-loading">正在读取配置…</div>

    <template v-else-if="activeTab === 'platforms' && !selectedPlatform">
      <section class="np-hero">
        <div class="np-hero-copy">
          <span class="np-eyebrow">Set a destination</span>
          <h2>你想在哪里<br>收到消息？</h2>
          <p>选择一个渠道，设置连接方式与推送范围。</p>
        </div>
        <div class="np-hero-status" :class="{ 'is-live': enabledPlatformCount > 0 }">
          <span class="np-hero-status-dot" />
          <span class="np-hero-status-count">{{ enabledPlatformCount }} / {{ PROVIDER_ORDER.length }}</span>
          <span class="np-hero-status-label">已启用</span>
        </div>
      </section>

      <section class="np-picker" aria-label="推送渠道">
        <button
          v-for="type in PROVIDER_ORDER"
          :key="type"
          type="button"
          class="np-picker-item"
          :aria-label="`配置 ${PROVIDERS[type].label}，${platformStatusText(type)}`"
          :title="platformStatusText(type)"
          @click="openPlatform(type)"
        >
          <span class="np-picker-icon">
            <PlatformIcon :type="type" size="md" />
            <span
              class="np-picker-badge"
              :class="`is-${platformStatus(type)}`"
              aria-hidden="true"
            >
              <svg
                v-if="platformStatus(type) === 'enabled'"
                viewBox="0 0 12 12"
                fill="none"
              >
                <path
                  d="M2.6 6.3 4.9 8.6 9.4 3.8"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <svg
                v-else-if="platformStatus(type) === 'paused'"
                viewBox="0 0 12 12"
                fill="none"
              >
                <path
                  d="M3.4 6h5.2"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                />
              </svg>
            </span>
          </span>
          <span class="np-picker-name">{{ PROVIDERS[type].label }}</span>
          <span class="np-picker-desc">{{ PROVIDERS[type].shortDesc }}</span>
        </button>
      </section>
    </template>

    <section
      v-else-if="activeTab === 'platforms' && selectedPlatform && activePlatformMeta"
      class="np-detail"
    >
      <div class="np-detail-head">
        <PlatformIcon :type="selectedPlatform" size="lg" />
        <div class="np-detail-name">
          <h2>{{ activePlatformMeta.label }}</h2>
          <p>{{ activePlatformMeta.desc }}</p>
        </div>
        <div class="np-detail-controls">
          <span class="np-enable-wrap">
            <span>{{ formEnabled ? "已启用" : "已停用" }}</span>
            <button
              type="button"
              class="np-switch"
              :class="{ 'is-on': formEnabled }"
              role="switch"
              :aria-checked="formEnabled"
              :aria-label="formEnabled ? '停用推送' : '启用推送'"
              :disabled="working"
              @click="toggleEnabled"
            />
          </span>
        </div>
      </div>

      <section class="np-sheet">
        <div class="np-section">
          <div class="np-section-head">
            <h3 class="np-section-title">连接参数</h3>
          </div>
          <div class="np-field-grid">
            <div
              v-for="field in activePlatformMeta.fields"
              :key="field.key"
              class="np-field"
              :class="{ 'is-full': field.full }"
            >
              <FormField :label="field.label">
                <AppInput
                  :model-value="formConfig[field.key] || ''"
                  :type="field.password ? 'password' : 'text'"
                  :placeholder="field.placeholder"
                  :ignore-autofill="field.password"
                  @update:model-value="(value) => (formConfig[field.key] = value)"
                />
                <span v-if="field.hint" class="np-section-note">{{ field.hint }}</span>
              </FormField>
            </div>
            <div class="np-field is-full">
              <FormField label="备注名称（可选）">
                <AppInput
                  v-model="formName"
                  :placeholder="`留空默认显示「${activePlatformMeta.label}」`"
                />
              </FormField>
            </div>
          </div>
        </div>

        <div class="np-section">
          <div class="np-section-head">
            <h3 class="np-section-title">推送内容</h3>
            <span class="np-section-note">选择要发送到此平台的消息类型</span>
          </div>
          <div class="np-scope-grid">
            <button
              v-for="item in SCOPE_ITEMS"
              :key="item.key"
              type="button"
              class="np-scope-row"
              :class="{ 'is-selected': formScopes[item.key] }"
              :aria-pressed="formScopes[item.key]"
              @click="formScopes[item.key] = !formScopes[item.key]"
            >
              <span class="np-scope-copy">
                <span class="np-scope-title">{{ item.title }}</span>
                <span class="np-scope-desc">{{ item.desc }}</span>
              </span>
              <span class="np-switch" :class="{ 'is-on': formScopes[item.key] }" aria-hidden="true" />
            </button>
          </div>
          <p v-if="!hasSelectedScopes" class="np-warning-note">
            没有勾选推送内容。保存后只有「发送测试」能发出消息，系统通知不会送到这里。
          </p>
        </div>

        <footer class="np-sheet-foot">
          <AppButton
            class="np-back"
            size="sm"
            :disabled="working"
            @click="backToPlatforms"
          >
            返回上一步
          </AppButton>
          <div class="np-actions">
            <AppButton size="sm" :disabled="working" @click="testCurrentDraft">
              {{ testing ? "发送中…" : "发送测试" }}
            </AppButton>
            <AppButton size="sm" variant="primary" :disabled="working" @click="savePlatformConfig">
              保存配置
            </AppButton>
          </div>
        </footer>
      </section>
    </section>

    <section v-else-if="activeTab === 'logs'" class="np-logs">
      <div v-if="logs.length" class="np-timeline">
        <div v-for="entry in logs" :key="entry.id" class="np-log-row">
          <span class="np-log-time">{{ entry.time }}</span>
          <PlatformIcon :type="entry.type" size="sm" />
          <div class="np-log-copy">
            <span class="np-log-title">{{ entry.title }}</span>
            <span class="np-log-channel">{{ entry.channel }}</span>
            <span class="np-log-detail">{{ entry.detail }}</span>
          </div>
          <span class="np-log-state" :class="entry.ok ? 'is-ok' : 'is-err'">
            {{ entry.ok ? `成功 · ${entry.ms}ms` : "失败" }}
          </span>
        </div>
      </div>
      <div v-else class="np-empty">
        <strong>还没有发送记录</strong>
        配置好渠道后，点击「发送测试」验证一下。
      </div>
    </section>
  </main>
</template>

<style scoped>
.np-page {
  --np-accent: var(--brand);
  --np-accent-deep: var(--brand-strong);
  --np-accent-soft: var(--accent-soft);
  --np-faint: color-mix(in srgb, var(--text-muted) 64%, transparent);
  --np-mono: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  padding: 9px 28px 24px;
  color: var(--text);
  background: var(--surface);
}

.np-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  padding-right: 44px;
  border-bottom: 1px solid var(--border-soft);
}

.np-tabs {
  display: flex;
  align-items: center;
  gap: 24px;
}

.np-tab {
  position: relative;
  min-height: 38px;
  padding: 0 1px;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: color 0.18s ease;
}

.np-tab:hover {
  color: var(--text);
}

.np-tab.is-active {
  color: var(--text);
}

.np-tab.is-active::after {
  content: "";
  position: absolute;
  right: 0;
  bottom: -1px;
  left: 0;
  height: 2px;
  border-radius: 2px 2px 0 0;
  background: var(--np-accent);
}

.np-tab-count {
  margin-left: 5px;
  color: var(--np-faint);
  font-family: var(--np-mono);
  font-size: 10px;
}

.np-tab.is-active .np-tab-count {
  color: var(--np-accent);
}

.np-tab:focus-visible,
.np-picker-item:focus-visible,
.np-scope-row:focus-visible,
.np-switch:focus-visible,
.np-clear-logs:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--np-accent) 58%, transparent);
  outline-offset: 2px;
}

.np-loading {
  padding: 56px 0;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.8;
  text-align: center;
}

.np-hero {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: 28px;
  padding: 38px 0 28px;
}

.np-hero-copy {
  max-width: 620px;
}

.np-hero-status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding-top: 2px;
  color: var(--text-muted);
  font-size: 11.5px;
  white-space: nowrap;
}

.np-hero-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--border);
  flex: none;
}

.np-hero-status.is-live .np-hero-status-dot {
  background: var(--success);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--success) 12%, transparent);
}

.np-hero-status-count {
  color: var(--text);
  font-size: 14px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}

.np-eyebrow {
  color: var(--np-accent);
  font-family: var(--np-mono);
  font-size: 9.5px;
  font-weight: 600;
  letter-spacing: 0.14em;
  text-transform: uppercase;
}

.np-hero h2 {
  margin: 14px 0 11px;
  color: var(--text);
  font-size: clamp(28px, 4vw, 35px);
  font-weight: 680;
  line-height: 1.28;
  letter-spacing: -0.045em;
}

.np-hero p {
  max-width: 480px;
  margin: 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.8;
}

.np-picker {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 10px;
}

.np-picker-item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  min-width: 0;
  padding: 17px 15px 15px;
  border: 1px solid transparent;
  border-radius: var(--radius-lg);
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.np-picker-item:hover {
  border-color: color-mix(in srgb, var(--np-accent) 16%, transparent);
  background: var(--np-accent-soft);
}

.np-picker-icon {
  position: relative;
  display: inline-flex;
}

.np-picker-badge {
  position: absolute;
  top: -4px;
  right: -4px;
  display: grid;
  place-items: center;
  width: 15px;
  height: 15px;
  box-sizing: border-box;
  border-radius: 50%;
  background: var(--surface);
  color: var(--surface);
  box-shadow: 0 0 0 2px var(--surface), 0 1px 3px rgba(15, 23, 42, 0.18);
}

.np-picker-badge svg {
  display: block;
  width: 9px;
  height: 9px;
}

.np-picker-badge.is-enabled {
  background: var(--success);
  color: var(--text-on-brand);
}

.np-picker-badge.is-paused {
  background: var(--text-muted);
}

.np-picker-badge.is-empty {
  border: 1px solid var(--border);
}

.np-picker-name {
  display: block;
  margin-top: 14px;
  color: var(--text);
  font-size: 14.5px;
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.01em;
}

.np-picker-desc {
  display: block;
  min-height: 34px;
  margin-top: 4px;
  color: var(--text-muted);
  font-size: 11.5px;
  line-height: 1.5;
}

.np-detail {
  width: 100%;
  padding-top: 18px;
}

.np-detail-head {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  flex-wrap: wrap;
}

.np-detail-name {
  flex: 1;
  min-width: 180px;
  padding-top: 1px;
}

.np-detail-name h2 {
  margin: 0;
  color: var(--text);
  font-size: 26px;
  font-weight: 680;
  line-height: 1.2;
  letter-spacing: -0.035em;
}

.np-detail-name p {
  margin: 4px 0 0;
  color: var(--text-muted);
  font-size: 12px;
}

.np-detail-controls {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-top: 5px;
}

.np-enable-wrap {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: var(--text-regular);
  font-size: 11.5px;
}

.np-switch {
  position: relative;
  display: inline-block;
  width: 37px;
  height: 21px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--text-muted) 28%, var(--surface));
  cursor: pointer;
  flex: none;
  transition: background-color 0.16s ease;
}

.np-switch::after {
  position: absolute;
  top: 3px;
  left: 3px;
  width: 15px;
  height: 15px;
  border-radius: 50%;
  background: #fff;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.22);
  content: "";
  transition: transform 0.16s ease;
}

.np-switch.is-on {
  background: var(--np-accent);
}

.np-switch.is-on::after {
  transform: translateX(16px);
}

.np-switch:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.np-sheet {
  margin-top: 16px;
  padding: 17px 22px 2px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-lg);
  background: color-mix(in srgb, var(--np-accent) 3%, var(--surface-sunken));
}

.np-section + .np-section {
  margin-top: 16px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}

.np-section-head {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin-bottom: 10px;
}

.np-section-title {
  margin: 0;
  color: var(--text);
  font-size: 12.5px;
  font-weight: 650;
  letter-spacing: 0.01em;
}

.np-section-note {
  color: var(--text-muted);
  font-size: 11px;
}

.np-field-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 14px;
}

.np-field {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.np-field.is-full {
  grid-column: 1 / -1;
}

.np-scope-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 1px;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
  background: var(--border);
}

.np-scope-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: 10px;
  padding: 11px 11px 12px;
  border: 0;
  background: var(--surface);
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.18s ease;
}

.np-scope-row:hover {
  background: color-mix(in srgb, var(--np-accent) 3%, var(--surface));
}

.np-scope-row.is-selected {
  background: color-mix(in srgb, var(--np-accent) 5%, var(--surface));
}

.np-scope-row:focus-visible {
  outline-offset: -2px;
}

.np-scope-copy {
  display: block;
  min-width: 0;
}

.np-scope-title {
  display: block;
  color: var(--text);
  font-size: 12px;
  font-weight: 600;
  line-height: 1.45;
}

.np-scope-desc {
  display: block;
  margin-top: 4px;
  color: var(--text-muted);
  font-size: 10.5px;
  line-height: 1.55;
}

.np-scope-row:hover .np-scope-title {
  color: var(--np-accent-deep);
}

.np-scope-row .np-switch {
  margin-top: 1px;
  width: 33px;
  height: 19px;
}

.np-scope-row .np-switch::after {
  width: 13px;
  height: 13px;
}

.np-scope-row .np-switch.is-on::after {
  transform: translateX(14px);
}

.np-warning-note {
  margin: 10px 0 4px;
  color: var(--warning);
  font-size: 11px;
  line-height: 1.6;
}

.np-sheet-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 0 14px;
}

.np-back {
  flex: none;
}

.np-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.np-logs {
  width: 100%;
  padding-top: 12px;
}

.np-clear-logs {
  padding: 4px 0;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 11.5px;
  cursor: pointer;
}

.np-clear-logs:hover {
  color: var(--danger);
}

.np-clear-logs:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.np-log-row {
  display: grid;
  grid-template-columns: 52px 30px minmax(0, 1fr) auto;
  gap: 12px;
  align-items: start;
  padding: 14px 0;
  border-bottom: 1px solid var(--border-soft);
}

.np-log-time {
  padding-top: 4px;
  color: var(--np-faint);
  font-family: var(--np-mono);
  font-size: 10px;
}

.np-log-copy {
  min-width: 0;
}

.np-log-title {
  display: block;
  color: var(--text);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.45;
}

.np-log-channel {
  display: block;
  margin-top: 2px;
  color: var(--text-muted);
  font-size: 11px;
}

.np-log-detail {
  display: block;
  margin-top: 5px;
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.np-log-state {
  padding-top: 2px;
  color: var(--np-faint);
  font-family: var(--np-mono);
  font-size: 9.5px;
  white-space: nowrap;
}

.np-log-state.is-ok {
  color: var(--success);
}

.np-log-state.is-err {
  color: var(--danger);
}

.np-empty {
  padding: 48px 20px;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.9;
  text-align: center;
}

.np-empty strong {
  display: block;
  margin-bottom: 4px;
  color: var(--text);
  font-size: 18px;
  font-weight: 650;
}

@media (max-width: 760px) {
  .np-picker {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .np-hero {
    grid-template-columns: 1fr;
    gap: 16px;
    padding-top: 30px;
  }

  .np-scope-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 580px) {
  .np-page {
    padding: 9px 20px 25px;
  }

  .np-hero {
    padding: 27px 0 20px;
  }

  .np-picker {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 4px;
    margin: 0 -8px;
  }

  .np-picker-item {
    padding: 13px 12px;
    border-radius: var(--radius-md);
  }

  .np-sheet {
    padding: 15px 14px 2px;
    border-radius: var(--radius-lg);
  }

  .np-topbar {
    padding-right: 40px;
  }

  .np-sheet-foot {
    gap: 8px;
  }

  .np-field-grid {
    grid-template-columns: 1fr;
  }

  .np-scope-grid {
    grid-template-columns: 1fr;
  }

  .np-detail {
    padding-top: 14px;
  }

  .np-detail-name h2 {
    font-size: 23px;
  }

  .np-log-row {
    grid-template-columns: 44px 30px minmax(0, 1fr);
  }

  .np-log-state {
    grid-column: 3;
    padding-top: 0;
  }
}

@media (max-width: 390px) {
  .np-picker {
    grid-template-columns: 1fr;
  }

  .np-picker-desc {
    min-height: 0;
  }

  .np-detail-head {
    align-items: flex-start;
  }

  .np-detail-controls {
    width: 100%;
    justify-content: space-between;
  }
}

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    transition: none !important;
  }
}

/* 右上设置菜单：与宿主关闭按钮同一顶线，默认收起。 */
.np-page.has-settings-menu { position: relative; }
.np-page.has-settings-menu .np-topbar { padding-right: 92px; }
.np-settings-menu { position: absolute; top: 12px; right: 52px; z-index: 20; }
.np-settings-menu__toggle {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: background .18s ease, color .18s ease;
}
.np-settings-menu__toggle:hover,
.np-settings-menu__toggle[aria-expanded="true"] {
  background: var(--surface-hover);
  color: var(--text);
}
.np-settings-menu__toggle svg { width: 16px; height: 16px; }
.np-settings-menu__panel {
  position: absolute;
  top: 40px;
  right: -24px;
  width: 248px;
  max-width: calc(100vw - 28px);
  padding: 11px 12px;
  box-sizing: border-box;
  border: 1px solid var(--border-soft);
  border-radius: 10px;
  background: var(--surface);
  box-shadow: 0 12px 32px rgba(15, 23, 42, .12);
  color: var(--text);
}
.np-settings-menu__row { display: flex; align-items: center; gap: 12px; }
.np-settings-menu__copy { display: inline-flex; flex-direction: column; min-width: 0; }
.np-settings-menu__title { color: var(--text); font-size: 12px; font-weight: 600; line-height: 1.4; }
.np-settings-menu__hint { margin-top: 2px; color: var(--text-muted); font-size: 10.5px; line-height: 1.4; }
.np-proxy-switch {
  position: relative;
  flex: none;
  margin-left: auto;
  width: 30px;
  height: 18px;
  padding: 0;
  border: 0;
  border-radius: 999px;
  background: color-mix(in srgb, var(--text-muted) 24%, transparent);
  cursor: pointer;
  transition: background-color .15s ease;
}
.np-proxy-switch::after {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: #fff;
  box-shadow: 0 1px 2px rgba(15, 23, 42, .22);
  content: "";
  transition: transform .15s ease;
}
.np-proxy-switch[aria-checked="true"] { background: var(--brand); }
.np-proxy-switch[aria-checked="true"]::after { transform: translateX(12px); }
.np-proxy-switch:disabled { opacity: .55; cursor: not-allowed; }
.np-settings-menu__toggle:focus-visible,
.np-proxy-switch:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--brand) 58%, transparent);
  outline-offset: 2px;
}
</style>
