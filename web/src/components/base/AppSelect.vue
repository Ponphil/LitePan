<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId, watch } from "vue";

interface Option {
  value: string | number | boolean;
  label: string;
  disabled?: boolean;
  tag?: string;
}

const props = withDefaults(
  defineProps<{
    modelValue: string | number | boolean | null;
    options: readonly Option[];
    placeholder?: string;
    disabled?: boolean;
    ariaLabel?: string;
  }>(),
  { placeholder: "请选择", disabled: false },
);
const emit = defineEmits<{ "update:modelValue": [string | number | boolean] }>();

const open = ref(false);
const triggerRef = ref<HTMLButtonElement | null>(null);
const menuRef = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});
const listId = useId();
const activeIndex = ref(-1);
const enabledIndices = computed(() => props.options.flatMap((option, index) => option.disabled ? [] : [index]));
const activeOptionId = computed(() => open.value && activeIndex.value >= 0 ? optionId(activeIndex.value) : undefined);

const selectedLabel = computed(
  () => props.options.find((o) => o.value === props.modelValue)?.label ?? "",
);

async function positionMenu() {
  await nextTick();
  await nextTick();
  const trigger = triggerRef.value;
  const menu = menuRef.value;
  if (!trigger || !menu) return;
  const rect = trigger.getBoundingClientRect();
  const menuH = menu.offsetHeight;
  const gap = 4;
  let top = rect.bottom + gap;
  if (top + menuH > window.innerHeight - 8) {
    top = Math.max(8, rect.top - menuH - gap);
  }
  menuStyle.value = {
    top: `${top}px`,
    left: `${rect.left}px`,
    width: `${rect.width}px`,
  };
}

function close() {
  open.value = false;
}

function optionId(index: number) {
  return `${listId}-${index}`;
}

function openMenu(fromEnd = false) {
  const enabled = enabledIndices.value;
  activeIndex.value = enabled.find((index) => props.options[index]?.value === props.modelValue)
    ?? (fromEnd ? enabled.at(-1) : enabled[0]) ?? -1;
  open.value = true;
}

function toggle() {
  if (props.disabled) return;
  if (open.value) close();
  else openMenu();
}

function choose(opt: Option) {
  if (opt.disabled) return;
  close();
  triggerRef.value?.focus({ preventScroll: true });
  emit("update:modelValue", opt.value);
}

function moveActive(step: -1 | 1) {
  if (!open.value) {
    openMenu(step === -1);
    return;
  }
  const enabled = enabledIndices.value;
  const position = enabled.indexOf(activeIndex.value);
  activeIndex.value = enabled[Math.max(0, Math.min(enabled.length - 1, position + step))] ?? -1;
}

function onTriggerKeydown(event: KeyboardEvent) {
  switch (event.key) {
    case "ArrowDown":
    case "ArrowUp":
      event.preventDefault();
      moveActive(event.key === "ArrowUp" ? -1 : 1);
      break;
    case "Home":
    case "End":
      if (!open.value) return;
      event.preventDefault();
      activeIndex.value = (event.key === "End" ? enabledIndices.value.at(-1) : enabledIndices.value[0]) ?? -1;
      break;
    case "Enter":
    case " ": {
      event.preventDefault();
      const option = props.options[activeIndex.value];
      if (!open.value) openMenu();
      else if (option) choose(option);
      break;
    }
    case "Escape":
      if (!open.value) return;
      event.preventDefault();
      event.stopPropagation();
      close();
      break;
    case "Tab":
      close();
      break;
  }
}

function onScrollOrResize() {
  if (open.value) void positionMenu();
}

watch(open, (v) => {
  if (v) void positionMenu();
});
watch(activeOptionId, (id) => {
  const menu = menuRef.value;
  const option = id ? document.getElementById(id) : null;
  if (!menu || !option) return;
  const top = option.offsetTop;
  const bottom = top + option.offsetHeight;
  if (top < menu.scrollTop) menu.scrollTop = top;
  else if (bottom > menu.scrollTop + menu.clientHeight) menu.scrollTop = bottom - menu.clientHeight;
}, { flush: "post" });

