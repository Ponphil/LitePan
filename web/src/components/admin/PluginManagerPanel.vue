<script setup lang="ts">
import { computed, ref, watch } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import AppModal from "@/components/base/AppModal.vue";
import BusySpinner from "@/components/base/BusySpinner.vue";
import ModalCloseButton from "@/components/base/ModalCloseButton.vue";
import ToolCard from "@/components/admin/ToolCard.vue";
import PluginToolDialog from "@/components/admin/PluginToolDialog.vue";
import PluginUIDialog from "@/components/admin/PluginUIDialog.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { getApiErrorMessage } from "@/api/client";
import {
  pluginsApi,
  type InstalledPlugin,
  type PluginListResponse,
  type PluginStaged,
  type PluginTool,
} from "@/api/plugins";
import { showConfirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";

const props = withDefaults(defineProps<{ searchQuery?: string; embedded?: boolean }>(), { searchQuery: "", embedded: false });
const emit = defineEmits<{ count: [number]; "match-count": [number] }>();

const showLoading = ref(false);
const loadError = ref("");
const plugins = ref<InstalledPlugin[]>([]);
const meta = ref<PluginListResponse | null>(null);
const fileInput = ref<HTMLInputElement | null>(null);
const pendingInstall = ref<PluginStaged | null>(null);
const upgrading = computed(() => !!pendingInstall.value?.current_version);
const inspectingFile = ref("");
const uploadPercent = ref(0);
const installing = ref(false);
const togglingID = ref("");
const uninstallingID = ref("");
const toolDialogOpen = ref(false);
const customUIDialogOpen = ref(false);
const openingPluginID = ref("");
const activePlugin = ref<InstalledPlugin | null>(null);
const activeTool = ref<PluginTool | null>(null);

function installedOrder(a: InstalledPlugin, b: InstalledPlugin) {
  const at = Date.parse(a.installed_at);
  const bt = Date.parse(b.installed_at);
  const av = Number.isFinite(at) ? at : 0;
  const bv = Number.isFinite(bt) ? bt : 0;
  if (av !== bv) return av - bv;
  return a.name.localeCompare(b.name, "zh-CN") || a.id.localeCompare(b.id);
}

const orderedPlugins = computed(() => [...plugins.value].sort(installedOrder));

const filtered = computed(() => {
  const query = props.searchQuery.trim().toLowerCase();
  const list = orderedPlugins.value;
  if (!query) return list;
  return list.filter((plugin) => [
    plugin.name,
    plugin.description || "",
    plugin.id,
    ...plugin.tools.map((tool) => `${tool.name} ${tool.description || ""}`),
  ].join(" ").toLowerCase().includes(query));
});

watch(
  () => filtered.value.length,
  (count) => emit("match-count", count),
  { immediate: true },
);

function permissionLabel(scope: string) {
  return meta.value?.permissions[scope] || scope;
}

async function loadPlugins(showError = true) {
  const timer = window.setTimeout(() => { showLoading.value = true; }, 150);
  loadError.value = "";
  try {
    const data = await pluginsApi.list();
    plugins.value = data.plugins || [];
    meta.value = data;
    emit("count", plugins.value.length);
  } catch (e) {
    loadError.value = getApiErrorMessage(e, "加载插件失败");
    if (showError) toast.error(loadError.value);
  } finally {
    window.clearTimeout(timer);
    showLoading.value = false;
  }
}

// 在同页内置工具的挂载请求前取列表，避免首屏排队。
void loadPlugins(false);

function choosePackage() {
  fileInput.value?.click();
}

async function handleFile(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  if (!file.name.toLowerCase().endsWith(".lpp")) {
    toast.error("请选择 .lpp 插件包");
    return;
  }
  inspectingFile.value = file.name;
  uploadPercent.value = 0;
  try {
    pendingInstall.value = await pluginsApi.inspect(file, (percent) => {
      uploadPercent.value = percent;
    });
  } catch (e) {
    toast.error(getApiErrorMessage(e, "读取插件包失败"));
  } finally {
    inspectingFile.value = "";
  }
}

function cancelInstall() {
  if (installing.value) return;
  pendingInstall.value = null;
}

async function confirmInstall() {
  const preview = pendingInstall.value;
  if (!preview?.upload_id || preview.blocked_reason || installing.value) return;
  installing.value = true;
  try {
    const installed = await pluginsApi.install(preview.upload_id);
    pendingInstall.value = null;
    toast.success(`已${preview.current_version ? "升级" : "安装"}插件：${installed.name}`);
    await loadPlugins();
  } catch (e) {
    pendingInstall.value = { ...preview, blocked_reason: getApiErrorMessage(e, "安装插件失败") };
  } finally {
    installing.value = false;
  }
}

async function togglePlugin(plugin: InstalledPlugin) {
  if (togglingID.value) return;
  togglingID.value = plugin.id;
  try {
    const updated = await pluginsApi.toggle(plugin.id);
    const index = plugins.value.findIndex((item) => item.id === updated.id);
    if (index >= 0) plugins.value[index] = updated;
    toast.success(`${updated.name} 已${updated.enabled ? "启用" : "停用"}`);
  } catch (e) {
    toast.error(getApiErrorMessage(e, "修改插件状态失败"));
  } finally {
    togglingID.value = "";
  }
}

async function uninstallPlugin(plugin: InstalledPlugin) {
  if (uninstallingID.value) return;
  const result = await showConfirm({
    title: `卸载「${plugin.name}」？`,
    message: "将移除插件并收回它调用 LitePan 接口的权限。",
    checkboxLabel: "同时删除插件配置及数据",
    confirmText: "卸载",
    danger: true,
  }).catch(() => null);
  if (result?.action !== "confirm") return;
  uninstallingID.value = plugin.id;
  try {
    await pluginsApi.uninstall(plugin.id, result.checked);
    if (activePlugin.value?.id === plugin.id) {
      toolDialogOpen.value = false;
      customUIDialogOpen.value = false;
    }
    toast.success(`已卸载插件：${plugin.name}`);
    await loadPlugins();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "卸载插件失败"));
    await loadPlugins(false);
  } finally {
    uninstallingID.value = "";
  }
}

