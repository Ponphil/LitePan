import "@/styles/tokens.css";
import "@/styles/base.css";
import "@/styles/buttons.css";
import "@/styles/skins/brutal.css";
import "./page.css";
import { hostToast, notifyHostHeight, notifyHostReady, pickFile, requestHostAPI, requestHostTool, setHostBusy, type FilePick, type HostToolResult } from "../../../internal/bridge";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "dark" ? "dark" : "light";
document.documentElement.dataset.skin = params.get("skin") === "brutal" ? "brutal" : "default";

function byId<T extends HTMLElement>(id: string): T {
  const node = document.getElementById(id);
  if (!node) throw new Error(`找不到界面元素：${id}`);
  return node as T;
}

const pickButton = byId<HTMLButtonElement>("file-picker");
const fileLabel = byId<HTMLSpanElement>("file-label");
const fileAction = byId<HTMLSpanElement>("file-action");
const userAgent = byId<HTMLInputElement>("user-agent");
const errorBox = byId<HTMLParagraphElement>("error");
const resultBox = byId<HTMLElement>("result");
const resultTitle = byId<HTMLElement>("result-title");
const resultStamp = byId<HTMLElement>("result-stamp");
const resultStampMain = byId<HTMLElement>("result-stamp-main");
const resultStampSub = byId<HTMLElement>("result-stamp-sub");
const resultItems = byId<HTMLDListElement>("result-items");
const resultNotes = byId<HTMLUListElement>("result-notes");
const runButton = byId<HTMLButtonElement>("run-button");

let selection: FilePick | null = null;
let running = false;
let readySent = false;
let defaultUserAgent = "";
let userAgentLoading = false;
let userAgentSeq = 0;

interface PlaybackDescription {
  default_user_agent?: string;
}

function errorMessage(error: unknown, fallback: string) {
  return error instanceof Error && error.message ? error.message : fallback;
}

function showError(message: string) {
  errorBox.textContent = message;
  errorBox.hidden = message === "";
  scheduleHeightReport();
}

function updateControls() {
  pickButton.disabled = running || userAgentLoading;
  userAgent.disabled = running || userAgentLoading || !selection;
  runButton.disabled = running || userAgentLoading || !selection;
}

function setRunning(value: boolean) {
  running = value;
  runButton.textContent = value ? "诊断中…" : "开始诊断";
  updateControls();
  setHostBusy(value);
}

async function loadDefaultUserAgent(picked: FilePick) {
  const seq = ++userAgentSeq;
  userAgentLoading = true;
  defaultUserAgent = "";
  userAgent.value = "";
  userAgent.placeholder = "正在读取默认 UA…";
  updateControls();
  try {
    const description = await requestHostAPI<PlaybackDescription>("/api/open/v1/playback/describe", "POST", {
      account_id: picked.accountId,
      file_id: picked.file.id,
    });
    if (seq !== userAgentSeq) return;
    defaultUserAgent = (description.default_user_agent || "").trim() || navigator.userAgent;
    userAgent.value = defaultUserAgent;
  } catch (error) {
    if (seq !== userAgentSeq) return;
    defaultUserAgent = navigator.userAgent;
    userAgent.value = defaultUserAgent;
    hostToast("warning", "读取默认 User-Agent 失败，已使用浏览器 UA");
  } finally {
    if (seq === userAgentSeq) {
      userAgentLoading = false;
      userAgent.placeholder = "可修改后重新诊断";
      updateControls();
      scheduleHeightReport();
    }
  }
}

function scheduleHeightReport() {
  if (window.parent === window) return;
  requestAnimationFrame(() => {
    const app = document.getElementById("app");
    const height = Math.ceil(app?.getBoundingClientRect().height || document.documentElement.scrollHeight || 0);
    if (height > 0) {
      notifyHostHeight(height);
      if (!readySent) { readySent = true; notifyHostReady(height); }
    }
  });
}

function renderResult(result: HostToolResult) {
  resultBox.hidden = false;
  resultBox.classList.toggle("pd-result--ok", result.ok);
  resultTitle.textContent = result.title || "播放诊断";
  const summary = (result.summary || "").trim();
  const [stampMain, ...stampRest] = summary.split(/\s*·\s*/);
  resultStamp.hidden = summary === "";
  resultStamp.dataset.state = result.ok ? "success" : "failure";
  resultStamp.title = summary;
  resultStampMain.textContent = stampMain || summary;
  resultStampSub.textContent = stampRest.join(" · ");
  resultStampSub.hidden = stampRest.length === 0;

  resultItems.replaceChildren();
  const items = Array.isArray(result.items) ? result.items : [];
  resultItems.hidden = items.length === 0;
  for (const item of items) {
    const term = document.createElement("dt");
    term.textContent = item.label;
    const description = document.createElement("dd");
    description.textContent = item.value;
    if (item.tone === "success" || item.tone === "error" || item.tone === "warning" || item.tone === "muted") {
      description.classList.add(`pd-tone--${item.tone}`);
    }
    resultItems.append(term, description);
  }

  resultNotes.replaceChildren();
  const notes = Array.isArray(result.notes) ? result.notes : [];
  resultNotes.hidden = notes.length === 0;
  for (const note of notes) {
    const li = document.createElement("li");
    li.textContent = note;
    resultNotes.append(li);
  }
  scheduleHeightReport();
}

pickButton.addEventListener("click", async () => {
  if (running) return;
  try {
    showError("");
    const picked = await pickFile({
      title: "选择媒体文件",
      initialPath: selection?.path ?? "",
      ...(selection?.accountId && Number.isFinite(selection.accountId) ? { accountId: selection.accountId } : {}),
    });
    if (!picked || !picked.file?.id) return;
    selection = picked;
    const accountName = picked.accountName || "网盘";
    const label = `${accountName} / ${picked.file.name}`;
    fileLabel.textContent = label;
    fileLabel.classList.add("pd-file__label--selected");
    fileAction.textContent = "重新选择";
    pickButton.title = label;
    resultBox.hidden = true;
    resultItems.replaceChildren();
    resultNotes.replaceChildren();
    await loadDefaultUserAgent(picked);
    scheduleHeightReport();
  } catch (error) {
    showError(errorMessage(error, "打开文件选择器失败"));
  }
});

runButton.addEventListener("click", async () => {
  if (running) return;
  if (!selection) {
    showError("请选择网盘账号与文件");
    return;
  }
  showError("");
  const typedUserAgent = userAgent.value.trim();
  const effectiveUserAgent = typedUserAgent || defaultUserAgent || navigator.userAgent;
  setRunning(true);
  resultBox.hidden = true;
  try {
    const result = await requestHostTool("playback-diagnosis", {
      account_id: selection.accountId,
      file_id: selection.file.id,
      user_agent: effectiveUserAgent,
      override_user_agent: typedUserAgent !== "" && typedUserAgent !== defaultUserAgent,
    });
    renderResult(result);
  } catch (error) {
    hostToast("error", errorMessage(error, "诊断失败"));
  } finally {
    setRunning(false);
    scheduleHeightReport();
  }
});

userAgent.placeholder = "选择文件后显示默认 UA";
updateControls();
new ResizeObserver(scheduleHeightReport).observe(byId("app"));
window.addEventListener("resize", scheduleHeightReport);
scheduleHeightReport();
