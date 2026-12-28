<script setup lang="ts">
import type { ProviderType } from "./types";

withDefaults(
  defineProps<{
    type: ProviderType | string;
    size?: "sm" | "md" | "lg";
  }>(),
  { size: "md" },
);
</script>

<template>
  <span class="pi-wrap" :class="[`pi-${type}`, `pi-${size}`]" aria-hidden="true">
    <!-- Telegram -->
    <svg v-if="type === 'telegram'" viewBox="0 0 24 24" fill="none">
      <path
        d="M20.665 3.717 2.935 10.554c-1.21.486-1.203 1.161-.222 1.462l4.552 1.42 10.532-6.645c.498-.303.953-.14.579.192l-8.533 7.701-.314 4.692c.46 0 .663-.211.921-.46l2.211-2.15 4.599 3.397c.848.467 1.457.227 1.668-.785l3.019-14.228c.309-1.239-.473-1.8-1.282-1.434Z"
        fill="currentColor"
      />
    </svg>

    <!-- Bark -->
    <svg v-else-if="type === 'bark'" viewBox="0 0 24 24" fill="none">
      <path
        d="M12 3.25a6 6 0 0 0-6 6v3.35c0 .7-.25 1.38-.71 1.91l-.97 1.12a.9.9 0 0 0 .68 1.49h14a.9.9 0 0 0 .68-1.49l-.97-1.12a2.9 2.9 0 0 1-.71-1.91V9.25a6 6 0 0 0-6-6Z"
        fill="currentColor"
      />
      <path
        d="M9.6 18.6a2.5 2.5 0 0 0 4.8 0"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
      />
      <circle cx="18" cy="5.8" r="2.2" fill="#FFF3C4" />
    </svg>

    <!-- 企业微信 -->
    <svg v-else-if="type === 'wecom'" viewBox="0 0 24 24" fill="none">
      <path
        d="M9.8 4.2c-3.87 0-7 2.58-7 5.76 0 1.73.94 3.28 2.42 4.34l-.62 2.26 2.45-1.22c.86.25 1.78.39 2.75.39.32 0 .64-.02.95-.05a5.28 5.28 0 0 1-.25-1.6c0-3.13 2.78-5.67 6.2-5.67.17 0 .34.01.51.02C16.58 6.02 13.5 4.2 9.8 4.2Z"
        fill="currentColor"
      />
      <path
        d="M16.7 9.7c-2.76 0-5 1.9-5 4.25s2.24 4.25 5 4.25c.69 0 1.35-.12 1.95-.33l1.82.9-.45-1.67c1.03-.77 1.68-1.89 1.68-3.15 0-2.35-2.24-4.25-5-4.25Z"
        fill="currentColor"
        fill-opacity="0.88"
      />
      <circle cx="7.4" cy="8.9" r="1" fill="#fff" />
      <circle cx="11.6" cy="8.9" r="1" fill="#fff" />
      <circle cx="15" cy="13.7" r=".85" fill="#fff" />
      <circle cx="18.3" cy="13.7" r=".85" fill="#fff" />
    </svg>

    <!-- 飞书 -->
    <svg v-else-if="type === 'feishu'" viewBox="0 0 24 24" fill="none">
      <path
        d="M4.2 5.4c3.9.6 7.5 2.7 9.9 5.9l5.7-2.6c-.9 4.8-4.7 8.8-9.8 9.9-2.2.5-4.5.2-6.5-.8l3.7-3.4c-.9-2.8-1.9-5.8-3-9Z"
        fill="currentColor"
      />
      <path
        d="M9.6 13.6c2.6-.2 5.4-1.3 8.1-3.4-1.5 3.6-4.5 6.3-8.5 7.2l.4-3.8Z"
        fill="#A7F3D0"
        fill-opacity="0.85"
      />
    </svg>

    <!-- Webhook -->
    <svg v-else viewBox="0 0 24 24" fill="none">
      <circle cx="12" cy="6.2" r="2.6" stroke="currentColor" stroke-width="2" />
      <circle cx="6.5" cy="16.8" r="2.6" stroke="currentColor" stroke-width="2" />
      <circle cx="17.5" cy="16.8" r="2.6" stroke="currentColor" stroke-width="2" />
      <path
        d="M10.7 8.5 7.8 14.5M13.3 8.5l2.9 6M9.1 16.8h5.8"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
      />
    </svg>
  </span>
</template>

<style scoped>
.pi-wrap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  color: #fff;
  box-shadow: 0 2px 5px rgba(35, 45, 80, 0.1);
}

.pi-lg {
  width: 50px;
  height: 50px;
  border-radius: var(--radius-card);
}

.pi-lg svg {
  width: 27px;
  height: 27px;
}

.pi-md {
  width: 46px;
  height: 46px;
  border-radius: var(--radius-card);
}

.pi-md svg {
  width: 24px;
  height: 24px;
}

.pi-sm {
  width: 28px;
  height: 28px;
  border-radius: var(--radius-sm);
  box-shadow: none;
}

.pi-sm svg {
  width: 16px;
  height: 16px;
}

.pi-telegram {
  background: linear-gradient(145deg, #4ab8eb 0%, #2e9ad6 100%);
}

.pi-bark {
  background: linear-gradient(145deg, #f0787b 0%, #da565a 100%);
}

.pi-wecom {
  background: linear-gradient(145deg, #559ff5 0%, #377ad7 100%);
}

.pi-feishu {
  background: linear-gradient(145deg, #4dc2ba 0%, #2c9da0 100%);
}

.pi-webhook {
  background: linear-gradient(145deg, #8589e9 0%, #5d65ca 100%);
}
</style>
