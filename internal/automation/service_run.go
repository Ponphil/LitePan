package automation

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/embyproxy"
	"litepan/internal/fnosproxy"
	"litepan/internal/strmscrape"
)

type actionResult struct {
	Status  string `json:"status"`
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type runStep struct {
	Index     int    `json:"index"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Condition string `json:"condition"`
	actionResult
}

func (s *Service) RunAsync(ctx context.Context, id int64, triggerSource string) (map[string]any, error) {
	res := s.submitRun(id, triggerSource, false)
	if res.stopped {
		return nil, domain.Errorf(domain.CodeInternal, "自动联动正在停止")
	}
	return map[string]any{
		"rule_id":        id,
		"submitted":      true,
		"trigger_source": triggerSource,
		"queued":         res.queued,
	}, nil
}

func (s *Service) runRule(queued queuedRun) {
	id, triggerSource := queued.ruleID, queued.triggerSource
	defer s.endRun(id)
	s.mu.Lock()
	parent := s.appCtx
	s.mu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Hour)
	defer cancel()

	rule, err := s.rules.Get(ctx, id)
	if err != nil {
		s.log.Warn("读取自动化规则失败", "rule_id", id, "err", err)
		return
	}
	if triggerSource != "manual" && rule.Status != domain.AutomationStatusRunning {
		return
	}
	if queued.organize != nil && !matchesOrganizeCompleted(rule, *queued.organize) {
		return
	}
	if queued.strmUpdated != nil && !matchesStrmUpdated(rule, *queued.strmUpdated) {
		return
	}
	actions := decodeActions(rule.Actions)
	steps := make([]runStep, 0, len(actions))
	run := &domain.AutomationRun{
		RuleID:        id,
		TriggerSource: triggerSource,
		Status:        domain.AutomationRunRunning,
		StartedAt:     time.Now(),
		Result:        mustJSON(map[string]any{"steps": steps}),
	}
	runID, err := s.runs.Create(ctx, run)
	if err != nil {
		s.log.Warn("创建自动化运行记录失败", "rule_id", id, "err", err)
		return
	}
	run.ID = runID

	previousSuccess := true
	message := "执行完成"
	status := domain.AutomationRunSuccess
	for i, action := range actions {
		if ctx.Err() != nil {
			break
		}
		step := runStep{
			Index:     i,
			Type:      action.Type,
			Name:      actionDisplayName(action),
			Condition: normalizedCondition(action, i),
		}
		if shouldRunAction(step.Condition, previousSuccess) {
			s.setRunningStep(id, i, step.Name, step.Type)
			if action.Type == domain.AutomationActionNotify {
				step.actionResult = s.runNotify(ctx, rule, parseNotifyActionParams(action.Params), steps)
			} else {
				step.actionResult = s.executeAction(ctx, action, actions[i+1:])
				// 后续条件只看最近一次实际执行的业务结果，通知和条件跳过都不改变它。
				previousSuccess = step.Success
			}
			if step.Status == domain.AutomationRunPartial && status == domain.AutomationRunSuccess {
				status = domain.AutomationRunPartial
				message = fmt.Sprintf("第 %d 步「%s」部分完成", i+1, step.Name)
			}
			if step.Status == domain.AutomationRunFailed {
				status = domain.AutomationRunFailed
				if msg := strings.TrimSpace(step.Message); msg != "" {
					message = msg
				}
			}
		} else {
			step.actionResult = actionResult{Status: "skipped", Success: true, Message: "条件未满足，已跳过"}
		}
		steps = append(steps, step)
	}
	if err := ctx.Err(); err != nil {
		status = domain.AutomationRunFailed
		message = "联动执行已中断"
		if err == context.DeadlineExceeded {
			message = "联动执行超时，已中断"
		}
	}
	run.Status = status
	run.Message = message
	run.Result = mustJSON(map[string]any{"steps": steps})
	run.FinishedAt = time.Now()
	// 取消执行后仍需保存记录。
	writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), runStatusWriteTimeout)
	defer cancelWrite()
	if err := s.runs.Update(writeCtx, run); err != nil {
		s.log.Warn("保存联动运行记录失败", "rule_id", id, "run_id", runID, "err", err)
	}
	if err := s.rules.UpdateLastRun(writeCtx, run); err != nil {
		s.log.Warn("保存联动最近一次运行结果失败", "rule_id", id, "run_id", runID, "err", err)
	}
}

func (s *Service) executeAction(ctx context.Context, action RuleAction, following []RuleAction) actionResult {
	switch action.Type {
	case domain.AutomationActionCacheClear:
		return s.runCacheClear(ctx, following)
	case domain.AutomationActionDelay:
		return s.runDelay(ctx, parseDelaySeconds(action.Params))
	case domain.AutomationActionOrganize:
		return s.runOrganize(ctx, parseOrganizeActionParams(action.Params))
	case domain.AutomationActionStrm:
		return s.runStrm(ctx, parseStrmScanParams(action.Params))
	case domain.AutomationActionStrmScrape:
		return s.runStrmScrape(ctx, parseStrmScrapeActionParams(action.Params))
	case domain.AutomationActionEmbyRefresh:
		return s.runEmbyRefresh(ctx, parseEmbyActionParams(action.Params))
	case domain.AutomationActionEmbyCompleteMediaInfo:
		return s.runEmbyCompleteMediaInfo(ctx, parseEmbyActionParams(action.Params))
	case domain.AutomationActionFnosScan:
		return s.runFnosLibraryAction(ctx, parseFnosLibraryActionParams(action.Params), false)
	case domain.AutomationActionFnosRefreshMetadata:
		return s.runFnosLibraryAction(ctx, parseFnosLibraryActionParams(action.Params), true)
	case domain.AutomationActionFnosCompleteMediaInfo:
		return s.runFnosCompleteMediaInfo(ctx, parseFnosLibraryActionParams(action.Params))
	case domain.AutomationActionNotify:
		return s.runNotify(ctx, nil, parseNotifyActionParams(action.Params), nil)
	default:
		return actionFailure("动作类型不支持")
	}
}

func (s *Service) runNotify(ctx context.Context, rule *domain.AutomationRule, params notifyActionParams, completed []runStep) actionResult {
	if s.notifier == nil {
		return actionFailure("通知服务未就绪")
	}
	level := "success"
	statusLabel := "执行完成"
	for _, step := range completed {
		switch step.Status {
		case domain.AutomationRunFailed:
			level = "error"
			statusLabel = "执行失败"
		case domain.AutomationRunPartial:
			if level != "error" {
				level = "warning"
				statusLabel = "部分完成"
			}
		}
	}
	ruleName := "自动联动"
	var ruleID int64
	if rule != nil {
		if strings.TrimSpace(rule.Name) != "" {
			ruleName = rule.Name
		}
		ruleID = rule.ID
	}
	title := params.title
	if title == "" {
		title = fmt.Sprintf("自动联动「%s」%s", ruleName, statusLabel)
	}
	var lines []string
	if params.message != "" {
		lines = append(lines, params.message)
	}
	for _, step := range completed {
		icon := "✅"
		switch step.Status {
		case domain.AutomationRunFailed:
			icon = "❌"
		case domain.AutomationRunPartial:
			icon = "⚠️"
		case "skipped":
			icon = "⏭️"
		}
		line := fmt.Sprintf("%s %s", icon, step.Name)
		if msg := strings.TrimSpace(step.Message); msg != "" {
			line += "：" + msg
		}
		lines = append(lines, line)
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = fmt.Sprintf("规则「%s」已触发通知", ruleName)
	}
	s.notifier.Notify(ctx, level, domain.NotificationCategoryAutomation, title, body, 0, ruleID)
	return actionSuccess("已生成通知", map[string]any{"title": title, "level": level})
}

func (s *Service) runCacheClear(ctx context.Context, following []RuleAction) actionResult {
	if s.files == nil {
		return actionFailure("文件服务未就绪")
	}
	accountIDs := s.collectCacheClearAccountIDs(ctx, following)
	if len(accountIDs) == 0 {
		return actionFailure("刷新目录后面需要有整理任务或 STRM 任务")
	}
	for _, accountID := range accountIDs {
		s.files.InvalidateDirectoryCaches(accountID)
	}
	return actionSuccess(fmt.Sprintf("已刷新 %d 个账号的目录缓存", len(accountIDs)), map[string]any{"account_ids": accountIDs})
}

func (s *Service) collectCacheClearAccountIDs(ctx context.Context, actions []RuleAction) []int64 {
	accountIDs := make([]int64, 0)
	seen := make(map[int64]struct{})
	addAccount := func(accountID int64) {
		if accountID <= 0 {
			return
		}
		if _, exists := seen[accountID]; exists {
			return
		}
		seen[accountID] = struct{}{}
		accountIDs = append(accountIDs, accountID)
	}
	for _, action := range actions {
		switch action.Type {
		case domain.AutomationActionOrganize:
			taskID := parseOrganizeActionParams(action.Params).taskID
			if s.organize == nil || taskID == "" {
				continue
			}
			task, err := s.organize.GetTask(ctx, taskID)
			if err != nil {
				continue
			}
			accountID := task.AccountID
			if accountID <= 0 {
				accountID = int64(anyInt(decodeMap(task.Config)["account_id"]))
			}
			addAccount(accountID)
		case domain.AutomationActionStrm:
			taskID := parseStrmScanParams(action.Params).taskID
			if s.strm == nil || taskID <= 0 {
				continue
			}
			task, err := s.strm.GetTask(ctx, taskID)
			if err != nil {
				continue
			}
			addAccount(task.AccountID)
		}
	}
	return accountIDs
}

func (s *Service) runDelay(ctx context.Context, seconds int) actionResult {
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return actionFailure("等待被取消")
	case <-timer.C:
		return actionSuccess(fmt.Sprintf("已等待 %d 秒", seconds), map[string]any{"seconds": seconds})
	}
}

func (s *Service) runOrganize(ctx context.Context, params organizeActionParams) actionResult {
	taskID := params.taskID
	if taskID == "" {
		return actionFailure("未选择整理任务")
	}
	task, err := s.organize.GetTask(ctx, taskID)
	if err != nil {
		return actionFailure(err.Error())
	}
	if s.organize.IsRunning(taskID) {
		return actionFailure("整理任务正在执行中")
	}
	started, err := s.organize.RunTaskForAutomation(ctx, taskID)
	if err != nil {
		return actionFailure(err.Error())
	}
	runVersion, _ := started["run_version"].(uint64)
	for s.organize.IsRunning(taskID) {
		select {
		case <-ctx.Done():
			return actionFailure("整理任务等待被取消")
		case <-time.After(2 * time.Second):
		}
	}
	version, status, summary, ok := s.organize.TaskRunOutcome(taskID)
	runCompleted := ok && version == runVersion && status != domain.MediaOrganizeStatusError
	if !ok || version != runVersion {
		summary = map[string]any{}
	}
	outcome := evaluateOrganizeAction(summary, params.maxRiskPercent, runCompleted)
	stepStatus := ternaryStatus(outcome.success)
	if outcome.success && outcome.abnormalSkipped > 0 {
		stepStatus = "partial"
	}
	data := map[string]any{
		"task_id":          task.ID,
		"name":             task.TaskName,
		"summary":          summary,
		"risk_percent":     outcome.riskPercent,
		"max_risk_percent": outcome.maxRiskPercent,
		"abnormal_skipped": outcome.abnormalSkipped,
		"normal_skipped":   outcome.normalSkipped,
		"risk_total":       outcome.riskTotal,
	}
	return actionResult{Status: stepStatus, Success: outcome.success, Message: outcome.message, Data: data}
}

type organizeActionOutcome struct {
	success         bool
	message         string
	riskPercent     float64
	maxRiskPercent  int
	abnormalSkipped int
	normalSkipped   int
	riskTotal       int
}

func evaluateOrganizeAction(summary map[string]any, maxRisk int, runCompleted bool) organizeActionOutcome {
	total := max(0, anyInt(summary["total"]))
	failed := max(0, anyInt(summary["failed"]))
	scanFailed := anyInt(summary["scan_failed_dirs"])
	skipped := max(0, anyInt(summary["skipped"]))
	normalSkipped := max(0, anyInt(summary["normal_skipped"]))
	abnormalSkipped := max(0, skipped-normalSkipped)
	if summary["abnormal_skipped"] != nil {
		abnormalSkipped = max(0, anyInt(summary["abnormal_skipped"]))
	}
	riskTotal := max(0, total-normalSkipped)
	risk := 0.0
	if riskTotal > 0 {
		risk = math.Round(float64(failed+abnormalSkipped)/float64(riskTotal)*10000) / 100
	}
	stopped, _ := summary["stopped"].(bool)
	success := runCompleted && !stopped && failed == 0 && scanFailed == 0 && risk <= float64(maxRisk)
	message := "整理完成，异常比例 " + strconv.FormatFloat(risk, 'f', -1, 64) + "%"
	switch {
	case !runCompleted:
		message = "整理任务未正常完成"
	case stopped:
		message = "整理任务已停止"
	case scanFailed > 0:
		message = fmt.Sprintf("整理扫描不完整，%d 个目录读取失败", scanFailed)
	case failed > 0:
		message = fmt.Sprintf("整理存在失败项：%d 个", failed)
	case risk > float64(maxRisk):
		message = fmt.Sprintf("整理异常比例 %s%% 超过允许值 %d%%", strconv.FormatFloat(risk, 'f', -1, 64), maxRisk)
	}
	if abnormalSkipped > 0 {
		message += fmt.Sprintf("（需关注 %d 项 / 需处理 %d 项，详情见整理日志）", abnormalSkipped, riskTotal)
	}
	return organizeActionOutcome{
		success:         success,
		message:         message,
		riskPercent:     risk,
		maxRiskPercent:  maxRisk,
		abnormalSkipped: abnormalSkipped,
		normalSkipped:   normalSkipped,
		riskTotal:       riskTotal,
	}
}

func (s *Service) runStrm(ctx context.Context, params strmScanParams) actionResult {
	taskID := params.taskID
	if taskID <= 0 {
		return actionFailure("未选择 STRM 任务")
	}
	task, beforeRun, err := s.strm.RunTaskNowWithVersion(ctx, taskID, params.runMode, domain.StrmRunAutomation)
	if err != nil {
		return actionFailure(err.Error())
	}
	for {
		completed, active, outcome, ok := s.strm.TaskRunOutcome(taskID)
		if completed > beforeRun {
			if !ok {
				return actionFailure("STRM 任务未正常完成")
			}
			success := outcome.Success
			status := ternaryStatus(success)
			message := "STRM 任务执行完成"
			if outcome.LastScanStatus == "partial" || outcome.LastScanStatus == "protected" {
				status = "partial"
				message = "STRM 任务部分完成：" + outcome.ErrorMessage
			} else if !success {
				if outcome.LastScanStatus == "stopped" {
					message = "STRM 任务已停止"
				} else if msg := strings.TrimSpace(outcome.ErrorMessage); msg != "" {
					message = msg
				} else {
					message = "STRM 任务执行失败"
				}
			}
			data := map[string]any{
				"task_id":          task.ID,
				"name":             task.Name,
				"last_scan_status": outcome.LastScanStatus,
			}
			return actionResult{Status: status, Success: success, Message: message, Data: data}
		}
		if !active {
			return actionFailure("STRM 任务未执行或已停止")
		}
		select {
		case <-ctx.Done():
			return actionFailure("STRM 任务等待被取消")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

type strmScrapeTaskOutcome struct {
	TaskID   int64
	TaskName string
	Status   string
	Success  bool
	Message  string
	Progress strmscrape.Progress
	RunError string
}

func (s *Service) runStrmScrape(ctx context.Context, params strmScrapeActionParams) actionResult {
	if s.strmScrape == nil {
		return actionFailure("STRM 刮削服务未就绪")
	}
	if params.taskID < 0 {
		return actionFailure("STRM 任务 ID 无效")
	}
	if s.strm == nil {
		return actionFailure("STRM 服务未就绪")
	}
	if params.taskID > 0 {
		task, err := s.strm.GetTask(ctx, params.taskID)
		if err != nil {
			return actionFailure(err.Error())
		}
		outcome, err := s.scrapeStrmTask(ctx, task, params)
		if err != nil {
			if ctx.Err() != nil {
				return actionFailure("本地 STRM 元数据生成等待被取消")
			}
			return actionFailure(err.Error())
		}
		if outcome.Progress.Canceled {
			return actionFailure("STRM 刮削已停止")
		}
		return strmScrapeTaskResult(outcome, params)
	}
	tasks, err := s.strm.ListTasks(ctx)
	if err != nil {
		return actionFailure(err.Error())
	}
	enabled := make([]*domain.StrmTask, 0, len(tasks))
	for _, task := range tasks {
		if task == nil {
			continue
		}
		// 运行中的任务或正在生成当前目录的 active 任务仍占用文件锁；本轮跳过。
		if task.Status == domain.StrmStatusActive && !s.strm.IsTaskFileOperationBusy(task.ID) {
			enabled = append(enabled, task)
		}
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].ID < enabled[j].ID })
	if len(enabled) == 0 {
		return actionFailure("没有可刮削的 STRM 任务")
	}
	outcomes := make([]strmScrapeTaskOutcome, 0, len(enabled))
	for _, task := range enabled {
		if err := ctx.Err(); err != nil {
			return actionFailure("本地 STRM 元数据生成等待被取消")
		}
		// 快照之后用户可能暂停/禁用了任务，真正开始前重新确认当前状态。
		fresh, err := s.strm.GetTask(ctx, task.ID)
		if err != nil {
			if ctx.Err() != nil {
				return actionFailure("本地 STRM 元数据生成等待被取消")
			}
			if appErr, ok := domain.AsAppError(err); ok && appErr.Code == domain.CodeNotFound {
				continue
			}
			outcomes = append(outcomes, strmScrapeTaskOutcome{
				TaskID: task.ID, TaskName: task.Name, Status: "failed", Message: err.Error(), RunError: err.Error(),
			})
			continue
		}
		if fresh == nil || fresh.Status != domain.StrmStatusActive || s.strm.IsTaskFileOperationBusy(task.ID) {
			continue
		}
		task = fresh
		outcome, err := s.scrapeStrmTask(ctx, task, params)
		if err != nil {
			if ctx.Err() != nil {
				return actionFailure("本地 STRM 元数据生成等待被取消")
			}
			outcomes = append(outcomes, strmScrapeTaskOutcome{
				TaskID: task.ID, TaskName: task.Name, Status: "failed", Message: err.Error(), RunError: err.Error(),
			})
			continue
		}
		if outcome.Progress.Canceled {
			return actionFailure("STRM 刮削已停止")
		}
		if outcome.Progress.NoWork {
			outcome.Status = "skipped"
			outcome.Success = true
			outcome.Message = strings.TrimSpace(outcome.Progress.Message)
			if outcome.Message == "" {
				outcome.Message = "没有可刮削的 STRM 文件，已跳过"
			}
		}
		outcomes = append(outcomes, outcome)
	}
	if len(outcomes) == 0 {
		return actionFailure("没有可刮削的 STRM 任务")
	}
	return strmScrapeAllTasksResult(outcomes, params)
}

func (s *Service) scrapeStrmTask(ctx context.Context, task *domain.StrmTask, params strmScrapeActionParams) (strmScrapeTaskOutcome, error) {
	if err := s.strmScrape.RunAsync(ctx, strmscrape.RunRequest{
		StrmTaskID: task.ID,
		WriteMode:  params.writeMode,
	}); err != nil {
		return strmScrapeTaskOutcome{}, err
	}
	for {
		progress := s.strmScrape.GetProgress()
		if !progress.Running {
			status, success := strmScrapeOutcome(progress, params.failurePolicy)
			return strmScrapeTaskOutcome{
				TaskID: task.ID, TaskName: task.Name, Status: status, Success: success,
				Message: strmScrapeMessage(progress, status), Progress: progress,
			}, nil
		}
		select {
		case <-ctx.Done():
			s.strmScrape.Stop()
			return strmScrapeTaskOutcome{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func strmScrapeMessage(progress strmscrape.Progress, status string) string {
	message := strings.TrimSpace(progress.Message)
	if message == "" {
		if strings.TrimSpace(progress.Error) == "" {
			message = "本地 STRM 元数据生成完成"
		} else {
			message = "本地 STRM 元数据生成失败"
		}
	}
	if errMsg := strings.TrimSpace(progress.Error); errMsg != "" {
		message = errMsg
	} else if status == "partial" {
		message = fmt.Sprintf("%s（按设置继续联动）", message)
	}
	return message
}

func strmScrapeTaskResult(outcome strmScrapeTaskOutcome, params strmScrapeActionParams) actionResult {
	progress := outcome.Progress
	data := map[string]any{
		"task_id":        outcome.TaskID,
		"name":           outcome.TaskName,
		"total":          progress.Total,
		"done":           progress.Done,
		"skipped":        progress.Skipped,
		"failed":         progress.Failed,
		"failure_policy": params.failurePolicy,
	}
	return actionResult{Status: outcome.Status, Success: outcome.Success, Message: outcome.Message, Data: data}
}

func strmScrapeAllTasksResult(outcomes []strmScrapeTaskOutcome, params strmScrapeActionParams) actionResult {
	aggregate := strmscrape.Progress{}
	tasks := make([]map[string]any, 0, len(outcomes))
	var runErrors []string
	skippedTasks := 0
	for _, outcome := range outcomes {
		progress := outcome.Progress
		aggregate.Total += progress.Total
		aggregate.Done += progress.Done
		aggregate.Skipped += progress.Skipped
		aggregate.Failed += progress.Failed
		if outcome.Status == "skipped" {
			skippedTasks++
		} else if errMsg := strings.TrimSpace(progress.Error); errMsg != "" {
			runErrors = append(runErrors, fmt.Sprintf("%s: %s", outcome.TaskName, errMsg))
		}
		if outcome.RunError != "" {
			runErrors = append(runErrors, fmt.Sprintf("%s: %s", outcome.TaskName, outcome.RunError))
		}
		tasks = append(tasks, map[string]any{
			"task_id": outcome.TaskID, "name": outcome.TaskName, "status": outcome.Status,
			"success": outcome.Success, "message": outcome.Message,
			"total": progress.Total, "done": progress.Done, "skipped": progress.Skipped, "failed": progress.Failed,
		})
	}
	aggregate.Error = strings.Join(runErrors, "；")
	status, success := strmScrapeOutcome(aggregate, params.failurePolicy)
	succeeded := aggregate.Done - aggregate.Skipped - aggregate.Failed
	if succeeded < 0 {
		succeeded = 0
	}
	message := fmt.Sprintf("全部 %d 个STRM任务本地元数据生成完成：成功 %d，跳过 %d", len(outcomes), succeeded, aggregate.Skipped)
	if aggregate.Error != "" {
		message = fmt.Sprintf("%d 个STRM任务本地元数据生成未全部成功：%s", len(outcomes), aggregate.Error)
	} else if status == "partial" {
		message = fmt.Sprintf("全部 %d 个STRM任务本地元数据生成部分完成：成功 %d，跳过 %d，失败 %d（按设置继续联动）",
			len(outcomes), succeeded, aggregate.Skipped, aggregate.Failed)
	} else if status == "failed" {
		message = fmt.Sprintf("全部 %d 个STRM任务本地元数据生成失败：成功 %d，跳过 %d，失败 %d",
			len(outcomes), succeeded, aggregate.Skipped, aggregate.Failed)
	}
	if skippedTasks > 0 && aggregate.Error == "" {
		if aggregate.Done == 0 && aggregate.Failed == 0 && aggregate.Skipped == 0 {
			message = fmt.Sprintf("全部 %d 个STRM任务没有可刮削的 .strm 文件，已跳过", len(outcomes))
		} else {
			message += fmt.Sprintf("；跳过 %d 个无可刮削文件的任务", skippedTasks)
		}
	}
	data := map[string]any{
		"task_count":     len(outcomes),
		"skipped_tasks":  skippedTasks,
		"tasks":          tasks,
		"total":          aggregate.Total,
		"done":           aggregate.Done,
		"skipped":        aggregate.Skipped,
		"failed":         aggregate.Failed,
		"failure_policy": params.failurePolicy,
	}
	return actionResult{Status: status, Success: success, Message: message, Data: data}
}

func strmScrapeOutcome(progress strmscrape.Progress, policy string) (string, bool) {
	if strings.TrimSpace(progress.Error) != "" {
		return "failed", false
	}
	if progress.Failed <= 0 {
		return "success", true
	}
	allFailed := progress.Done-progress.Failed <= 0
	if policy == strmScrapeFailurePolicyAnyFailed ||
		(policy == strmScrapeFailurePolicyAllFailed && allFailed) {
		return "failed", false
	}
	return "partial", true
}

func (s *Service) runEmbyRefresh(ctx context.Context, params embyActionParams) actionResult {
	if s.emby == nil {
		return actionFailure("Emby/Jellyfin 服务未就绪")
	}
	req := embyproxy.RefreshRequest{
		ConfigID:  params.configID,
		Mode:      params.mode,
		LibraryID: params.libraryID,
	}
	result, err := s.emby.RefreshLibrary(ctx, req)
	if err != nil {
		return actionFailure(err.Error())
	}
	message := "已通知 Emby/Jellyfin 扫描全部媒体库"
	if result.Mode == "library" && result.LibraryName != "" {
		message = "已通知 Emby/Jellyfin 扫描媒体库：" + result.LibraryName
	}
	return actionSuccess(message, map[string]any{
		"emby_id":      result.ConfigID,
		"emby_name":    result.ConfigName,
		"mode":         result.Mode,
		"task_id":      result.TaskID,
		"library_id":   result.LibraryID,
		"library_name": result.LibraryName,
	})
}

func (s *Service) runEmbyCompleteMediaInfo(ctx context.Context, params embyActionParams) actionResult {
	if s.emby == nil {
		return actionFailure("Emby/Jellyfin 服务未就绪")
	}
	result, err := s.emby.CompleteMediaInfo(ctx, embyproxy.CompleteMediaInfoRequest{
		ConfigID:  params.configID,
		Mode:      params.mode,
		LibraryID: params.libraryID,
	})
	if err != nil {
		return actionFailure(err.Error())
	}
	status, success := "success", true
	message := fmt.Sprintf("已检查 %d 个条目，补全 %d 个", result.Scanned, result.Completed)
	if result.Missing == 0 {
		message = fmt.Sprintf("已检查 %d 个条目，媒体信息均完整", result.Scanned)
	} else if result.Failed > 0 || result.TimedOut > 0 || result.Unchanged > 0 {
		status = "partial"
		message = fmt.Sprintf("已检查 %d 个条目，补全 %d 个，仍缺失 %d 个，等待超时 %d 个，失败 %d 个", result.Scanned, result.Completed, result.Unchanged, result.TimedOut, result.Failed)
		if result.TimedOut > 0 {
			message += "；超时条目可能仍在 Emby/Jellyfin 后台处理"
		}
		if len(result.FailedItems) > 0 {
			names := result.FailedItems
			if len(names) > 3 {
				names = names[:3]
			}
			message += "；失败：" + strings.Join(names, "、")
			if len(result.FailedItems) > len(names) {
				message += fmt.Sprintf("等 %d 个", len(result.FailedItems))
			}
		}
		if result.Completed == 0 && result.TimedOut == 0 && result.Unchanged == 0 {
			status, success = "failed", false
		}
	}
	return actionResult{Status: status, Success: success, Message: message, Data: result}
}

func (s *Service) runFnosLibraryAction(ctx context.Context, params fnosLibraryActionParams, refreshMetadata bool) actionResult {
	if s.fnos == nil {
		return actionFailure("飞牛影视服务未就绪")
	}
	var err error
	message := "已通知飞牛影视扫描媒体库"
	if refreshMetadata {
		err = s.fnos.RefreshMetadata(ctx, params.libraryID, params.refreshMode)
		message = "已通知飞牛影视刷新元数据（仅补充缺失项）"
		if params.refreshMode == 0 {
			message = "已通知飞牛影视刷新元数据（替换全部）"
		}
	} else {
		err = s.fnos.ScanLibrary(ctx, params.libraryID)
	}
	if err != nil {
		return actionFailure(err.Error())
	}
	if params.libraryName != "" {
		message += "：" + params.libraryName
	}
	return actionSuccess(message, map[string]any{"library_id": params.libraryID, "library_name": params.libraryName})
}

func (s *Service) runFnosCompleteMediaInfo(ctx context.Context, params fnosLibraryActionParams) actionResult {
	if s.fnos == nil {
		return actionFailure("飞牛影视服务未就绪")
	}
	result, err := s.fnos.CompleteMediaInfo(ctx, fnosproxy.CompleteMediaInfoRequest{LibraryID: params.libraryID})
	if err != nil {
		return actionResult{Status: "failed", Message: err.Error(), Data: result}
	}
	status, success := "success", true
	scope := fmt.Sprintf("%d 个条目", result.Scanned)
	if result.LibraryID == "" {
		scope = fmt.Sprintf("全部 %d 个媒体库的 %d 个条目", result.Libraries, result.Scanned)
	}
	message := fmt.Sprintf("已检查%s，补全 %d 个", scope, result.Completed)
	if result.Missing == 0 {
		message = fmt.Sprintf("已检查%s，媒体信息均完整", scope)
	} else if result.Failed > 0 || result.TimedOut > 0 || result.Unchanged > 0 {
		status = "partial"
		message = fmt.Sprintf("已检查%s，补全 %d 个，仍缺失 %d 个，等待超时 %d 个，失败 %d 个",
			scope, result.Completed, result.Unchanged, result.TimedOut, result.Failed)
		if result.TimedOut > 0 {
			message += "；超时条目可能仍在飞牛影视后台处理"
		}
		if len(result.FailedItems) > 0 {
			names := result.FailedItems
			if len(names) > 3 {
				names = names[:3]
			}
			message += "；失败：" + strings.Join(names, "、")
			if len(result.FailedItems) > len(names) {
				message += fmt.Sprintf("等 %d 个", len(result.FailedItems))
			}
		}
		if result.Completed == 0 && result.TimedOut == 0 && result.Unchanged == 0 {
			status, success = "failed", false
		}
	}
	if result.Skipped > 0 {
		message += fmt.Sprintf("；跳过 %d 个不适用条目", result.Skipped)
	}
	return actionResult{Status: status, Success: success, Message: message, Data: result}
}

type submitRunResult struct {
	queued  bool
	stopped bool
}

func (s *Service) submitRun(ruleID int64, triggerSource string, dedupe bool) submitRunResult {
	return s.enqueueRun(queuedRun{ruleID: ruleID, triggerSource: triggerSource}, dedupe)
}

func (s *Service) enqueueRun(run queuedRun, dedupe bool) submitRunResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || (s.appCtx != nil && s.appCtx.Err() != nil) {
		return submitRunResult{stopped: true}
	}
	if dedupe && s.pendingCount[run.ruleID] > 0 {
		return submitRunResult{queued: true}
	}
	if !s.startupReady || s.runningRuleID != 0 {
		s.pendingRuns = append(s.pendingRuns, run)
		s.pendingCount[run.ruleID]++
		return submitRunResult{queued: true}
	}
	s.startRunLocked(run)
	return submitRunResult{}
}

func (s *Service) startRunLocked(run queuedRun) {
	s.runningRuleID = run.ruleID
	if s.runDone == nil {
		s.runDone = make(chan struct{})
	}
	go s.runRule(run)
}

func (s *Service) releaseStartupQueue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || (s.appCtx != nil && s.appCtx.Err() != nil) {
		return
	}
	s.startupReady = true
	if s.runningRuleID == 0 {
		if next := s.takePendingRunLocked(); next != nil {
			s.startRunLocked(*next)
		}
	}
}

func (s *Service) takePendingRunLocked() *queuedRun {
	if len(s.pendingRuns) == 0 {
		return nil
	}
	queued := s.pendingRuns[0]
	s.pendingRuns = s.pendingRuns[1:]
	if s.pendingCount[queued.ruleID] > 1 {
		s.pendingCount[queued.ruleID]--
	} else {
		delete(s.pendingCount, queued.ruleID)
	}
	return &queued
}

func (s *Service) endRun(ruleID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runningStep, ruleID)
	if s.runningRuleID != ruleID {
		return
	}
	if !s.stopping && (s.appCtx == nil || s.appCtx.Err() == nil) {
		if next := s.takePendingRunLocked(); next != nil {
			s.startRunLocked(*next)
			return
		}
	}
	s.runningRuleID = 0
	if s.runDone != nil {
		close(s.runDone)
		s.runDone = nil
	}
}

func (s *Service) setRunningStep(ruleID int64, index int, name, actionType string) {
	s.mu.Lock()
	s.runningStep[ruleID] = map[string]any{
		"index": index,
		"name":  name,
		"type":  actionType,
	}
	s.mu.Unlock()
}

func normalizedCondition(action RuleAction, index int) string {
	cond := strings.TrimSpace(action.Condition)
	if index == 0 || (action.Type == domain.AutomationActionNotify && cond == "") {
		return domain.AutomationConditionAlways
	}
	switch cond {
	case domain.AutomationConditionAlways, domain.AutomationConditionPrevSuccess, domain.AutomationConditionPrevFailed:
		return cond
	default:
		return domain.AutomationConditionPrevSuccess
	}
}

func shouldRunAction(condition string, previousSuccess bool) bool {
	switch condition {
	case domain.AutomationConditionAlways:
		return true
	case domain.AutomationConditionPrevFailed:
		return !previousSuccess
	default:
		return previousSuccess
	}
}

func actionDisplayName(action RuleAction) string {
	if name := strings.TrimSpace(action.Name); name != "" {
		return name
	}
	switch action.Type {
	case domain.AutomationActionDelay:
		return "等待"
	case domain.AutomationActionOrganize:
		return "目录整理"
	case domain.AutomationActionStrm:
		return "STRM 任务"
	case domain.AutomationActionStrmScrape:
		return "生成本地 STRM 元数据"
	case domain.AutomationActionCacheClear:
		return "刷新目录"
	case domain.AutomationActionEmbyRefresh:
		return "Emby/JF 扫库"
	case domain.AutomationActionEmbyCompleteMediaInfo:
		return "Emby/JF 补媒体信息"
	case domain.AutomationActionFnosScan:
		return "飞牛影视扫库"
	case domain.AutomationActionFnosRefreshMetadata:
		return "飞牛影视刷新元数据"
	case domain.AutomationActionFnosCompleteMediaInfo:
		return "飞牛影视补媒体信息"
	case domain.AutomationActionNotify:
		return "发送通知"
	default:
		return action.Type
	}
}
