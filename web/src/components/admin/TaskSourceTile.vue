<script setup lang="ts">
import { computed } from "vue";
import { useAccountPathLabel } from "@/composables/useAccountPathLabel";
import { useAccountsStore } from "@/stores/accounts";
import TaskAccountLogo from "./TaskAccountLogo.vue";

const props = withDefaults(defineProps<{
  accountId: number;
  path: string;
  label?: string;
  placeholder?: string;
  showLeafOnly?: boolean;
  readonly?: boolean;
  ready?: boolean;
}>(), { label: "数据来源", placeholder: "选择账号及目录", ready: true });
const emit = defineEmits<{ pick: [] }>();
const store = useAccountsStore();
const account = computed(() => store.accounts.find((a) => a.id === props.accountId));
const { display, title } = useAccountPathLabel({
  accounts: () => store.accounts,
  accountId: () => props.accountId,
  path: () => props.path,
  showLeafOnly: props.showLeafOnly,
  ready: () => props.ready,
});
</script>

<template>
  <div class="task-tile task-tile--source" @click="!readonly && emit('pick')">
    <span class="task-tile__icon" aria-hidden="true">
      <TaskAccountLogo v-if="account" :account="account" />
      <svg v-else viewBox="0 0 16 16">
        <path d="M1.8 4.2h4l1.3 1.5h7.1v6.5c0 .6-.5 1.1-1.1 1.1H2.9c-.6 0-1.1-.5-1.1-1.1V4.2Z" />
        <path d="M1.8 4.2V3.1c0-.6.5-1.1 1.1-1.1h3.3l1.3 1.5h5.2c.6 0 1.1.5 1.1 1.1v1.1" />
      </svg>
    </span>
    <span class="task-tile__main">
      <span class="task-tile__label">{{ label }}</span>
      <button type="button" class="task-tile__source" :title="title" :disabled="readonly">
        {{ display || placeholder }}
      </button>
    </span>
    <button v-if="!readonly" type="button" class="task-tile__change">更改</button>
  </div>
</template>
