<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import { hostConfirm, hostToast, notifyHostHeight, notifyHostReady, requestHostAPI } from "../../../internal/bridge";
import type { LocalUploadMapping, LocalUploadMappings } from "./types";

const mappings = ref<LocalUploadMapping[]>([]);
const loading = ref(true);
const saving = ref(false);
const errorText = ref("");
const editingName = ref<string | null>(null);
const adding = ref(false);
const isEditing = computed(() => editingName.value !== null);
const inlineEditing = computed(() => adding.value || isEditing.value);
const form = reactive({ name: "", path: "" });
const formError = ref("");
const pageRef = ref<HTMLElement | null>(null);

function errorMessage(error: unknown, fallback: string) {
  return error instanceof Error && error.message ? error.message : fallback;
}

function setConfig(config: LocalUploadMappings) {
  mappings.value = Array.isArray(config.mappings) ? config.mappings : [];
}

async function load() {
  errorText.value = "";
  loading.value = true;
  try {
    setConfig(await requestHostAPI<LocalUploadMappings>("/api/open/v1/local-upload/config"));
  } catch (error) {
    errorText.value = errorMessage(error, "读取目录映射失败");
  } finally {
    loading.value = false;
    await nextTick();
    initialLoadComplete = true;
    scheduleHeight();
  }
}

async function saveConfig(nextMappings: LocalUploadMapping[]) {
  // Vue 响应式代理不能直接 postMessage；转成普通对象再交给插件桥。
  const config = await requestHostAPI<LocalUploadMappings>("/api/open/v1/local-upload/config", "POST", {
    mappings: nextMappings.map((mapping) => ({ name: mapping.name, path: mapping.path })),
  });
  setConfig(config);
  return config;
}

function nextMappingName() {
  const names = new Set(mappings.value.map((mapping) => mapping.name));
  let index = 1;
  while (names.has(`映射 ${index}`)) index += 1;
  return `映射 ${index}`;
}

async function focusName() {
  await nextTick();
  const input = pageRef.value?.querySelector<HTMLInputElement>(".lu-inline__input");
  input?.focus();
  input?.select();
}

function startAdd() {
  if (saving.value || inlineEditing.value) return;
  adding.value = true;
  editingName.value = null;
  Object.assign(form, { name: nextMappingName(), path: "" });
  formError.value = "";
  void focusName();
}

function startEdit(mapping: LocalUploadMapping) {
  if (saving.value || inlineEditing.value) return;
  adding.value = false;
  editingName.value = mapping.name;
  Object.assign(form, { name: mapping.name, path: mapping.path });
  formError.value = "";
  void focusName();
}

function cancelEdit() {
  if (saving.value) return;
  adding.value = false;
  formError.value = "";
  editingName.value = null;
}

async function saveMapping() {
  const name = form.name.trim();
  const path = form.path.trim();
  if (!name) {
    formError.value = "请填写标签名";
    return;
  }
  if (!path.startsWith("/") || path === "/") {
    formError.value = "请填写以 / 开头的容器内路径，不能只填 /";
    return;
  }
  const currentName = editingName.value;
  if (mappings.value.some((mapping) => mapping.name === name && mapping.name !== currentName)) {
    formError.value = `标签「${name}」已存在`;
    return;
  }
  const nextMappings = [...mappings.value];
  if (isEditing.value) {
    const index = nextMappings.findIndex((mapping) => mapping.name === currentName);
    if (index >= 0) nextMappings[index] = { name, path };
    else nextMappings.push({ name, path });
  } else {
    nextMappings.push({ name, path });
  }
  saving.value = true;
  formError.value = "";
  try {
    await saveConfig(nextMappings);
    hostToast("success", isEditing.value ? "映射目录已保存" : "映射目录已添加");
    adding.value = false;
    editingName.value = null;
  } catch (error) {
    formError.value = errorMessage(error, "保存映射目录失败");
  } finally {
    saving.value = false;
    await nextTick();
    scheduleHeight();
  }
}

