<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { http } from "@/api/client";
import type { Crumb } from "@/stores/browser";
import type { FileItem } from "@/api/types";
import AppModal from "@/components/base/AppModal.vue";
import FolderSelector from "@/components/file/FolderSelector.vue";

interface LocalBrowseResult {
  path: string;
  parent: string | null;
  dirs: Array<{ name: string; path: string }>;
  exists: boolean;
  writable?: boolean;
}

const props = withDefaults(
  defineProps<{
    open: boolean;
    initialPath?: string;
    title?: string;
    confirmText?: string;
  }>(),
  {
    title: "选择容器内目录",
    confirmText: "选择当前目录",
  },
);
const emit = defineEmits<{ close: []; select: [path: string] }>();

const quickPaths = ["/app/strm", "/app/data", "/app/mounts", "/app", "/mnt", "/media", "/"];

const pickerPath = ref("");
const pickerKey = ref(0);
const preparing = ref(false);

async function prepareDefaultPath() {
  preparing.value = true;
  try {
    const data = await http.get<LocalBrowseResult>("/admin/local-fs/browse");
    pickerPath.value = data.path || "/";
  } catch {
    pickerPath.value = "/";
  } finally {
    preparing.value = false;
  }
}

watch(
  () => props.open,
  (open) => {
    if (!open) return;
    pickerKey.value += 1;
    const start = props.initialPath?.trim();
    if (start) {
      pickerPath.value = start;
      preparing.value = false;
      return;
    }
    void prepareDefaultPath();
  },
  { immediate: true },
);

const initialBreadcrumb = computed<Crumb[]>(() => {
  const path = pickerPath.value.trim() || "/";
  if (path === "/") return [{ id: "", name: "根目录" }];
  const parts = path.split("/").filter(Boolean);
  let acc = "";
  return [
    { id: "", name: "根目录" },
    ...parts.map((name) => {
      acc += `/${name}`;
      return { id: acc, name };
    }),
  ];
});

async function loadLocalDirs(parentId: string): Promise<FileItem[]> {
  const path = String(parentId || "").trim() || "/";
  const data = await http.get<LocalBrowseResult>("/admin/local-fs/browse", { path });
  return (data.dirs ?? []).map((dir) => ({
    id: dir.path,
    name: dir.name,
    size: 0,
    is_dir: true,
  }));
}

function go(path: string) {
  const changed = pickerPath.value !== path;
  pickerPath.value = path;
  if (!changed) {
    // 已在这个路径时，等当前 click 冒泡结束再重挂载，避免父级把已移除的点击目标误判为“点外”。
    window.setTimeout(() => {
      pickerKey.value += 1;
    }, 0);
  }
}

function handleResolve(payload: { path: string }) {
  const finalPath = payload.path.trim();
  if (finalPath) emit("select", finalPath);
}
</script>

<template>
  <AppModal :open="open" bare nested @close="emit('close')">
    <div class="local-dir-picker">
      <div v-if="preparing" class="local-dir-picker__loading">加载中…</div>
      <FolderSelector
        v-else
        :key="pickerKey"
        :account-id="0"
        :loader="loadLocalDirs"
        :title="title"
        :confirm-text="confirmText"
        :initial-breadcrumb="initialBreadcrumb"
        :show-search="false"
        :show-refresh="false"
        :show-secondary-column="false"
        @resolve="handleResolve"
        @cancel="emit('close')"
      >
        <template #before-list="{ path }">
          <div class="local-dir-picker__quick">
            <span class="local-dir-picker__quick-label">常用</span>
            <button
              v-for="p in quickPaths"
              :key="p"
              type="button"
              class="local-dir-picker__chip"
              :class="{ active: path === p }"
              @click="go(p)"
            >
              {{ p }}
            </button>
          </div>
        </template>
      </FolderSelector>
    </div>
  </AppModal>
</template>

<style scoped>
.local-dir-picker {
  display: flex;
  width: min(90vw, 680px);
  height: min(86vh, 570px);
  min-height: 0;
  overflow: hidden;
  border-radius: var(--radius-md);
}

.local-dir-picker__loading {
  display: grid;
  place-items: center;
  width: 100%;
  min-height: 180px;
  color: var(--muted);
  font-size: 13px;
}

.local-dir-picker__quick {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
  margin-top: 10px;
}
.local-dir-picker__quick-label {
  font-size: 12px;
  color: var(--text-muted);
  margin-right: 2px;
}
.local-dir-picker__chip {
  font-size: 12px;
  padding: 3px 10px;
  border-radius: var(--radius-pill);
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text-muted);
  cursor: pointer;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.local-dir-picker__chip:hover,
.local-dir-picker__chip.active {
  color: var(--brand);
  border-color: color-mix(in srgb, var(--brand) 35%, var(--border));
  background: var(--info-soft);
}
</style>
