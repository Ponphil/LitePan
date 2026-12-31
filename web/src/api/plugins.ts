import { http } from "./client";

export interface PluginInputField {
  key: string;
  label: string;
  type: "account" | "file" | "text";
  required?: boolean;
  placeholder?: string;
  default?: string;
  account_key?: string;
  file_filter?: "media";
}

export interface PluginTool {
  id: string;
  name: string;
  description?: string;
  timeout_seconds?: number;
  inputs?: PluginInputField[];
}

export interface FileAction {
  name: string;
  tool: string;
  files?: boolean;
  folders?: boolean;
  multiple?: boolean;
  extensions?: string[];
}

export interface FileActionSelection {
  tool: string;
  account_id: number;
  files: { id: string; name: string; size: number; is_dir: boolean }[];
}

export interface PluginManifest {
  file_actions?: FileAction[];
  id: string;
  name: string;
  author?: string;
  version: string;
  description?: string;
  style?: string;
  ui?: string;
  ui_bare?: boolean;
  ui_size?: "sm" | "md" | "lg" | "xl";
  ui_hide_title?: boolean;
  api_version: number;
  permissions?: string[];
  executables: Record<string, string>;
  tools: PluginTool[];
  supports_global_proxy?: boolean;
}

export interface InstalledPlugin {
  file_actions?: FileAction[];
  id: string;
  name: string;
  author?: string;
  version: string;
  description?: string;
  style?: string;
  ui?: string;
  ui_bare?: boolean;
  ui_size?: "sm" | "md" | "lg" | "xl";
  ui_hide_title?: boolean;
  api_version: number;
  permissions?: string[];
  tools: PluginTool[];
  logo?: string;
  enabled: boolean;
  incompatible?: string;
  installed_at: string;
  supports_global_proxy?: boolean;
  use_global_proxy?: boolean;
}

export interface PluginGlobalProxyState {
  supported: boolean;
  use_global_proxy: boolean;
  global_proxy_ready: boolean;
}

export interface PluginListResponse {
  plugins: InstalledPlugin[];
  platform: string;
  supported_scopes: string[];
  permissions: Record<string, string>;
}

export interface PluginStaged {
  upload_id: string;
  manifest: PluginManifest;
  current_version?: string;
  added_permissions?: string[];
  blocked_reason?: string;
  logo?: string;
}

export interface PluginResultItem {
  label: string;
  value: string;
  tone?: "success" | "error" | "warning" | "muted" | string;
}

export interface PluginToolResult {
  ok: boolean;
  title?: string;
  summary?: string;
  items?: PluginResultItem[];
  notes?: string[];
  data?: unknown;
}

export const pluginsApi = {
  fileActions: () => http.get<InstalledPlugin[]>("/admin/plugins/?file_actions=1"),
  list: () => http.get<PluginListResponse>("/admin/plugins/"),
  inspect: (file: File, onProgress: (percent: number) => void) => {
    const form = new FormData();
    form.append("file", file, file.name);
    return http.upload<PluginStaged>("/admin/plugins/inspect", form, onProgress);
  },
  install: (uploadId: string) =>
    http.post<InstalledPlugin>("/admin/plugins/install", { upload_id: uploadId }),
  toggle: (id: string) =>
    http.post<InstalledPlugin>(`/admin/plugins/${encodeURIComponent(id)}/toggle`),
  uninstall: (id: string, deleteData: boolean) =>
    http.del<{ id: string }>(`/admin/plugins/${encodeURIComponent(id)}${deleteData ? "?delete_data=true" : ""}`),
  runTool: (id: string, tool: string, input: Record<string, unknown>, signal?: AbortSignal) =>
    http.postWithTimeout<PluginToolResult>(
      `/admin/plugins/${encodeURIComponent(id)}/tools/${encodeURIComponent(tool)}/run`,
      { input },
      150_000,
      signal,
    ),
  uiSession: (id: string) =>
    http.get<{ token: string }>(`/admin/plugins/${encodeURIComponent(id)}/ui-session`),
  getGlobalProxy: (id: string) =>
    http.get<PluginGlobalProxyState>(`/admin/plugins/${encodeURIComponent(id)}/global-proxy`),
  setGlobalProxy: (id: string, enabled: boolean) =>
    http.put<PluginGlobalProxyState>(`/admin/plugins/${encodeURIComponent(id)}/global-proxy`, { enabled }),
};
