import { http } from "./client";
import type { Account } from "./types";

export interface PublicSystemConfig {
  index_account_switch_mode: "dropdown" | "floating";
  compact_home_enabled?: boolean;
  header_effects_enabled?: boolean;
  index_strm_auto_detect_enabled?: boolean;
}

export interface CacheHitRateResult {
  hit_rate: number;
}

let systemConfigRequest: Promise<PublicSystemConfig> | undefined;

export const publicApi = {
  listAccounts: () => http.get<Account[]>("/public/accounts"),
  systemConfig() {
    return systemConfigRequest ??= http.get<PublicSystemConfig>("/public/system-config").finally(() => {
      systemConfigRequest = undefined;
    });
  },
  cacheHitRate: () => http.get<CacheHitRateResult>("/public/cache/hit-rate"),
};
