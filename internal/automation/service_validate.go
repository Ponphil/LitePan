package automation

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/strmscrape"
)

type indexedValidationTask[T any] struct {
	index int
	task  *T
}

func actionIssue(index int, actionType, message string) ValidationIssue {
	return ValidationIssue{Level: "error", Message: message, ActionIndex: index, ActionType: actionType}
}

func (s *Service) ValidateRuleForTrigger(ctx context.Context, triggerType string, triggerConfig map[string]any, actions []RuleAction) (ValidationResult, error) {
	triggerType = strings.TrimSpace(triggerType)
	var triggerTask *domain.MediaOrganizeTask
	if triggerType == domain.AutomationTriggerOrganizeCompleted && s.organize != nil {
		params := parseOrganizeActionParams(triggerConfig)
		if params.taskID != "" {
			var err error
			triggerTask, err = s.organize.GetSavedTask(ctx, params.taskID)
			if err != nil {
				return ValidationResult{}, err
			}
		}
	}
	return s.validateRule(ctx, actions, triggerTask, triggerType), nil
}

func (s *Service) validateRule(ctx context.Context, actions []RuleAction, triggerTask *domain.MediaOrganizeTask, triggerType string) ValidationResult {
	issues := make([]ValidationIssue, 0)
	organizeTasks := map[string]*domain.MediaOrganizeTask{}
	strmTasks := map[int64]*domain.StrmTask{}
	var organizeActions []indexedValidationTask[domain.MediaOrganizeTask]
	var strmActions []indexedValidationTask[domain.StrmTask]
	if triggerTask != nil {
		organizeActions = append(organizeActions, indexedValidationTask[domain.MediaOrganizeTask]{index: -1, task: triggerTask})
	}
	lastScanAction := lastDirectoryScanAction(actions)
	for index, action := range actions {
		switch action.Type {
		case domain.AutomationActionOrganize:
			taskID := parseOrganizeActionParams(action.Params).taskID
			if triggerTask != nil && triggerTask.ID == taskID {
				issues = append(issues, actionIssue(index, action.Type, "执行动作不能再次运行触发该规则的整理任务"))
				continue
			}
			if taskID == "" {
				issues = append(issues, actionIssue(index, action.Type, "未选择整理任务"))
				continue
			}
			task := loadValidationTask(ctx, organizeTasks, taskID, s.organize.GetSavedTask)
			if task == nil {
				issues = append(issues, actionIssue(index, action.Type, "整理任务不存在"))
				continue
			}
			organizeActions = append(organizeActions, indexedValidationTask[domain.MediaOrganizeTask]{index: index, task: task})
		case domain.AutomationActionStrm:
			if triggerType == domain.AutomationTriggerStrmUpdated {
				issues = append(issues, actionIssue(index, action.Type, "STRM 更新触发的联动不能再执行 STRM 任务，以免循环触发"))
				continue
			}
			taskID := parseStrmScanParams(action.Params).taskID
			if taskID <= 0 {
				issues = append(issues, actionIssue(index, action.Type, "未选择 STRM 任务"))
				continue
			}
			task := loadValidationTask(ctx, strmTasks, taskID, s.strm.GetTask)
			if task == nil {
				issues = append(issues, actionIssue(index, action.Type, "STRM 任务不存在"))
				continue
			}
			strmActions = append(strmActions, indexedValidationTask[domain.StrmTask]{index: index, task: task})
		case domain.AutomationActionStrmScrape:
			params := parseStrmScrapeActionParams(action.Params)
			taskID := params.taskID
			if taskID < 0 {
				issues = append(issues, actionIssue(index, action.Type, "STRM 任务 ID 无效"))
				continue
			}
			if taskID > 0 && loadValidationTask(ctx, strmTasks, taskID, s.strm.GetTask) == nil {
				issues = append(issues, actionIssue(index, action.Type, "STRM 任务不存在"))
				continue
			}
			if mode := params.writeMode; mode != "" &&
				mode != strmscrape.WriteModeMissingOnly && mode != strmscrape.WriteModeOverwrite {
				issues = append(issues, actionIssue(index, action.Type, "写入策略无效"))
			}
			if params.invalidFailurePolicy {
				issues = append(issues, actionIssue(index, action.Type, "联动中断条件无效"))
			}
		case domain.AutomationActionCacheClear:
			if index >= lastScanAction {
				issues = append(issues, actionIssue(index, action.Type, "刷新目录后面需要有整理任务或 STRM 任务"))
			}
		case domain.AutomationActionEmbyRefresh, domain.AutomationActionEmbyCompleteMediaInfo:
			params := parseEmbyActionParams(action.Params)
			if params.mode != "global" && params.mode != "library" {
				issues = append(issues, actionIssue(index, action.Type, "Emby/Jellyfin 执行范围无效"))
				continue
			}
			if params.mode == "library" && params.libraryID == "" {
				issues = append(issues, actionIssue(index, action.Type, "请选择 Emby/Jellyfin 媒体库"))
				continue
			}
			if s.emby == nil || !s.hasEmbyConfig(params.configID) {
				issues = append(issues, actionIssue(index, action.Type, "所选 Emby/Jellyfin 配置不存在"))
			}
		case domain.AutomationActionFnosScan, domain.AutomationActionFnosRefreshMetadata, domain.AutomationActionFnosCompleteMediaInfo:
			if s.fnos == nil || !s.fnos.ManagementConfigured() {
				issues = append(issues, actionIssue(index, action.Type, "请先在飞牛影视反代中配置管理权限"))
				continue
			}
			params := parseFnosLibraryActionParams(action.Params)
			if action.Type == domain.AutomationActionFnosRefreshMetadata {
				if params.refreshMode != 0 && params.refreshMode != 1 {
					issues = append(issues, actionIssue(index, action.Type, "飞牛影视元数据刷新方式无效"))
				}
			}
		case domain.AutomationActionNotify:
			params := parseNotifyActionParams(action.Params)
			if len([]rune(params.title)) > 120 {
				issues = append(issues, actionIssue(index, action.Type, "通知标题不能超过 120 个字符"))
			}
			if len([]rune(params.message)) > 500 {
				issues = append(issues, actionIssue(index, action.Type, "通知备注不能超过 500 个字符"))
			}
		}
	}
	issues = s.appendOrganizeStrmIssues(issues, organizeActions, strmActions)
	return ValidationResult{OK: len(issues) == 0, Issues: issues}
}

