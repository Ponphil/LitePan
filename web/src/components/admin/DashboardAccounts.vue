<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { modes, states, type dashboardAccounts } from "./dashboardOverview";

type Drives = ReturnType<typeof dashboardAccounts>;
const props = defineProps<{ accounts: Drives }>();
const header = ref<HTMLElement>();
const expanded = ref(false);
const capacity = ref(2);
let observer: ResizeObserver;
onMounted(() => {
  observer = new ResizeObserver(([entry]) => {
    const width = entry.contentRect.width;
    // 按实际内容宽度计算，收起侧栏时也会更新。每格至少 88px，间距 10px。
    capacity.value = width < 360 ? 2 : Math.min(9, Math.floor((width + 10) / 98));
  });
  observer.observe(header.value!);
});
onUnmounted(() => observer.disconnect());

const wide = computed(() => props.accounts.length > 2 && capacity.value > 2 && props.accounts[0].isDefault);
const columns = computed(() => Math.min(capacity.value, props.accounts.length + Number(wide.value)));
const limit = computed(() => columns.value - Number(wide.value));
const visible = computed(() => expanded.value ? props.accounts : props.accounts.slice(0, limit.value));
</script>

<template>
  <section class="storage" aria-label="存储账号" :class="{ single: accounts.length === 1 }">
    <header ref="header">
      <h2>存储账号</h2>
      <button v-if="accounts.length > limit" type="button" class="expand" :aria-expanded="expanded"
        aria-controls="dashboard-accounts" @click="expanded = !expanded">
        {{ expanded ? "收起" : `展开其余 ${accounts.length - limit} 个` }}
        <SvgIcon :name="expanded ? 'chevron-up' : 'chevron-down'" :size="11" />
      </button>
    </header>
    <div v-if="accounts.length" id="dashboard-accounts" class="accounts" :class="{ wide }" :style="{ '--cols': columns }">
      <div v-for="(a, index) in visible" :key="a.id" role="group" class="drive"
        :class="[a.isDefault ? 'prime' : 'ticket', 's-' + a.state]" :style="{ '--tint': a.color || 'var(--accent)' }"
        :aria-label="[a.isDefault && '默认账号', a.name, a.driver, states[a.state], modes[a.mode].label].filter(Boolean).join('，')">
        <template v-if="a.isDefault">
          <svg class="wave" aria-hidden="true" viewBox="0 0 400 150" preserveAspectRatio="none">
            <path v-for="(_, i) in 23" :key="i"
              :d="`M${95+i*6} 155 C${188+i*3} ${121-i*2} ${195-i*2} ${70-i*4} ${290+i*2} ${93-i*4} S339 ${55-i*4} 410 ${36-i*4}`" />
          </svg>
          <span class="caption"><SvgIcon name="hand-star-solid" :size="12" />默认账号</span>
        </template>
        <i v-else class="number" aria-hidden="true">{{ String(index + 1).padStart(2, "0") }}</i>
        <span class="drive-logo">
          <img v-if="a.logo" alt="" :src="a.logo" /><SvgIcon v-else name="hdd" size="80%" />
          <span class="drive-status" :title="states[a.state]" />
        </span>
        <span class="drive-name" :title="a.name">{{ a.name }}</span>
        <span class="drive-mode"><SvgIcon :name="modes[a.mode].icon" :class="'is-' + a.mode" :size="12" />{{ modes[a.mode].label }}</span>
      </div>
    </div>
    <RouterLink v-else class="empty" to="/admin?page=accounts"><SvgIcon name="hdd" />选择网盘并连接账号<SvgIcon name="chevron-right" :size="11" /></RouterLink>
  </section>
</template>