onMounted(() => {
  window.addEventListener("scroll", onScrollOrResize, true);
  window.addEventListener("resize", onScrollOrResize);
});
onUnmounted(() => {
  window.removeEventListener("scroll", onScrollOrResize, true);
  window.removeEventListener("resize", onScrollOrResize);
});
</script>

<template>
  <div class="select" :class="{ 'select--disabled': disabled, 'select--open': open }">
    <button
      ref="triggerRef"
      type="button"
      class="select__trigger"
      :disabled="disabled"
      role="combobox"
      :aria-label="ariaLabel"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-controls="open ? listId : undefined"
      :aria-activedescendant="activeOptionId"
      @click="toggle"
      @keydown="onTriggerKeydown"
    >
      <span :class="{ select__placeholder: !selectedLabel }">
        {{ selectedLabel || placeholder }}
      </span>
      <span class="select__arrow" :class="{ 'select__arrow--open': open }">▾</span>
    </button>

    <Teleport to="body">
      <template v-if="open">
        <div class="select__backdrop" @click="close" />
        <ul :id="listId" ref="menuRef" class="select__menu" role="listbox" :aria-label="ariaLabel || placeholder" :style="menuStyle">
          <li
            v-for="(opt, index) in options"
            :id="optionId(index)"
            :key="String(opt.value)"
            role="option"
            :aria-selected="opt.value === modelValue"
            :aria-disabled="opt.disabled || undefined"
            class="select__option"
            :class="{
              'select__option--active': opt.value === modelValue,
              'select__option--focused': index === activeIndex,
              'select__option--disabled': opt.disabled,
            }"
            @mousedown.prevent
            @click="choose(opt)"
          >
            <span class="select__option-row">
              <span>{{ opt.label }}</span>
              <span v-if="opt.tag" class="select__option-tag">{{ opt.tag }}</span>
            </span>
          </li>
          <li v-if="!options.length" class="select__empty" role="presentation">无可选项</li>
        </ul>
      </template>
    </Teleport>
  </div>
</template>

<style scoped>
.select {
  position: relative;
  width: 100%;
  min-width: 0;
}
.select__trigger {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  color: var(--text);
  transition: var(--transition);
}
.select__trigger:hover:not(:disabled) {
  border-color: var(--brand);
}
.select--open .select__trigger {
  border-color: var(--brand);
  box-shadow: 0 0 0 2px rgba(76, 116, 223, 0.12);
}
.select--disabled .select__trigger {
  opacity: 0.55;
  cursor: not-allowed;
}
.select__placeholder {
  color: var(--text-muted);
}
.select__arrow {
  color: var(--text-muted);
  transition: transform var(--transition);
}
.select__arrow--open {
  transform: rotate(180deg);
}
</style>

<style>
.select__backdrop {
  position: fixed;
  inset: 0;
  z-index: var(--z-popover);
}
.select__menu {
  position: fixed;
  z-index: calc(var(--z-popover) + 1);
  margin: 0;
  list-style: none;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  box-shadow: var(--shadow-pop);
  max-height: 260px;
  overflow-y: auto;
  padding: 4px;
  box-sizing: border-box;
}
.select__option {
  padding: 8px 12px;
  border-radius: var(--radius-xs);
  cursor: pointer;
  font-size: 14px;
  color: var(--text);
}
.select__option-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.select__option:hover, .select__option--focused {
  background: var(--border-soft);
}
.select__option--active {
  color: var(--brand);
  font-weight: 600;
}
.select__option--disabled {
  color: var(--text-muted);
  cursor: not-allowed;
}
.select__option--disabled:hover {
  background: transparent;
}
.select__option-tag {
  flex-shrink: 0;
  font-size: 11px;
  font-weight: 500;
  padding: 1px 7px;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--warning) 14%, var(--surface));
  color: #b45309;
}
.select__empty {
  padding: 8px 12px;
  color: var(--text-muted);
}
</style>
