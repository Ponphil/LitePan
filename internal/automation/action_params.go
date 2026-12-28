package automation

import (
	"strconv"
	"strings"

	"litepan/internal/domain"
)

const (
	strmScrapeFailurePolicyAllFailed = "all_failed"
	strmScrapeFailurePolicyAnyFailed = "any_failed"
	strmScrapeFailurePolicyNever     = "never"
)

func parseDelaySeconds(params map[string]any) int {
	return clampInt(anyInt(params["seconds"]), 1, 24*3600)
}

type notifyActionParams struct {
	title   string
	message string
}

func parseNotifyActionParams(params map[string]any) notifyActionParams {
	return notifyActionParams{
		title:   strings.TrimSpace(anyString(params["title"])),
		message: strings.TrimSpace(anyString(params["message"])),
	}
}

type organizeActionParams struct {
	taskID         string
	maxRiskPercent int
}

func parseOrganizeActionParams(params map[string]any) organizeActionParams {
	maxRisk := 30
	if value := params["max_risk_percent"]; value != nil {
		maxRisk = clampInt(anyInt(value), 0, 100)
	}
	return organizeActionParams{
		taskID:         strings.TrimSpace(anyString(params["task_id"])),
		maxRiskPercent: maxRisk,
	}
}

// 空值和 0 在刮削动作中表示全部任务，非法值不能回落到 0。
func parseStrmTaskID(value any) int64 {
	if n, ok := value.(float64); ok {
		if n < 0 || n >= 1<<53 || float64(int64(n)) != n {
			return -1
		}
		return int64(n)
	}
	raw := strings.TrimSpace(anyString(value))
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseUint(raw, 10, 63)
	if err != nil {
		return -1
	}
	return int64(id)
}

type strmScanParams struct {
	taskID  int64
	runMode string
}

func parseStrmScanParams(params map[string]any) strmScanParams {
	mode := strings.TrimSpace(anyString(params["run_mode"]))
	if mode == "" {
		mode = domain.StrmRunModeAuto
	}
	return strmScanParams{taskID: parseStrmTaskID(params["task_id"]), runMode: mode}
}

type strmScrapeActionParams struct {
	taskID               int64
	writeMode            string
	failurePolicy        string
	invalidFailurePolicy bool
}

func parseStrmScrapeActionParams(params map[string]any) strmScrapeActionParams {
	policy := strings.TrimSpace(anyString(params["failure_policy"]))
	parsed := strmScrapeActionParams{
		taskID:        parseStrmTaskID(params["task_id"]),
		writeMode:     strings.TrimSpace(anyString(params["write_mode"])),
		failurePolicy: policy,
	}
	switch policy {
	case strmScrapeFailurePolicyAnyFailed, strmScrapeFailurePolicyNever:
	default:
		parsed.failurePolicy = strmScrapeFailurePolicyAllFailed
		parsed.invalidFailurePolicy = policy != "" && policy != strmScrapeFailurePolicyAllFailed
	}
	return parsed
}

type embyActionParams struct {
	configID  string
	mode      string
	libraryID string
}

func parseEmbyActionParams(params map[string]any) embyActionParams {
	mode := strings.TrimSpace(anyString(params["mode"]))
	if mode == "" {
		mode = "global"
	}
	return embyActionParams{
		configID:  strings.TrimSpace(anyString(params["emby_id"])),
		mode:      mode,
		libraryID: strings.TrimSpace(anyString(params["library_id"])),
	}
}

type fnosLibraryActionParams struct {
	libraryID   string
	libraryName string
	refreshMode int
}

func parseFnosLibraryActionParams(params map[string]any) fnosLibraryActionParams {
	parsed := fnosLibraryActionParams{
		libraryID:   strings.TrimSpace(anyString(params["library_id"])),
		libraryName: strings.TrimSpace(anyString(params["library_name"])),
	}
	if raw, ok := params["refresh_mode"]; ok {
		mode, err := strconv.Atoi(strings.TrimSpace(anyString(raw)))
		if err != nil {
			mode = -1
		}
		parsed.refreshMode = mode
	} else if parsed.libraryID == "" {
		// 全库默认只补缺失，旧单库规则缺省时仍按 0 替换。
		parsed.refreshMode = 1
	}
	return parsed
}