function openTool(plugin: InstalledPlugin, tool: PluginTool) {
  activePlugin.value = plugin;
  activeTool.value = tool;
  if (plugin.ui) {
    openingPluginID.value = plugin.id;
    customUIDialogOpen.value = true;
  } else {
    toolDialogOpen.value = true;
  }
}

function closeCustomUI() {
  customUIDialogOpen.value = false;
  openingPluginID.value = "";
}
</script>

<template>
  <div class="plugin-manager" :class="{ 'plugin-manager--embedded': embedded }">
    <input
      ref="fileInput"
      class="plugin-manager__file"
      type="file"
      accept=".lpp"
      @change="handleFile"
    >
    <p v-if="showLoading && !meta" class="plugin-manager__state" role="status">
      <BusySpinner :size="20" color="var(--brand)" />
      正在加载插件…
    </p>
    <div v-else-if="loadError && !plugins.length" class="plugin-manager__state plugin-manager__state--error">
      {{ loadError }}
      <AppButton size="sm" variant="secondary" @click="loadPlugins()">重试</AppButton>
    </div>
    <template v-else-if="meta">
      <div v-if="!embedded && !filtered.length && searchQuery.trim()" class="plugin-manager__state">没有匹配的插件</div>
      <div v-else class="plugin-manager__grid">
        <ToolCard
          v-for="plugin in filtered"
          :key="plugin.id"
          :name="plugin.name"
          :driver="plugin.author ? `${plugin.author} · v${plugin.version}` : `v${plugin.version}`"
          :logo-text="plugin.name.slice(0, 1)"
          :logo-src="plugin.logo || ''"
          logo-fit="contain"
          :tags="plugin.incompatible ? [{ label: '不兼容', variant: 'warn' }, { label: '插件' }] :
            plugin.enabled ? [{ label: '插件' }] : [{ label: '已停用', variant: 'warn' }, { label: '插件' }]"
        >
          <template #name-after>
            <button
              class="plugin-card__uninstall"
              type="button"
              :aria-label="`卸载 ${plugin.name}`"
              :aria-busy="uninstallingID === plugin.id"
              :title="uninstallingID === plugin.id ? '正在卸载…' : `卸载 ${plugin.name}`"
              :disabled="uninstallingID === plugin.id"
              @click="uninstallPlugin(plugin)"
            >
              <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                <path d="M3 4h10" stroke-linecap="round" />
                <path d="M6 4V3.2c0-.7.5-1.2 1.2-1.2h1.6c.7 0 1.2.5 1.2 1.2V4" />
                <path d="M5 6v7c0 .6.4 1 1 1h4c.6 0 1-.4 1-1V6" />
              </svg>
            </button>
          </template>
          <template v-if="!plugin.incompatible" #toggle>
            <button
              class="check-toggle"
              type="button"
              :class="{ on: plugin.enabled }"
              :aria-label="plugin.enabled ? `停用 ${plugin.name}` : `启用 ${plugin.name}`"
              :disabled="togglingID === plugin.id"
              :title="plugin.enabled ? '停用插件' : '启用插件'"
              @click="togglePlugin(plugin)"
            >
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <path
                  d="M3.5 8.5 6.5 11.5 12.5 4.5"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </button>
          </template>
          {{ plugin.incompatible || plugin.description || "此插件未填写说明" }}
          <template v-if="!plugin.incompatible" #actions>
            <AppButton
              v-for="tool in plugin.tools"
              :key="tool.id"
              size="sm"
              variant="secondary"
              :disabled="!plugin.enabled || openingPluginID === plugin.id"
              :aria-busy="openingPluginID === plugin.id"
              @click="openTool(plugin, tool)"
            >
              {{ openingPluginID === plugin.id ? "打开中…" : tool.name }}
            </AppButton>
          </template>
        </ToolCard>
        <button
          v-if="inspectingFile || !searchQuery.trim()"
          class="plugin-add-card"
          type="button"
          :disabled="!!inspectingFile"
          @click="choosePackage"
        >
          <template v-if="inspectingFile">
            <span class="plugin-add-card__status">
              <span class="plugin-add-card__file" :title="inspectingFile">{{ inspectingFile }}</span>
              <span>{{ uploadPercent < 100 ? `${uploadPercent}%` : "校验中…" }}</span>
            </span>
            <span class="plugin-add-card__progress" role="progressbar" aria-label="插件包上传进度" :aria-valuenow="uploadPercent">
              <span class="plugin-add-card__fill" :style="{ width: uploadPercent + '%' }">
                <span v-if="uploadPercent < 100" class="plugin-add-card__tip" aria-hidden="true">
                  <i v-for="n in 6" :key="n" />
                </span>
              </span>
            </span>
          </template>
          <template v-else>
            <span class="plugin-add-card__plus">＋</span>
            <span class="plugin-add-card__label">安装插件</span>
            <span class="plugin-add-card__desc">通过 .lpp 安装；插件以独立子进程运行，仅能调用清单中声明的宿主 API 权限。</span>
          </template>
        </button>
      </div>
    </template>

    <AppModal
      :open="!!pendingInstall"
      bare
      @close="cancelInstall"
    >
      <div v-if="pendingInstall" class="plugin-install-dialog">
          <ModalCloseButton class="plugin-install__close" :disabled="installing" @click="cancelInstall" />
          <h2 class="plugin-install__heading">{{ pendingInstall.blocked_reason ? "插件提示" : upgrading ? "升级插件" : "安装插件" }}</h2>
          <div class="plugin-install__logo" :class="{ 'plugin-install__logo--image': pendingInstall.logo }" aria-hidden="true">
            <img v-if="pendingInstall.logo" :src="pendingInstall.logo" alt="">
            <template v-else>{{ pendingInstall.manifest.name.slice(0, 1) }}</template>
          </div>
          <h3 class="plugin-install__name">{{ pendingInstall.manifest.name }}</h3>
          <div class="plugin-install__byline">
            <template v-if="pendingInstall.manifest.author">{{ pendingInstall.manifest.author }} · </template>
            <template v-if="upgrading && !pendingInstall.blocked_reason">v{{ pendingInstall.current_version }} → </template>v{{ pendingInstall.manifest.version }}
          </div>
          <p v-if="pendingInstall.blocked_reason" class="plugin-install__desc">{{ pendingInstall.blocked_reason }}</p>
          <template v-else>
            <p v-if="upgrading" class="plugin-install__desc">升级将保留插件数据目录中的配置。</p>
            <p v-else-if="pendingInstall.manifest.description" class="plugin-install__desc">{{ pendingInstall.manifest.description }}</p>
            <div class="plugin-install__permission-box">
              <div class="plugin-install__permission-title">
                将获得这些权限（{{ (pendingInstall.manifest.permissions || []).length }} 项）
              </div>
              <ul class="plugin-install__permissions">
                <li v-for="scope in pendingInstall.manifest.permissions || []" :key="scope">
                  <svg class="plugin-install__check" viewBox="0 0 16 16" aria-hidden="true">
                    <path d="m3.3 8.4 2.8 2.9 6.6-6.7" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                  <span>{{ permissionLabel(scope) }}</span>
                  <span v-if="pendingInstall.added_permissions?.includes(scope)" class="plugin-install__added">新增</span>
                </li>
              </ul>
            </div>
            <p class="plugin-install__warning">
              <SvgIcon name="shield" :size="13" />
              <span>插件以当前系统用户运行，token 只限制 API 调用，不是安全沙箱。请只安装你信任的插件包。</span>
            </p>
          </template>
          <div class="plugin-install__actions">
            <AppButton v-if="pendingInstall.blocked_reason" type="button" variant="primary" block @click="cancelInstall">知道了</AppButton>
            <AppButton v-else type="button" variant="primary" block :disabled="installing" :aria-busy="installing" @click="confirmInstall">
              <BusySpinner v-if="installing" variant="notch" :size="15" />
              {{ upgrading ? (installing ? "升级中…" : "同意并升级") : (installing ? "安装中…" : "同意并安装") }}
            </AppButton>
          </div>
      </div>
    </AppModal>

    <PluginToolDialog
      :open="toolDialogOpen"
      :plugin="activePlugin"
      :tool="activeTool"
      @close="toolDialogOpen = false"
    />
    <PluginUIDialog
      :open="customUIDialogOpen"
      :plugin="activePlugin"
      @close="closeCustomUI"
      @ready="openingPluginID = ''"
    />
  </div>