async function removeEditingMapping() {
  const name = editingName.value;
  if (!name || saving.value) return;
  let confirmed = false;
  try {
    confirmed = await hostConfirm({
      title: "删除目录映射",
      message: `确定删除「${name}」吗？删除后，文件首页不再显示这个目录。`,
      confirmText: "删除",
      cancelText: "取消",
      danger: true,
    });
  } catch (error) {
    formError.value = errorMessage(error, "删除映射目录失败");
    return;
  }
  if (!confirmed) return;
  saving.value = true;
  formError.value = "";
  try {
    await saveConfig(mappings.value.filter((mapping) => mapping.name !== name));
    hostToast("success", "映射目录已删除");
    adding.value = false;
    editingName.value = null;
  } catch (error) {
    formError.value = errorMessage(error, "删除映射目录失败");
  } finally {
    saving.value = false;
    await nextTick();
    scheduleHeight();
  }
}

async function removeMapping(mapping: LocalUploadMapping) {
  if (saving.value) return;
  let confirmed = false;
  try {
    confirmed = await hostConfirm({
      title: "删除目录映射",
      message: `确定删除「${mapping.name}」吗？删除后，文件首页不再显示这个目录。`,
      confirmText: "删除",
      cancelText: "取消",
      danger: true,
    });
  } catch (error) {
    hostToast("error", errorMessage(error, "删除映射目录失败"));
    return;
  }
  if (!confirmed) return;
  saving.value = true;
  try {
    await saveConfig(mappings.value.filter((item) => item.name !== mapping.name));
    hostToast("success", "映射目录已删除");
  } catch (error) {
    hostToast("error", errorMessage(error, "删除映射目录失败"));
  } finally {
    saving.value = false;
    await nextTick();
    scheduleHeight();
  }
}

let resizeObserver: ResizeObserver | null = null;
let heightFrame = 0;
let initialLoadComplete = false;
let readySent = false;
function scheduleHeight() {
  cancelAnimationFrame(heightFrame);
  heightFrame = requestAnimationFrame(() => {
    const height = pageRef.value?.getBoundingClientRect().height ?? 0;
    if (height > 0) {
      const measured = Math.max(120, Math.ceil(height));
      notifyHostHeight(measured);
      if (initialLoadComplete && !readySent) { readySent = true; notifyHostReady(measured); }
    }
  });
}

onMounted(() => {
  resizeObserver = new ResizeObserver(scheduleHeight);
  if (pageRef.value) resizeObserver.observe(pageRef.value);
  window.addEventListener("resize", scheduleHeight);
  void load();
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  resizeObserver = null;
  cancelAnimationFrame(heightFrame);
  window.removeEventListener("resize", scheduleHeight);
});
</script>

