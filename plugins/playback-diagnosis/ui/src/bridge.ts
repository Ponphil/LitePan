let seq = 0;
type Pending = { resolve: (value: unknown) => void; reject: (reason: Error) => void };
const pending = new Map<number, Pending>();

interface ReplyMessage {
  type?: unknown;
  id?: unknown;
  ok?: unknown;
  data?: unknown;
  error?: unknown;
}

window.addEventListener("message", (event) => {
  const message = event.data as ReplyMessage | null;
  if (!message || message.type !== "litepan:reply" || typeof message.id !== "number") return;
  const entry = pending.get(message.id);
  if (!entry) return;
  pending.delete(message.id);
  if (message.ok) entry.resolve(message.data);
  else entry.reject(new Error(typeof message.error === "string" ? message.error : "请求失败"));
});

function request<T>(message: Record<string, unknown>): Promise<T> {
  if (window.parent === window) return Promise.reject(new Error("只能在 LitePan 插件界面中运行"));
  const id = ++seq;
  return new Promise<T>((resolve, reject) => {
    pending.set(id, { resolve: resolve as (value: unknown) => void, reject });
    window.parent.postMessage({ ...message, id }, "*");
  });
}

export interface HostToolItem {
  label: string;
  value: string;
  tone?: string;
}

export interface HostToolResult {
  ok: boolean;
  title?: string;
  summary?: string;
  items?: HostToolItem[];
  notes?: string[];
}

export interface PickedFile {
  id: string;
  name: string;
  size?: number;
}

export interface FilePick {
  accountId: number;
  accountName?: string;
  file: PickedFile;
  parentId?: string;
  path?: string;
}

export function requestHostTool(input: Record<string, unknown>): Promise<HostToolResult> {
  return request<HostToolResult>({ type: "litepan:tool", tool: "playback-diagnosis", input });
}

export function requestHostAPI<T = unknown>(path: string, method: "GET" | "POST" = "GET", body?: unknown): Promise<T> {
  const message: Record<string, unknown> = { type: "litepan:api", path, method };
  if (body !== undefined) message.body = body;
  return request<T>(message);
}

export function pickFile(accountId: number | null, initialPath: string): Promise<FilePick | null> {
  const message: Record<string, unknown> = { type: "litepan:pick-file", initialPath, title: "选择媒体文件" };
  if (accountId && Number.isFinite(accountId)) message.accountId = accountId;
  return request<FilePick | null>(message);
}

export function notifyHostHeight(height: number) {
  window.parent.postMessage({ type: "litepan:resize", height }, "*");
}

export function notifyHostReady(height: number) {
  window.parent.postMessage({ type: "litepan:ready", height }, "*");
}

export function setHostBusy(busy: boolean) {
  window.parent.postMessage({ type: "litepan:busy", busy }, "*");
}

export function hostToast(kind: "success" | "error" | "info" | "warning", message: string) {
  window.parent.postMessage({ type: "litepan:toast", kind, message }, "*");
}