</template>

<style scoped>
.plugin-manager { min-width: 0; }
.plugin-manager--embedded { display: contents; }
.plugin-manager--embedded .plugin-manager__grid { display: contents; }
.plugin-manager--embedded .plugin-manager__state { grid-column: 1 / -1; }
.plugin-manager__file { display: none; }
.plugin-manager__grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); align-items: stretch; gap: 16px; }
.plugin-card__uninstall {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--danger);
  opacity: 0.56;
  cursor: pointer;
  transition: background 0.15s ease, opacity 0.15s ease;
}
.plugin-card__uninstall svg { width: 13px; height: 13px; }
.plugin-card__uninstall:hover:not(:disabled) {
  background: color-mix(in srgb, var(--danger) 10%, transparent);
  opacity: 1;
}
.plugin-card__uninstall:disabled { cursor: wait; opacity: 0.35; }
.plugin-card__uninstall:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--danger) 35%, transparent);
  outline-offset: 1px;
  opacity: 1;
}
.plugin-add-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 5px;
  width: 100%;
  min-height: 120px;
  padding: 20px 24px;
  border: 2px dashed var(--border);
  border-radius: var(--radius-xl);
  background: transparent;
  color: var(--text-muted);
  font-size: 13px;
  transition: var(--transition);
  cursor: pointer;
}
.plugin-add-card:hover:not(:disabled) {
  border-color: var(--brand);
  color: var(--brand);
}
.plugin-add-card:disabled { cursor: wait; border-color: transparent; gap: 12px; }
.plugin-add-card__status,
.plugin-add-card__progress { width: min(100%, 264px); }
.plugin-add-card__status {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 16px;
  color: var(--brand);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.plugin-add-card__file { overflow: hidden; text-overflow: ellipsis; color: var(--text-regular); font-weight: 500; }
.plugin-add-card__progress {
  --spark: color-mix(in srgb, var(--brand) 24%, #26c9ff);
  height: 3px;
  border-radius: 4px;
  background: var(--border);
}
.plugin-add-card__fill {
  position: relative;
  display: block;
  height: 100%;
  border-radius: inherit;
  background: linear-gradient(90deg, var(--brand), var(--spark));
  transition: width 0.16s linear;
}
.plugin-add-card__tip {
  position: absolute;
  right: -2px;
  top: -1px;
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--spark);
  box-shadow: 0 0 8px 2px color-mix(in srgb, var(--spark) 45%, transparent);
}
@media (prefers-reduced-motion: no-preference) {
  .plugin-add-card__tip i {
    position: absolute;
    inset: 1px;
    border-radius: inherit;
    background: var(--spark);
    animation: plugin-spark 1.2s ease-out infinite;
  }
  .plugin-add-card__tip i:nth-child(1) { --drift: -22px, -8px; }
  .plugin-add-card__tip i:nth-child(2) { --drift: -12px, 10px; animation-delay: -0.2s; }
  .plugin-add-card__tip i:nth-child(3) { --drift: 7px, -7px; animation-delay: -0.4s; }
  .plugin-add-card__tip i:nth-child(4) { --drift: -28px, 6px; animation-delay: -0.6s; }
  .plugin-add-card__tip i:nth-child(5) { --drift: -9px, -11px; animation-delay: -0.8s; }
  .plugin-add-card__tip i:nth-child(6) { --drift: 5px, 8px; animation-delay: -1s; }
  @keyframes plugin-spark {
    from { opacity: 0.9; }
    to { opacity: 0; transform: translate(var(--drift)) scale(0.35); }
  }
  .plugin-add-card__progress[aria-valuenow="100"] { animation: plugin-check 0.8s ease-in-out infinite alternate; }
  @keyframes plugin-check { to { opacity: 0.5; } }
}
.plugin-add-card__plus { font-size: 28px; line-height: 1; }
.plugin-add-card__label { font-weight: 600; }
.plugin-add-card__desc {
  max-width: 300px;
  color: inherit;
  opacity: 0.72;
  font-size: 11px;
  font-weight: 400;
  line-height: 1.55;
  text-align: center;
}
.plugin-manager__state { display: flex; align-items: center; justify-content: center; gap: 10px; margin: 0; padding: 46px 0; color: var(--text-muted); font-size: 13px; }
.plugin-manager__state--error { color: var(--danger); }
.plugin-install-dialog {
  position: relative;
  width: min(420px, calc(100vw - 40px));
  padding: 20px 24px;
  text-align: center;
}
.plugin-install__close { position: absolute; top: 7px; right: 7px; }
.plugin-install__heading {
  position: absolute;
  width: 1px;
  height: 1px;
  margin: -1px;
  padding: 0;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
.plugin-install__logo {
  display: grid;
  place-items: center;
  width: 55px;
  height: 55px;
  margin: 0 auto;
  border-radius: 15px;
  background: var(--brand-gradient);
  box-shadow: 0 8px 18px rgba(76, 116, 223, 0.24);
  color: #fff;
  font-size: 24px;
  font-weight: 650;
  line-height: 1;
}
.plugin-install__logo--image {
  overflow: hidden;
  background: var(--surface-sunken);
  box-shadow: none;
}
.plugin-install__logo img { display: block; width: 100%; height: 100%; object-fit: contain; }
.plugin-install__name { margin: 10px 0 0; color: var(--text); font-size: 20px; font-weight: 700; line-height: 1.35; letter-spacing: -0.01em; }
.plugin-install__byline { margin-top: 2px; color: var(--text-muted); font-size: 11.5px; font-weight: 500; }
.plugin-install__desc { max-width: 350px; margin: 8px auto 0; color: var(--text-muted); font-size: 12.5px; line-height: 1.65; text-wrap: balance; }
.plugin-install__permission-box { margin-top: 17px; padding: 15px 16px 14px; border-radius: 12px; background: var(--surface-sunken); text-align: left; }
.plugin-install__permission-title { margin: 0 0 8px; color: var(--text); font-size: 11.5px; font-weight: 650; line-height: 1.45; }
.plugin-install__permissions { display: grid; gap: 7px; margin: 0; padding: 0; list-style: none; }
.plugin-install__permissions li { display: flex; align-items: flex-start; gap: 8px; color: var(--text-regular); font-size: 12px; line-height: 1.55; }
.plugin-install__added { flex: none; color: var(--brand); font-size: 11px; font-weight: 600; }
.plugin-install__check { flex: none; width: 15px; height: 15px; margin-top: 1px; color: var(--brand); }
.plugin-install__warning {
  display: flex;
  align-items: flex-start;
  justify-content: flex-start;
  gap: 7px;
  margin: 14px 0 0;
  color: var(--text-muted);
  font-size: 10.5px;
  line-height: 1.55;
  text-align: left;
}
.plugin-install__warning :deep(.lp-svg-icon) { margin-top: 1px; color: #8291a7; }
.plugin-install__actions { margin-top: 16px; }
@media (max-width: 1100px) { .plugin-manager__grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 720px) {
  .plugin-manager__grid { grid-template-columns: minmax(0, 1fr); }
}
</style>