<template>
  <div ref="pageRef" class="lu-page">
    <div v-if="loading" class="lu-loading">正在读取目录映射…</div>
    <div v-else-if="errorText" class="lu-load-error">
      <span>{{ errorText }}</span>
      <AppButton size="sm" variant="secondary" @click="load">重试</AppButton>
    </div>

    <template v-else>
      <div v-if="mappings.length" class="lu-ledger">
        <template v-for="(mapping, index) in mappings" :key="mapping.name">
          <div v-if="editingName === mapping.name" class="lu-entry lu-entry--editing">
            <span class="lu-entry__num">{{ String(index + 1).padStart(2, "0") }}</span>
            <div class="lu-inline">
              <input
                v-model="form.name"
                class="lu-inline__input"
                type="text"
                aria-label="标签名"
                placeholder="标签名"
                autocomplete="off"
                @keydown.enter.prevent="saveMapping"
                @keydown.esc.prevent="cancelEdit"
              />
              <input
                v-model="form.path"
                class="lu-inline__input lu-inline__input--path"
                type="text"
                aria-label="容器内路径"
                placeholder="/容器内路径"
                autocomplete="off"
                spellcheck="false"
                @keydown.enter.prevent="saveMapping"
                @keydown.esc.prevent="cancelEdit"
              />
              <p v-if="formError" class="lu-inline__error" role="alert">{{ formError }}</p>
            </div>
            <span class="lu-entry__actions">
              <button type="button" class="lu-action lu-action--danger" :disabled="saving" @click="removeEditingMapping">删除</button>
              <button type="button" class="lu-action" :disabled="saving" @click="cancelEdit">取消</button>
              <button type="button" class="lu-action lu-action--primary" :disabled="saving" @click="saveMapping">{{ saving ? "保存中…" : "保存" }}</button>
            </span>
          </div>
          <div v-else class="lu-entry">
            <span class="lu-entry__num">{{ String(index + 1).padStart(2, "0") }}</span>
            <button
              type="button"
              class="lu-entry__name"
              :title="mapping.name"
              :aria-label="`编辑映射 ${mapping.name}`"
              :disabled="inlineEditing || saving"
              @click="startEdit(mapping)"
            >
              {{ mapping.name }}
            </button>
            <code class="lu-entry__path" :title="mapping.path">{{ mapping.path }}</code>
            <span class="lu-entry__actions">
              <button
                type="button"
                class="lu-action"
                :disabled="inlineEditing || saving"
                :aria-label="`编辑映射 ${mapping.name}`"
                @click="startEdit(mapping)"
              >
                编辑
              </button>
              <button
                type="button"
                class="lu-action lu-action--danger"
                :disabled="inlineEditing || saving"
                :aria-label="`删除映射 ${mapping.name}`"
                @click="removeMapping(mapping)"
              >
                删除
              </button>
            </span>
          </div>
        </template>
      </div>

      <p v-if="!mappings.length && !adding" class="lu-empty">还没有目录映射</p>

      <div v-if="adding" class="lu-entry lu-entry--editing lu-entry--adding">
        <span class="lu-entry__num">＋</span>
        <div class="lu-inline">
          <input
            v-model="form.name"
            class="lu-inline__input"
            type="text"
            aria-label="标签名"
            placeholder="标签名"
            autocomplete="off"
            @keydown.enter.prevent="saveMapping"
            @keydown.esc.prevent="cancelEdit"
          />
          <input
            v-model="form.path"
            class="lu-inline__input lu-inline__input--path"
            type="text"
            aria-label="容器内路径"
            placeholder="/容器内路径"
            autocomplete="off"
            spellcheck="false"
            @keydown.enter.prevent="saveMapping"
            @keydown.esc.prevent="cancelEdit"
          />
          <p v-if="formError" class="lu-inline__error" role="alert">{{ formError }}</p>
        </div>
        <span class="lu-entry__actions">
          <button type="button" class="lu-action" :disabled="saving" @click="cancelEdit">取消</button>
          <button type="button" class="lu-action lu-action--primary" :disabled="saving" @click="saveMapping">{{ saving ? "保存中…" : "保存" }}</button>
        </span>
      </div>

      <button v-if="!inlineEditing" type="button" class="lu-add" :disabled="saving" @click="startAdd">＋ 新映射</button>
    </template>
  </div>
</template>

<style scoped>
.lu-page { width: 100%; margin: 0; padding: 14px 24px 18px; color: var(--text); font-size: 13px; }
.lu-loading, .lu-load-error { display: grid; justify-items: center; gap: 12px; padding: 32px 16px; color: var(--text-muted); font-size: 12.5px; }
.lu-load-error { color: var(--danger); }

