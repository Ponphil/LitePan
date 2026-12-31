export type ThemePref = "light" | "dark" | "auto";

const KEY = "litepan_theme";
const THEME_ORDER: ThemePref[] = ["auto", "light", "dark"];

const THEME_LABELS: Record<ThemePref, string> = {
  auto: "跟随系统",
  light: "浅色主题",
  dark: "深色主题",
};

const darkMode = window.matchMedia("(prefers-color-scheme: dark)");

function applyTheme(pref: ThemePref): void {
  document.documentElement.dataset.theme = pref === "auto" ? (darkMode.matches ? "dark" : "light") : pref;
}

export function getThemeToggleTitle(pref: ThemePref): string {
  return `当前：${THEME_LABELS[pref]}，点击切换主题`;
}

export function getNextThemePref(pref: ThemePref): ThemePref {
  const index = THEME_ORDER.indexOf(pref);
  return THEME_ORDER[(index + 1) % THEME_ORDER.length] ?? "light";
}

export function getThemePref(): ThemePref {
  const value = localStorage.getItem(KEY);
  return value === "dark" || value === "auto" ? value : "light";
}

export function setThemePref(pref: ThemePref): void {
  localStorage.setItem(KEY, pref);
  applyTheme(pref);
}

export function initTheme(): void {
  applyTheme(getThemePref());
  darkMode.addEventListener("change", () => {
    if (getThemePref() === "auto") applyTheme("auto");
  });
}
