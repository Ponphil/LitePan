export type ProviderType = "telegram" | "bark" | "wecom" | "feishu" | "webhook";

export interface ScopeConfig {
  alerts: boolean;
  automation: boolean;
  completed: boolean;
}

export interface ChannelItem {
  type: ProviderType;
  name: string;
  enabled: boolean;
  config: Record<string, string>;
  scopes: ScopeConfig;
}

export interface DeliveryLogItem {
  id: string;
  time: string;
  channel: string;
  type: ProviderType | string;
  title: string;
  detail: string;
  ok: boolean;
  ms: number;
}

export interface NotifyState {
  channels: ChannelItem[];
  logs: DeliveryLogItem[];
}