.lu-ledger { padding: 0; }
.lu-entry { display: grid; grid-template-columns: 22px minmax(56px, max-content) minmax(0, 1fr) auto; align-items: center; column-gap: 10px; padding: 12px 0; border-bottom: 1px dashed var(--border-soft); }
.lu-entry:first-child { padding-top: 4px; }
.lu-entry:last-child { border-bottom: 0; padding-bottom: 4px; }
.lu-entry__num { color: var(--text-muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 10px; letter-spacing: .04em; }
.lu-entry__name { min-width: 0; max-width: 148px; overflow: hidden; padding: 0; border: 0; background: transparent; color: var(--text); font: inherit; font-size: 13px; font-weight: 650; text-align: left; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.lu-entry__name:hover { color: var(--brand); }
.lu-entry__name:disabled { cursor: default; color: var(--text); }
.lu-entry__name:focus-visible { border-radius: 3px; outline: 2px solid color-mix(in srgb, var(--brand) 55%, transparent); outline-offset: 3px; }
.lu-entry__path { min-width: 0; overflow: hidden; color: var(--text-muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.lu-entry__actions { display: inline-flex; align-items: center; flex: none; gap: 10px; }
.lu-action { padding: 0; border: 0; background: transparent; color: var(--text-muted); font: inherit; font-size: 12px; cursor: pointer; }
.lu-action:hover { color: var(--brand); }
.lu-action--primary { color: var(--brand); font-weight: 600; }
.lu-action--danger:hover { color: var(--danger); }
.lu-action:disabled { opacity: .55; cursor: default; }
.lu-add { display: flex; align-items: center; justify-content: center; gap: 4px; width: fit-content; margin: 12px auto 0; padding: 7px 14px; border: 1px solid var(--border); border-radius: 8px; background: var(--surface); color: var(--brand); font: inherit; font-size: 13px; font-weight: 600; line-height: 1.25; cursor: pointer; transition: background .14s, border-color .14s; }
.lu-add:hover { border-color: var(--brand); background: color-mix(in srgb, var(--brand) 8%, transparent); }
.lu-add:focus-visible { outline: 2px solid color-mix(in srgb, var(--brand) 55%, transparent); outline-offset: 2px; }
.lu-add:disabled { opacity: .55; cursor: default; }
.lu-empty { margin: 0; padding: 24px 0 10px; color: var(--text-muted); font-size: 12.5px; text-align: center; }

.lu-entry--editing { grid-template-columns: 22px minmax(0, 1fr) auto; align-items: start; padding-top: 10px; padding-bottom: 10px; }
.lu-entry--editing .lu-entry__num { padding-top: 8px; }
.lu-entry--editing .lu-entry__actions { padding-top: 4px; }
.lu-entry--adding { border-top: 1px dashed var(--border-soft); }
.lu-inline { display: grid; grid-template-columns: minmax(80px, 150px) minmax(0, 1fr); gap: 6px; min-width: 0; }
.lu-inline__input { width: 100%; min-width: 0; height: 30px; padding: 0 8px; border: 1px solid var(--border); border-radius: 6px; background: var(--surface-sunken); color: var(--text); font: inherit; font-size: 12px; outline: none; }
.lu-inline__input--path { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11.5px; }
.lu-inline__input::placeholder { color: var(--text-muted); opacity: .65; }
.lu-inline__input:focus { border-color: var(--brand); background: var(--surface); box-shadow: 0 0 0 3px color-mix(in srgb, var(--brand) 12%, transparent); }
.lu-inline__error { grid-column: 1 / -1; margin: 0; color: var(--danger); font-size: 11px; }

@media (max-width: 520px) {
  .lu-page { padding: 12px 16px 16px; }
  .lu-entry:not(.lu-entry--editing) { grid-template-columns: 18px minmax(0, 1fr) auto; align-items: center; row-gap: 2px; }
  .lu-entry:not(.lu-entry--editing) .lu-entry__num { grid-column: 1; grid-row: 1 / span 2; }
  .lu-entry:not(.lu-entry--editing) .lu-entry__name { grid-column: 2; grid-row: 1; max-width: none; }
  .lu-entry:not(.lu-entry--editing) .lu-entry__path { grid-column: 2; grid-row: 2; }
  .lu-entry:not(.lu-entry--editing) .lu-entry__actions { grid-column: 3; grid-row: 1 / span 2; }
  .lu-entry--editing { grid-template-columns: 18px minmax(0, 1fr); }
  .lu-entry--editing .lu-entry__num { grid-column: 1; grid-row: 1; }
  .lu-entry--editing .lu-inline { grid-column: 2; grid-row: 1; grid-template-columns: 1fr; }
  .lu-entry--editing .lu-entry__actions { grid-column: 2; grid-row: 2; justify-self: start; padding-top: 0; }
}
</style>