func loadValidationTask[ID comparable, T any](ctx context.Context, loaded map[ID]*T, id ID, get func(context.Context, ID) (*T, error)) *T {
	if task, ok := loaded[id]; ok {
		return task
	}
	task, err := get(ctx, id)
	if err != nil {
		task = nil
	}
	loaded[id] = task
	return task
}

func lastDirectoryScanAction(actions []RuleAction) int {
	for i := len(actions) - 1; i >= 0; i-- {
		kind := actions[i].Type
		if kind == domain.AutomationActionOrganize || kind == domain.AutomationActionStrm {
			return i
		}
	}
	return -1
}

type organizeValidationPaths struct {
	paths []string
	err   error
}

func (s *Service) appendOrganizeStrmIssues(
	issues []ValidationIssue,
	organizeActions []indexedValidationTask[domain.MediaOrganizeTask],
	strmActions []indexedValidationTask[domain.StrmTask],
) []ValidationIssue {
	candidates := map[*domain.MediaOrganizeTask]organizeValidationPaths{}
	for _, organizeAction := range organizeActions {
		for _, strmAction := range strmActions {
			message := s.organizeStrmConflict(organizeAction.task, strmAction.task, candidates)
			if message != "" {
				source := "整理完成触发条件"
				if organizeAction.index >= 0 {
					source = fmt.Sprintf("第 %d 个整理动作", organizeAction.index+1)
				}
				issues = append(issues, ValidationIssue{
					Level:       "error",
					Message:     fmt.Sprintf("%s与第 %d 个 STRM 动作不兼容：%s", source, strmAction.index+1, message),
					ActionIndex: strmAction.index,
					ActionType:  domain.AutomationActionStrm,
				})
			}
		}
	}
	return issues
}

func (s *Service) hasEmbyConfig(id string) bool {
	configs := s.emby.Snapshots(nil)
	if id == "" {
		return len(configs) > 0
	}
	for _, cfg := range configs {
		if cfg.ID == id {
			return true
		}
	}
	return false
}

