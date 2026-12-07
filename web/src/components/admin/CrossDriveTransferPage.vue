<script setup lang="ts">
import { defineAsyncComponent, ref } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import SectionTabBar from "@/components/admin/SectionTabBar.vue";
import { useSectionTabRoute } from "@/composables/useSectionTabRoute";
import { getAdminPageTabs } from "@/config/adminMenu";

// 普传视图（默认）：先下载后上传的整目录搬家。
const CrossDrivePlainTransfer = defineAsyncComponent(
  () => import("@/components/admin/CrossDrivePlainTransfer.vue"),
);
// 秒传视图：沿用原「跨盘秒传」完整交互（scan/probe/execute + 兜底 relay），
// 懒加载避免普传首屏拉取大组件；v-show 保活两边的状态。
const CrossDriveTransfer = defineAsyncComponent(
  () => import("@/components/admin/CrossDriveTransfer.vue"),
);

const PLAIN_TAB = "plain";
const RAPID_TAB = "rapid";

const tabs = getAdminPageTabs("cross-transfer");

const { activeTab, setActiveTab } = useSectionTabRoute(PLAIN_TAB, [PLAIN_TAB, RAPID_TAB]);

// 秒传子组件实例：用于调用其矩阵弹层
const rapidViewRef = ref<{ openMatrix: () => void; hasRoute: boolean; routeBusy: boolean } | null>(null);
function openRapidMatrix() {
  rapidViewRef.value?.openMatrix?.();
}
</script>

<template>
  <div class="cross-transfer-page">
    <SectionTabBar :tabs="tabs" :model-value="activeTab" @update:model-value="setActiveTab">
      <template #actions>
        <AppButton
          v-if="activeTab === RAPID_TAB && rapidViewRef?.hasRoute"
          type="button"
          variant="primary"
          :disabled="!rapidViewRef || rapidViewRef.routeBusy"
          @click="openRapidMatrix"
        >
          {{ rapidViewRef?.hasRoute ? "更换线路" : "线路选择" }}
        </AppButton>
      </template>
    </SectionTabBar>
    <div v-show="activeTab === PLAIN_TAB" class="ctp-pane">
      <CrossDrivePlainTransfer />
    </div>
    <div v-show="activeTab === RAPID_TAB" class="ctp-pane">
      <CrossDriveTransfer ref="rapidViewRef" />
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

@media (max-width: 1080px) {
  .cross-transfer-page {
    height: auto;
    min-height: 0;
  }

  .ctp-pane {
    height: auto;
  }
}
</style>
