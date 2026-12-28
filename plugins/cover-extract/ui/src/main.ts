import { createApp } from "vue";
import "@/styles/tokens.css";
import "@/styles/base.css";
import "@/styles/buttons.css";
import "./page.css";
import CoverExtractPage from "./CoverExtractPage.vue";
import { notifyHostHeight, notifyHostReady } from "../../../internal/bridge";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "dark" ? "dark" : "light";
document.documentElement.dataset.skin = params.get("skin") === "brutal" ? "brutal" : "default";

function setHostViewportHeight(height: number) {
  if (!Number.isFinite(height) || height <= 0) return;
  document.documentElement.style.setProperty("--host-vh", `${height}px`);
}

try {
  setHostViewportHeight(window.parent !== window ? window.parent.innerHeight : window.innerHeight);
} catch {
  setHostViewportHeight(window.innerHeight);
}
window.addEventListener("message", (event) => {
  const data = event.data as { type?: string; height?: unknown } | null;
  if (data?.type === "litepan:viewport") setHostViewportHeight(Number(data.height));
});

createApp(CoverExtractPage).mount("#app");
// 全屏界面挂载完成后通知宿主可以撤掉加载遮罩。
requestAnimationFrame(() => {
  const height = document.documentElement.scrollHeight;
  notifyHostHeight(height);
  notifyHostReady(height);
});
