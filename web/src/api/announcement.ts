import { http } from "./client";

export interface AnnouncementEntry {
  title: string;
  body: string;
}

export interface AnnouncementUpdateGroup {
  category: string;
  items: AnnouncementEntry[];
}

export interface AnnouncementItem {
  /** 判重/已读标签：日期字符串（如 2026-12-27-1）或内容哈希 */
  notice_version: string;
  /** 公告声明的客户端版本，用于与 APP_VERSION 比较 */
  version: string;
  dialog_title: string;
  lead: string;
  highlights: AnnouncementEntry[];
  updates: AnnouncementUpdateGroup[];
  notes: string[];
  fetched_at: string;
}

export interface AnnouncementResponse {
  enabled: boolean;
  item: AnnouncementItem | null;
  /** 当前公告版本是否已在服务端标记为已读 */
  read: boolean;
}

// 后台公告：enabled=false 或 item 为 null 时不弹窗。
export async function fetchAnnouncement() {
  return http.get<AnnouncementResponse>("/admin/announcement");
}

export async function markAnnouncementRead(noticeVersion: string): Promise<void> {
  await http.post<{ notice_version: string }>("/admin/announcement/read", {
    notice_version: noticeVersion,
  });
}