func (s *Service) organizeStrmConflict(
	organizeTask *domain.MediaOrganizeTask,
	strmTask *domain.StrmTask,
	candidates map[*domain.MediaOrganizeTask]organizeValidationPaths,
) string {
	if organizeTask.AccountID != strmTask.AccountID {
		return "整理任务与 STRM 任务账号不一致"
	}
	target, ok := candidates[organizeTask]
	if !ok {
		target.paths, target.err = s.organize.TargetPathCandidates(organizeTask)
		for i, path := range target.paths {
			target.paths[i] = normalizePath(path)
		}
		candidates[organizeTask] = target
	}
	if target.err != nil {
		return target.err.Error()
	}
	strmPath := normalizePath(strmTask.Path)
	strmPrefix := strings.TrimRight(strmPath, "/") + "/"
	for _, organizePath := range target.paths {
		if organizePath == strmPath || strings.HasPrefix(organizePath, strmPrefix) {
			return ""
		}
	}
	return "整理目标目录不在 STRM 扫描目录内"
}

func validClock(value any) bool {
	hour, minute, ok := strings.Cut(strings.TrimSpace(anyString(value)), ":")
	h, hErr := strconv.ParseUint(hour, 10, 8)
	m, mErr := strconv.ParseUint(minute, 10, 8)
	return ok && hErr == nil && mErr == nil && len(hour) <= 2 && len(minute) <= 2 && h < 24 && m < 60
}

func (s *Service) normalizeInput(ctx context.Context, in RuleInput) (RuleInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return in, domain.Errorf(domain.CodeValidation, "请输入自动化名称")
	}
	if len([]rune(in.Name)) > 40 {
		return in, domain.Errorf(domain.CodeValidation, "自动化名称不能超过40个字符")
	}
	in.TriggerType = strings.TrimSpace(in.TriggerType)
	if in.TriggerConfig == nil {
		in.TriggerConfig = map[string]any{}
	}
	var triggerTask *domain.MediaOrganizeTask
	switch in.TriggerType {
	case domain.AutomationTriggerDaily:
		if !validClock(in.TriggerConfig["time"]) {
			return in, domain.Errorf(domain.CodeValidation, "请选择有效的每天触发时间")
		}
	case domain.AutomationTriggerInterval:
		if !validClock(in.TriggerConfig["start_time"]) {
			return in, domain.Errorf(domain.CodeValidation, "请选择有效的首次触发时间")
		}
		if anyInt(in.TriggerConfig["interval_hours"]) <= 0 {
			return in, domain.Errorf(domain.CodeValidation, "间隔小时必须大于 0")
		}
	case domain.AutomationTriggerAdvanced:
		if !validClock(in.TriggerConfig["time"]) {
			return in, domain.Errorf(domain.CodeValidation, "请选择有效的触发时间")
		}
		switch anyString(in.TriggerConfig["schedule_mode"]) {
		case "weekly":
			if !validScheduleValues(in.TriggerConfig["weekdays"], 1, 7) {
				return in, domain.Errorf(domain.CodeValidation, "请至少选择一个星期")
			}
		case "monthly":
			if !validScheduleValues(in.TriggerConfig["month_days"], 1, 31) {
				return in, domain.Errorf(domain.CodeValidation, "请至少选择一个日期")
			}
		default:
			return in, domain.Errorf(domain.CodeValidation, "高级定时类型不支持")
		}
	case domain.AutomationTriggerWebhook:
		if strings.TrimSpace(anyString(in.TriggerConfig["event"])) == "" {
			return in, domain.Errorf(domain.CodeValidation, "请输入 Webhook 事件名称")
		}
	case domain.AutomationTriggerOfflineDownload:
		if anyInt(in.TriggerConfig["account_id"]) <= 0 {
			return in, domain.Errorf(domain.CodeValidation, "请选择离线下载账号")
		}
		if strings.TrimSpace(anyString(in.TriggerConfig["path"])) == "" {
			return in, domain.Errorf(domain.CodeValidation, "请选择离线下载目录")
		}
	case domain.AutomationTriggerOrganizeCompleted:
		params := parseOrganizeActionParams(in.TriggerConfig)
		if params.taskID == "" {
			return in, domain.Errorf(domain.CodeValidation, "请选择整理任务")
		}
		if s.organize == nil {
			return in, domain.Errorf(domain.CodeInternal, "整理服务未就绪")
		}
		var err error
		triggerTask, err = s.organize.GetSavedTask(ctx, params.taskID)
		if err != nil {
			return in, err
		}
		in.TriggerConfig = map[string]any{"task_id": params.taskID, "max_risk_percent": params.maxRiskPercent}
	case domain.AutomationTriggerStrmUpdated:
		in.TriggerConfig = map[string]any{}
	default:
		return in, domain.Errorf(domain.CodeValidation, "触发条件不支持")
	}
	if in.Status != domain.AutomationStatusRunning && in.Status != domain.AutomationStatusPaused {
		in.Status = domain.AutomationStatusRunning
	}
	if len(in.Actions) == 0 {
		return in, domain.Errorf(domain.CodeValidation, "至少需要添加一个执行动作")
	}
	if len(in.Actions) > 16 {
		return in, domain.Errorf(domain.CodeValidation, "当前最多支持 16 个动作")
	}
	for i := range in.Actions {
		if in.Actions[i].ID == "" {
			in.Actions[i].ID = fmt.Sprintf("act-%d", i+1)
		}
		in.Actions[i].Type = strings.TrimSpace(in.Actions[i].Type)
		switch in.Actions[i].Type {
		case domain.AutomationActionOrganize, domain.AutomationActionStrm, domain.AutomationActionStrmScrape, domain.AutomationActionCacheClear, domain.AutomationActionDelay, domain.AutomationActionEmbyRefresh, domain.AutomationActionEmbyCompleteMediaInfo, domain.AutomationActionFnosScan, domain.AutomationActionFnosRefreshMetadata, domain.AutomationActionFnosCompleteMediaInfo, domain.AutomationActionNotify:
		default:
			return in, domain.Errorf(domain.CodeValidation, "存在不支持的动作")
		}
		if in.Actions[i].Params == nil {
			in.Actions[i].Params = map[string]any{}
		}
		in.Actions[i].Condition = normalizedCondition(in.Actions[i], i)
	}
	validation := s.validateRule(ctx, in.Actions, triggerTask, in.TriggerType)
	if !validation.OK {
		return in, domain.Errorf(domain.CodeValidation, "%s", validation.Issues[0].Message)
	}
	return in, nil
}

