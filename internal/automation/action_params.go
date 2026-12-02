package automation

import (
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

type strmScanParams struct {
	taskID  int64
	runMode string
}

func parseStrmScanParams(params map[string]any) strmScanParams {
	mode := strings.TrimSpace(anyString(params["run_mode"]))
	if mode == "" {
		mode = domain.StrmRunModeAuto
	}
	return strmScanParams{taskID: int64(anyInt(params["task_id"])), runMode: mode}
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
		taskID:        int64(anyInt(params["task_id"])),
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
	return fnosLibraryActionParams{
		libraryID:   strings.TrimSpace(anyString(params["library_id"])),
		libraryName: strings.TrimSpace(anyString(params["library_name"])),
		refreshMode: anyInt(params["refresh_mode"]),
	}
}

// preparedAction 保留原始动作，只提前解析刷新目录会读取的后续任务参数。
type preparedAction struct {
	RuleAction
	organize organizeActionParams
	strm     strmScanParams
}

func prepareActions(actions []RuleAction) []preparedAction {
	prepared := make([]preparedAction, len(actions))
	for i, action := range actions {
		item := &prepared[i]
		item.RuleAction = action
		switch action.Type {
		case domain.AutomationActionOrganize:
			item.organize = parseOrganizeActionParams(action.Params)
		case domain.AutomationActionStrm:
			item.strm = parseStrmScanParams(action.Params)
		}
	}
	return prepared
}
