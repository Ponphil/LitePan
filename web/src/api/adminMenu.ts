import { http } from "./client";
import type { AdminMenuOverrides } from "@/config/adminMenu";

export function fetchAdminMenuConfig(): Promise<AdminMenuOverrides> {
  return http.get<AdminMenuOverrides>("/admin/menu-config");
}

export function saveAdminMenuConfig(config: AdminMenuOverrides): Promise<AdminMenuOverrides> {
  return http.put<AdminMenuOverrides>("/admin/menu-config", config);
}