func validScheduleValues(value any, minValue, maxValue int) bool {
	values, ok := value.([]any)
	if !ok || len(values) == 0 {
		return false
	}
	for _, item := range values {
		value := anyInt(item)
		if value < minValue || value > maxValue {
			return false
		}
	}
	return true
}

type strmScheduleRollback struct {
	TaskID       int64
	ScheduleMode string
}

func (s *Service) bindStrmTasksManual(ctx context.Context, actions []RuleAction) (func(context.Context) error, error) {
	seen := map[int64]struct{}{}
	rollbacks := make([]strmScheduleRollback, 0)
	for _, action := range actions {
		if action.Type != domain.AutomationActionStrm {
			continue
		}
		taskID := parseStrmScanParams(action.Params).taskID
		if taskID <= 0 {
			continue
		}
		if _, ok := seen[taskID]; ok {
			continue
		}
		seen[taskID] = struct{}{}
		task, err := s.strm.GetTask(ctx, taskID)
		if err != nil {
			_ = s.rollbackStrmTasks(ctx, rollbacks)
			return nil, err
		}
		if task.ScheduleMode == domain.StrmScheduleManual {
			continue
		}
		rollbacks = append(rollbacks, strmScheduleRollback{
			TaskID:       taskID,
			ScheduleMode: task.ScheduleMode,
		})
		task.ScheduleMode = domain.StrmScheduleManual
		if _, err := s.strm.UpdateTask(ctx, taskID, task); err != nil {
			if rollbackErr := s.rollbackStrmTasks(ctx, rollbacks); rollbackErr != nil {
				s.log.Warn("回滚 STRM 调度失败", "err", rollbackErr)
			}
			return nil, err
		}
	}
	return func(ctx context.Context) error {
		return s.rollbackStrmTasks(ctx, rollbacks)
	}, nil
}

func (s *Service) rollbackStrmTasks(ctx context.Context, rollbacks []strmScheduleRollback) error {
	if len(rollbacks) == 0 {
		return nil
	}
	errs := make([]string, 0)
	for i := len(rollbacks) - 1; i >= 0; i-- {
		rollback := rollbacks[i]
		task, err := s.strm.GetTask(ctx, rollback.TaskID)
		if err != nil {
			errs = append(errs, fmt.Sprintf("任务 %d 查询失败: %v", rollback.TaskID, err))
			continue
		}
		if task.ScheduleMode == rollback.ScheduleMode {
			continue
		}
		task.ScheduleMode = rollback.ScheduleMode
		if _, err := s.strm.UpdateTask(ctx, rollback.TaskID, task); err != nil {
			errs = append(errs, fmt.Sprintf("任务 %d 恢复失败: %v", rollback.TaskID, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("恢复 STRM 调度模式失败: %s", strings.Join(errs, "; "))
	}
	return nil
}
