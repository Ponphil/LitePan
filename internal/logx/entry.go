package logx

import "time"

type Entry struct {
	Timestamp  string         `json:"timestamp"`
	Level      int            `json:"level"`
	Module     string         `json:"module"`
	Message    string         `json:"message"`
	Details    map[string]any `json:"details,omitempty"`
	AccountID  any            `json:"account_id,omitempty"`
	DriverName any            `json:"driver_name,omitempty"`
}

// QueryFilter 是日志检索条件。
type QueryFilter struct {
	Level     *int
	MinLevel  *int
	Module    string
	StartTime string
	EndTime   string
	Keyword   string
	Limit     int
	Offset    int
}

// HourStats 是近 24 小时中从 Start 开始的一小时统计。
type HourStats struct {
	Start  time.Time `json:"start"`
	Total  int       `json:"total"`
	Errors int       `json:"errors"`
}

// Stats 是日志统计摘要。
type Stats struct {
	Total                      int            `json:"total"`
	ByLevel                    map[string]int `json:"by_level"`
	ByModule                   map[string]int `json:"by_module"`
	Hourly                     []HourStats    `json:"hourly,omitempty"`
	RecentErrors               int            `json:"recent_errors"`
	RecentUnacknowledgedErrors int            `json:"recent_unacknowledged_errors"`
	LastRecentErrorAt          string         `json:"last_recent_error_at,omitempty"`
	// Truncated 为 true 表示统计因读取预算用尽而提前结束，各计数只是下界而非精确值。
	Truncated bool `json:"truncated,omitempty"`
}
