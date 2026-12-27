<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { DriverInfo } from "@/api/types";
import DriverIcon from "@/components/driver/DriverIcon.vue";

const props = defineProps<{ drivers: DriverInfo[]; modelValue: string }>();
const emit = defineEmits<{ "update:modelValue": [string] }>();

const searchQuery = ref("");

const filtered = computed(() => {
  const query = searchQuery.value.trim().toLowerCase();
  if (!query) return props.drivers;
  return props.drivers.filter(
    (driver) =>
      driver.display_name.toLowerCase().includes(query) ||
      driver.name.toLowerCase().includes(query) ||
      (driver.description || "").toLowerCase().includes(query),
  );
});

const selectedDriver = computed(() => props.drivers.find((driver) => driver.name === props.modelValue) ?? null);

function driverDescription(driver: DriverInfo) {
  return driver.description || "云存储服务，支持文件浏览与管理";
}

function driverAuthLabel(driver: DriverInfo) {
  if (driver.auth_label) return driver.auth_label;
  if (driver.supports_oauth) return "OAuth";
  if (driver.supports_qr_login) return "扫码";
  if (driver.auth_type === "cookie") return "Cookie";
  if (driver.auth_type === "token") return "Token";
  if (driver.auth_type === "none") return "本地";
  return "认证";
}

function syncSelection(list: DriverInfo[]) {
  if (!list.length) {
    if (props.modelValue) emit("update:modelValue", "");
    return;
  }
  if (list.some((driver) => driver.name === props.modelValue)) return;
  emit("update:modelValue", list[0].name);
}

watch(
  () => props.drivers,
  () => syncSelection(filtered.value),
  { immediate: true },
);
watch(filtered, (list) => syncSelection(list));
</script>

<template>
  <div class="account-picker">
    <div class="account-picker__toolbar">
      <label class="account-picker__search">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
          <circle cx="11" cy="11" r="7" />
          <path d="m20 20-4-4" />
        </svg>
        <input v-model="searchQuery" type="search" placeholder="搜索网盘…" aria-label="搜索网盘" />
        <span class="account-picker__count" aria-live="polite">{{ searchQuery.trim() ? `${filtered.length} 个匹配` : `${drivers.length} 个网盘` }}</span>
      </label>
    </div>

    <div v-if="filtered.length" class="account-picker__grid" role="group" aria-label="选择网盘">
      <button
        v-for="driver in filtered"
        :key="driver.name"
        type="button"
        class="account-picker__driver"
        :class="{ 'is-selected': driver.name === modelValue }"
        :aria-pressed="driver.name === modelValue"
        :aria-label="`选择 ${driver.display_name}`"
        @click="emit('update:modelValue', driver.name)"
      >
        <DriverIcon :logo="driver.card_logo" :color="driver.card_color" :name="driver.display_name" :size="30" />
        <span class="account-picker__copy">
          <span class="account-picker__name-row">
            <span class="account-picker__name">{{ driver.display_name }}</span>
            <span
              v-if="driver.internal_experimental"
              class="account-picker__exp"
              title="内部实验性驱动，仅供内部测试，可能随时失效"
            >实验</span>
          </span>
          <span class="account-picker__auth">{{ driverAuthLabel(driver) }}</span>
        </span>
        <span class="account-picker__check" aria-hidden="true">✓</span>
      </button>
    </div>
    <p v-else class="account-picker__empty">没有匹配的网盘。</p>

    <div v-if="selectedDriver" class="account-picker__selection">
      <DriverIcon :logo="selectedDriver.card_logo" :color="selectedDriver.card_color" :name="selectedDriver.display_name" :size="25" />
      <span class="account-picker__selection-copy">
        <small>已选网盘</small>
        <strong>{{ selectedDriver.display_name }}</strong>
      </span>
      <span class="account-picker__selection-auth">{{ driverAuthLabel(selectedDriver) }}</span>
      <span class="account-picker__selection-desc">{{ driverDescription(selectedDriver) }}</span>
    </div>
  </div>
