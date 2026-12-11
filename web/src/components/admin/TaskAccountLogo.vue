<script setup lang="ts">
import { computed } from "vue";
import type { Account } from "@/api/types";

const props = defineProps<{ account?: Account | null }>();

const alt = computed(() => props.account?.driver_card_name || props.account?.name || "网盘");
const fallback = computed(() => {
  const cardName = String(props.account?.driver_card_name || "").trim();
  if (cardName) return cardName.slice(0, 2);
  const driverType = String(props.account?.driver_type || "").trim();
  return driverType ? driverType.slice(0, 2).toUpperCase() : "盘";
});
const fallbackColor = computed(() => props.account?.driver_card_color || "#6366f1");
</script>

<template>
  <span class="task-account-logo" :style="{ '--driver-color': fallbackColor }">
    <img
      v-if="account?.driver_card_logo"
      :src="account.driver_card_logo"
      :alt="alt"
      class="task-account-logo__img"
    />
    <span v-else class="task-account-logo__text">{{ fallback }}</span>
  </span>
</template>

<style scoped>
.task-account-logo {
  display: block;
  width: 100%;
  height: 100%;
  overflow: hidden;
  border-radius: 7px;
  background: var(--surface);
}

.task-account-logo__img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: contain;
  border-radius: 7px;
  background: var(--surface);
}

.task-account-logo__text {
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  background: var(--driver-color);
  color: #fff;
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
}
</style>