<style scoped>
.storage { padding: 0 var(--pad) var(--pad); }
header { display: flex; justify-content: space-between; align-items: center; padding: calc(var(--pad) - 4px) 0 14px; }
h2 { margin: 0; line-height: 28px; font-size: 18px; font-weight: 630; letter-spacing: -.025em; color: var(--ink); }
button { cursor: pointer; border: 0; background: none; color: inherit; font: inherit; padding: 0; }
button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
.empty, .expand { display: flex; align-items: center; gap: 6px; color: var(--muted); font-size: 12px; }
.empty { justify-content: center; min-height: 65px; font-size: 13px; }
.expand { min-height: 28px; }
.accounts { display: grid; grid-template-columns: repeat(var(--cols), minmax(0,1fr)); gap: 10px; grid-auto-rows: 118px; }
.drive {
  position: relative; isolation: isolate; container: drive / inline-size; overflow: hidden;
  display: grid; align-items: center; text-align: left; border-radius: 15px; color: var(--ink);
}
.ticket {
  grid-template-areas: "logo mode" "name name"; grid-template-columns: auto minmax(0,1fr);
  align-content: space-between; column-gap: 4px; padding: 16px min(8.5%,16px);
  background: linear-gradient(128deg,color-mix(in srgb,var(--tint) 6%,var(--surface-strong)),color-mix(in srgb,var(--tint) 10%,var(--surface-strong)));
}
.number {
  z-index: -1; position: absolute; right: 9px; bottom: -.15em; pointer-events: none;
  font: italic 730 clamp(78px,80cqw,148px)/.92 "Helvetica Neue",Arial,sans-serif;
  letter-spacing: -.1em; color: var(--tint); opacity: .11;
}
.drive-logo {
  grid-area: logo; position: relative; display: grid; place-items: center; color: var(--tint);
  width: var(--logo,35px); height: var(--logo,35px); border-radius: 27%; background: #fff;
}
.drive-logo img { width: 100%; height: 100%; border-radius: inherit; object-fit: contain; }
.drive-status {
  position: absolute; right: -2px; bottom: -2px; width: 10px; height: 10px;
  background: var(--state,var(--ok)); border-radius: 50%; box-shadow: 0 0 0 2px var(--surface-strong);
}
.s-expired { --state: var(--danger); }
.s-cooldown { --state: var(--warn); }
.s-off { --state: var(--faint); }
.s-off .drive-logo img { filter: grayscale(1); opacity: .63; }
.s-off .drive-name, .s-off .drive-mode { opacity: .62; }
.drive-name {
  grid-area: name; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  font-size: clamp(16px,16cqw,20px); font-weight: 660; line-height: 1.35; letter-spacing: -.025em;
}
.drive-mode {
  grid-area: mode; display: flex; align-items: center; gap: 3px; white-space: nowrap;
  color: var(--muted); font-size: clamp(11px,10cqw,13px); font-weight: 510;
}
.ticket .drive-mode { justify-self: end; }
.is-redirect { color: var(--direct); }
.is-proxy { color: var(--proxy); }
.wide .prime { grid-column: span 2; }
.prime {
  grid-template-areas: "caption logo" "name logo" "mode logo"; grid-template-columns: minmax(0,1fr) auto;
  align-content: center; gap: 4px 14px; padding: 0 clamp(14px,8.2%,30px);
  background: linear-gradient(114deg,#f0f6ff 15%,#e3f0ff 56%,#c9ebf6);
}
.wave { position: absolute; inset: 0; width: 100%; height: 100%; fill: none; stroke: #629bd5; stroke-width: .7; opacity: .28; z-index: -1; }
.caption { grid-area: caption; display: flex; align-items: center; gap: 5px; font-size: 11px; font-weight: 630; color: #4168b4; white-space: nowrap; }
.prime .drive-logo { --logo: clamp(36px,24cqw,58px); box-shadow: 0 8px 24px #20468823,0 0 0 5px #ffffff56; }
.prime .drive-name { letter-spacing: -.04em; font-weight: 700; font-size: clamp(17px,11cqw,26px); }
.prime .drive-mode { color: #39598b; font-size: 12px; }
.single .prime .drive-name { font-size: clamp(22px,8cqw,30px); }
[data-theme="dark"] .prime { background: linear-gradient(112deg,#233353,#153459 56%,#1c5262); }
[data-theme="dark"] .prime :is(.caption,.drive-mode) { color: #adcaf4; }
@container drive (max-width: 145px) {
  .prime .drive-logo { grid-area: auto; position: absolute; top: 16px; right: 12px; --logo: 27px; }
  .caption { font-size: 10px; margin-bottom: 14px; }
}
@container drive (max-width: 115px) {
  .ticket .drive-logo { --logo: 30px; }
}
@container drive (max-width: 100px) {
  .ticket .drive-mode .lp-svg-icon { display: none; }
  .ticket .drive-logo { --logo: clamp(23px,32cqw,27px); }
}
@container drive (min-width: 290px) {
  .ticket .drive-mode { justify-self: start; margin-left: 10px; }
  .number { right: 24px; }
}
@container shell-content (max-width: 570px) {
  .accounts { grid-auto-rows: 110px; }
  h2 { font-size: 15px; }
}
</style>
