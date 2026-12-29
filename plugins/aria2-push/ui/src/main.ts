import { createApp } from "vue";
import "@/styles/tokens.css";
import "@/styles/base.css";
import "@/styles/buttons.css";
import "@/styles/skins/brutal.css";
import AriaPage from "./AriaPage.vue";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "dark" ? "dark" : "light";
document.documentElement.dataset.skin = params.get("skin") === "brutal" ? "brutal" : "default";

createApp(AriaPage).mount("#app");
