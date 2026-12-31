<script setup lang="ts">
import { defineAsyncComponent, reactive, ref, watchEffect } from "vue";
import { useRoute } from "vue-router";
import AppTabBar from "@/components/base/AppTabBar.vue";
import { useSectionTabRoute } from "@/composables/useSectionTabRoute";
import { getAdminPageTabs } from "@/config/adminMenu";

const CrossDrivePlainTransfer = defineAsyncComponent(
  () => import("@/components/admin/CrossDrivePlainTransfer.vue"),
);
const CrossDriveTransfer = defineAsyncComponent(
  () => import("@/components/admin/CrossDriveTransfer.vue"),
);

const PLAIN_TAB = "plain";
const RAPID_TAB = "rapid";

const tabs = getAdminPageTabs("cross-transfer");

const { activeTab, setActiveTab } = useSectionTabRoute(PLAIN_TAB, [PLAIN_TAB, RAPID_TAB]);
const route = useRoute();
const tabsVisited = reactive<Record<string, boolean>>({});
watchEffect(() => {
  // 页面由 KeepAlive 保留，离开时其他页面的 tab 变化不应触发首次加载。
  if (route.query.page === "cross-transfer") tabsVisited[activeTab.value] = true;
});

const rapidViewRef = ref<{ openMatrix: () => void; hasRoute: boolean; routeBusy: boolean } | null>(null);
</script>

<template>
  <div class="cross-transfer-page">
    <AppTabBar :tabs="tabs" :model-value="activeTab" @update:model-value="setActiveTab">
      <template v-if="activeTab === RAPID_TAB" #actions>
        <button
          v-if="rapidViewRef?.hasRoute"
          type="button"
          class="rapid-route-action"
          :disabled="Boolean(rapidViewRef?.routeBusy)"
          aria-label="更换线路"
          aria-haspopup="dialog"
          title="更换线路"
          @click="rapidViewRef?.openMatrix()"
        >
          <span class="rapid-route-action__glyph">
            <span class="rapid-route-action__orbit" aria-hidden="true" />
            <svg class="rapid-route-action__icon" viewBox="0 0 24 24" aria-hidden="true">
              <circle cx="5.5" cy="6" r="2.2" />
              <circle cx="18.5" cy="18" r="2.2" />
              <path d="M5.5 8.2c0 4.2 13 3.4 13 7.6" />
            </svg>
          </span>
          <span class="rapid-route-action__label">更换线路</span>
        </button>
      </template>
    </AppTabBar>
    <div v-show="activeTab === PLAIN_TAB" class="ctp-pane">
      <CrossDrivePlainTransfer v-if="tabsVisited[PLAIN_TAB]" />
    </div>
    <div v-show="activeTab === RAPID_TAB" class="ctp-pane">
      <CrossDriveTransfer v-if="tabsVisited[RAPID_TAB]" ref="rapidViewRef" />
    </div>
  </div>
</template>

<style scoped>
/* TabBar 自带 margin-bottom:18px（AppTabBar），容器不再叠加间距，与任务管理等页面一致。 */
.cross-transfer-page {
  display: flex;
  flex-direction: column;
  height: calc(100dvh - var(--admin-chrome-h, 44px) - 48px);
  min-height: 560px;
}

.ctp-pane {
  flex: 1;
  min-height: 0;
}

.rapid-route-action {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  flex: 0 0 auto;
  width: 116px;
  height: 36px;
  padding: 0 11px 0 7px;
  overflow: hidden;
  border: 1px solid color-mix(in srgb, var(--text-muted) 26%, transparent);
  border-radius: 999px;
  background: color-mix(in srgb, var(--text-muted) 4%, var(--bg));
  color: var(--text-muted);
  font: inherit;
  cursor: pointer;
  transition:
    border-color 0.2s ease,
    background 0.2s ease;
}

.rapid-route-action:not(:disabled):hover {
  border-color: color-mix(in srgb, var(--text-muted) 40%, transparent);
  background: var(--surface-sunken);
  color: var(--brand);
}

.rapid-route-action:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 2px;
}

.rapid-route-action:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.rapid-route-action__glyph {
  position: relative;
  display: grid;
  place-items: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--brand) 12%, transparent);
}

.rapid-route-action__label {
  font-size: 13px;
  font-weight: 550;
  letter-spacing: 0.01em;
  white-space: nowrap;
}

.rapid-route-action__icon {
  position: relative;
  z-index: 1;
  width: 15px;
  height: 15px;
  fill: none;
  stroke: var(--brand);
  stroke-width: 1.8;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.rapid-route-action__orbit {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  pointer-events: none;
  animation: rapid-route-orbit 2s linear infinite;
}

.rapid-route-action__orbit::before {
  content: "";
  position: absolute;
  inset: 0;
  border-radius: 50%;
  background: conic-gradient(
    from 0deg,
    color-mix(in srgb, var(--brand) 55%, white) 0deg,
    var(--brand) 28deg,
    color-mix(in srgb, var(--brand) 60%, transparent) 95deg,
    transparent 205deg 360deg
  );
  -webkit-mask: radial-gradient(farthest-side, transparent calc(100% - 2.5px), #000 calc(100% - 2px));
  mask: radial-gradient(farthest-side, transparent calc(100% - 2.5px), #000 calc(100% - 2px));
  filter: drop-shadow(0 0 2px color-mix(in srgb, var(--brand) 35%, transparent));
}

.rapid-route-action__orbit::after {
  content: "";
  position: absolute;
  top: 0;
  left: 50%;
  width: 4px;
  height: 4px;
  margin-left: -2px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--brand) 60%, white);
  box-shadow: 0 0 5px color-mix(in srgb, var(--brand) 55%, transparent);
}

.rapid-route-action:not(:disabled):hover .rapid-route-action__orbit {
  animation-duration: 1.35s;
}

.rapid-route-action:disabled .rapid-route-action__orbit {
  animation-duration: 4.5s;
}

@keyframes rapid-route-orbit {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 1080px) {
  .cross-transfer-page {
    height: auto;
    min-height: 0;
  }

  .ctp-pane {
    height: auto;
  }
}

@media (prefers-reduced-motion: reduce) {
  .rapid-route-action__orbit {
    animation: none;
  }
}
</style>
