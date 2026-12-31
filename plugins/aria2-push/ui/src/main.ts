import { createApp } from "vue";
import "@/styles/tokens.css";
import "@/styles/base.css";
import AriaPage from "./AriaPage.vue";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "dark" ? "dark" : "light";

createApp(AriaPage).mount("#app");