</template>

<style scoped>
.account-picker { display: grid; gap: 0; }

.account-picker__toolbar {
  margin-bottom: 11px;
}

.account-picker__search {
  display: flex;
  align-items: center;
  flex: 1;
  gap: 8px;
  height: 38px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-control);
  background: var(--surface);
  color: var(--text-muted);
}

.account-picker__search:focus-within {
  border-color: color-mix(in srgb, var(--brand) 52%, var(--border));
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--brand) 7%, transparent);
}

.account-picker__search svg { width: 15px; height: 15px; flex: none; }

.account-picker__search input {
  min-width: 0;
  flex: 1;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 12px;
}

.account-picker__search input::placeholder { color: var(--text-muted); opacity: .68; }

.account-picker__count {
  flex: none;
  padding-left: 12px;
  border-left: 1px solid var(--border-soft);
  color: var(--text-muted);
  font-size: 10.5px;
  line-height: 1.4;
  white-space: nowrap;
}

.account-picker__grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.account-picker__driver {
  position: relative;
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr) 14px;
  gap: 10px;
  align-items: center;
  min-height: 59px;
  padding: 9px 10px;
  border: 1px solid var(--border);
  border-radius: 11px;
  background: var(--surface);
  color: var(--text);
  font: inherit;
  text-align: left;
  transition: border-color .16s ease, background .16s ease;
}

.account-picker__driver:hover {
  border-color: color-mix(in srgb, var(--brand) 32%, var(--border));
  background: color-mix(in srgb, var(--brand) 2%, var(--surface));
}

.account-picker__driver:focus-visible { outline: 2px solid var(--brand); outline-offset: 2px; }

.account-picker__driver.is-selected {
  border-color: color-mix(in srgb, var(--brand) 48%, var(--border));
  background: color-mix(in srgb, var(--brand) 5%, var(--surface));
}

.account-picker__copy { display: grid; gap: 3px; min-width: 0; }

.account-picker__name-row {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.account-picker__name {
  overflow: hidden;
  font-size: 12.5px;
  font-weight: 650;
  line-height: 1.3;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.account-picker__exp {
  flex: none;
  padding: 1px 4px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--warning) 15%, var(--surface));
  color: var(--warning);
  font-size: 9px;
  font-weight: 650;
  line-height: 1.4;
}

.account-picker__auth {
  color: var(--brand);
  font-size: 10px;
  font-weight: 650;
  line-height: 1.25;
  white-space: nowrap;
}

.account-picker__check {
  display: none;
  place-items: center;
  width: 15px;
  height: 15px;
  border-radius: 50%;
  background: var(--brand);
  color: var(--text-on-brand);
  font-size: 9px;
  font-weight: 700;
  line-height: 1;
}

.account-picker__driver.is-selected .account-picker__check { display: grid; }

.account-picker__empty {
  margin: 16px 0 0;
  color: var(--text-muted);
  font-size: 12px;
}

.account-picker__selection {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 14px;
  padding: 10px 11px;
  border: 1px solid var(--border-soft);
  border-radius: 11px;
  background: var(--surface-sunken);
}

.account-picker__selection-copy { display: grid; gap: 1px; min-width: 0; }
.account-picker__selection-copy small { color: var(--text-muted); font-size: 9.5px; line-height: 1.3; }
.account-picker__selection-copy strong { color: var(--text); font-size: 11px; font-weight: 650; }

.account-picker__selection-auth {
  flex: none;
  color: var(--brand);
  font-size: 10px;
  font-weight: 600;
}

.account-picker__selection-desc {
  min-width: 0;
  margin-left: auto;
  overflow: hidden;
  color: var(--text-muted);
  font-size: 10.5px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 760px) {
  .account-picker__grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .account-picker__selection-desc { display: none; }
}
</style>
