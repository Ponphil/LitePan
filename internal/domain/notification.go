package domain

import "time"

const NotificationDetailSeparator = "\n---detail---\n"

const NotificationCategoryCacheScopeWarn = "cache_scope_warn"
const NotificationCategoryStrmScanWarn = "strm_scan_warn"
const NotificationCategoryStrmScrapeWarn = "strm_scrape_warn"
const NotificationCategoryFuseMountWarn = "fuse_mount_warn"
const NotificationCategoryQuarkTVWarn = "quarktv_warn"
const NotificationCategoryStrmDeleteConfirm = "strm_delete_confirm"
const NotificationCategoryAutomation = "automation"

type Notification struct {
	ID        int64
	Level     string
	Category  string
	Title     string
	Message   string
	AccountID int64
	RefID     int64
	IsRead    bool
	CreatedAt time.Time
}

// NotificationDelivery 是向外部通知插件派发的结构化事件。
type NotificationDelivery struct {
	Event       string    `json:"event"`
	Level       string    `json:"level"`
	Category    string    `json:"category"`
	Title       string    `json:"title"`
	Message     string    `json:"message"`
	AccountID   int64     `json:"account_id,omitempty"`
	AccountName string    `json:"account_name,omitempty"`
	RefID       int64     `json:"ref_id,omitempty"`
	TaskID      string    `json:"task_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}
