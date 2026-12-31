import { createApp } from "vue";
import "@/styles/tokens.css";
import "@/styles/base.css";
import "@/styles/buttons.css";
import "./page.css";
import NotifyPushPage from "./NotifyPushPage.vue";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "dark" ? "dark" : "light";

createApp(NotifyPushPage).mount("#app");
