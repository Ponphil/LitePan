let seq = 0;
type Pending = { resolve: (value: unknown) => void; reject: (reason: Error) => void };
const pending = new Map<number, Pending>();

window.addEventListener("message", (event) => {
  if (event.source !== window.parent || event.origin !== window.location.origin) return;
  const message = event.data;
  if (message?.type !== "litepan:reply" || typeof message.id !== "number") return;
  const entry = pending.get(message.id);
  if (!entry) return;
  pending.delete(message.id);
  if (message.ok) entry.resolve(message.data);
  else entry.reject(new Error(typeof message.error === "string" ? message.error : "请求失败"));
});

function post(message: Record<string, unknown>) {
  if (window.parent === window) return;
  window.parent.postMessage(message, window.location.origin);
}

function request<T>(message: Record<string, unknown>): Promise<T> {
  if (window.parent === window) return Promise.reject(new Error("只能在 LitePan 插件界面中运行"));
  const id = ++seq;
  return new Promise<T>((resolve, reject) => {
    pending.set(id, { resolve: (value) => resolve(value as T), reject });
    post({ ...message, id });
  });
}

export function requestHostAPI<T = unknown>(path: string, method: "GET" | "POST" = "GET", body?: unknown): Promise<T> {
  const message: Record<string, unknown> = { type: "litepan:api", path, method };
  if (body !== undefined) message.body = body;
  return request<T>(message);
}

export interface HostToolResult<T = unknown> {
  ok: boolean;
  title?: string;
  summary?: string;
  items?: { label: string; value: string; tone?: string }[];
  notes?: string[];
  data?: T;
}

export function requestHostTool<T = unknown>(tool: string, input: Record<string, unknown> = {}) {
  return request<HostToolResult<T>>({ type: "litepan:tool", tool, input });
}

export interface FilePick {
  accountId: number;
  accountName: string;
  parentId: string;
  path: string;
  file: { id: string; name: string; size?: number; is_dir?: boolean };
}

export interface HostFileSelection {
  tool: string;
  account_id: number;
  files: { id: string; name: string; size: number; is_dir: boolean }[];
}

export interface HostContext {
  selection?: HostFileSelection;
  virtual_media?: { active_accounts: number; total_accounts: number };
  plugin_proxy?: HostPluginProxy;
}

export interface HostPluginProxy {
  supported: boolean;
  use_global_proxy: boolean;
  global_proxy_ready: boolean;
}

export function pickFile(options: { accountId?: number | null; initialPath: string; title?: string }) {
  return request<FilePick | null>({ type: "litepan:pick-file", ...options });
}

export function requestHostContext() {
  return request<HostContext>({ type: "litepan:context" });
}

export function setHostPluginProxy(enabled: boolean) {
  return request<HostPluginProxy>({ type: "litepan:set-plugin-proxy", enabled });
}

export function hostConfirm(options: {
  title: string;
  message: string;
  confirmText: string;
  cancelText?: string;
  danger: boolean;
}) {
  return request<boolean>({ type: "litepan:confirm", options });
}

export function hostToast(kind: "success" | "error" | "info" | "warning", message: string) {
  post({ type: "litepan:toast", kind, message });
}

export function setHostBusy(busy: boolean) {
  post({ type: "litepan:busy", busy });
}

export function notifyHostHeight(height: number) {
  post({ type: "litepan:resize", height });
}

export function notifyHostReady(height: number) {
  post({ type: "litepan:ready", height });
}

export function requestHostClose() {
  post({ type: "litepan:close" });
}
