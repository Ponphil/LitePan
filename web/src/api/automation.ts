import { http } from "./client";

export type AutomationTriggerType = "daily" | "interval" | "advanced" | "webhook" | "offline_download" | "organize_completed" | "strm_updated";
export type AutomationStatus = "running" | "paused";
export type AutomationCondition = "always" | "prev_success" | "prev_failed";
export type AutomationActionType = "cache_clear" | "organize" | "strm" | "strm_scrape" | "delay" | "emby_refresh" | "emby_complete_media_info" | "fnos_scan" | "fnos_refresh_metadata" | "fnos_complete_media_info" | "notify";

export interface AutomationAction {
  id: string;
  type: AutomationActionType;
  name: string;
  condition: AutomationCondition;
  params: Record<string, unknown>;
}

export interface AutomationRuleInput {
  name: string;
  trigger_type: AutomationTriggerType;
  trigger_config: Record<string, unknown>;
  actions: AutomationAction[];
  status: AutomationStatus;
}

export interface AutomationRule extends AutomationRuleInput {
  id: number;
  next_run_at?: string;
  last_run_at?: string;
  last_run_status?: string;
  last_run_message?: string;
  is_running?: boolean;
  running_step?: { index: number; name: string; type: string };
  created_at?: string;
  updated_at?: string;
}

export interface AutomationRun {
  id: number;
  rule_id: number;
  trigger_source: string;
  status: string;
  message: string;
  result: Record<string, unknown>;
  started_at?: string;
  finished_at?: string;
  created_at?: string;
}

export interface AutomationValidationIssue {
  level: string;
  message: string;
  action_index?: number;
  action_type?: string;
}

export interface AutomationValidationResult {
  ok: boolean;
  issues: AutomationValidationIssue[];
}

export interface AutomationOptionItem {
  id: string | number;
  name: string;
  account_id?: number;
  path?: string;
  schedule_mode?: string;
  branch_check_enabled?: boolean;
}

export interface AutomationOptions {
  strm_tasks: AutomationOptionItem[];
  organize_tasks: AutomationOptionItem[];
  emby_configs: Array<{
    id: string;
    name: string;
    emby_url: string;
  }>;
  fnos_management_ready: boolean;
}

export interface AutomationTriggerConfig {
  time: string;
  start_time: string;
  interval_hours: number;
  schedule_mode: "weekly" | "monthly";
  weekdays: number[];
  month_days: number[];
  event: string;
  source: string;
  path_prefix: string;
  require_path: boolean;
  account_id: number;
  account_name: string;
  parent_id: string;
  path: string;
  task_id: string;
  max_risk_percent: number;
}

export function normalizeAutomationTriggerConfig(
  config: Record<string, unknown> = {},
): AutomationTriggerConfig {
  return {
    time: String(config.time ?? ""),
    start_time: String(config.start_time ?? ""),
    interval_hours: Number(config.interval_hours || 72),
    schedule_mode: config.schedule_mode === "monthly" ? "monthly" : "weekly",
    weekdays: Array.isArray(config.weekdays) ? config.weekdays.map(Number) : [1],
    month_days: Array.isArray(config.month_days) ? config.month_days.map(Number) : [1],
    event: String(config.event ?? ""),
    source: String(config.source ?? ""),
    path_prefix: String(config.path_prefix ?? ""),
    require_path: config.require_path === true,
    account_id: Number(config.account_id || 0),
    account_name: String(config.account_name ?? ""),
    parent_id: String(config.parent_id ?? ""),
    path: String(config.path ?? ""),
    task_id: String(config.task_id ?? ""),
    max_risk_percent: config.max_risk_percent == null ? 30 : Number(config.max_risk_percent),
  };
}

export function serializeAutomationTriggerConfig(
  config: AutomationTriggerConfig,
  type: string,
): Record<string, unknown> {
  if (type === "organize_completed") {
    return { task_id: config.task_id.trim(), max_risk_percent: config.max_risk_percent };
  }
  return {
    time: config.time || "",
    start_time: config.start_time || "",
    interval_hours: Number(config.interval_hours || 72),
    schedule_mode: config.schedule_mode,
    weekdays: config.weekdays.map(Number),
    month_days: config.month_days.map(Number),
    event: String(config.event || "").trim(),
    source: String(config.source || "").trim(),
    path_prefix: String(config.path_prefix || "").trim(),
    require_path: config.require_path === true,
    account_id: Number(config.account_id || 0),
    account_name: String(config.account_name || "").trim(),
    parent_id: String(config.parent_id || "").trim(),
    path: String(config.path || "").trim(),
  };
}

export function fetchAutomationRules() {
  return http.get<AutomationRule[]>("/admin/automation/rules");
}

export function createAutomationRule(body: AutomationRuleInput) {
  return http.post<AutomationRule>("/admin/automation/rules", body);
}

export function updateAutomationRule(id: number, body: AutomationRuleInput) {
  return http.put<AutomationRule>(`/admin/automation/rules/${id}`, body);
}

export function deleteAutomationRule(id: number) {
  return http.del<{ id: number }>(`/admin/automation/rules/${id}`);
}

export function toggleAutomationRule(id: number) {
  return http.post<AutomationRule>(`/admin/automation/rules/${id}/toggle`, {});
}

export function runAutomationRule(id: number) {
  return http.post<{ submitted: boolean; rule_id: number; trigger_source: string }>(`/admin/automation/rules/${id}/run`, {});
}

export function validateAutomationRule(
  actions: AutomationAction[],
  triggerType: AutomationTriggerType | "" = "",
  triggerConfig: Record<string, unknown> = {},
) {
  return http.post<AutomationValidationResult>("/admin/automation/validate", {
    actions,
    trigger_type: triggerType,
    trigger_config: triggerConfig,
  });
}

export function fetchAutomationRuns(ruleId?: number, limit = 20) {
  const query: Record<string, string | number> = { limit };
  if (ruleId) query.rule_id = ruleId;
  return http.get<AutomationRun[]>("/admin/automation/runs", query);
}

export function clearAutomationRuns() {
  return http.post<{ deleted: number }>("/admin/automation/runs/clear", {});
}

export function fetchAutomationOptions() {
  return http.get<AutomationOptions>("/admin/automation/options");
}
