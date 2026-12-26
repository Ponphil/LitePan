package automation

import (
	"context"
	"strings"
	"time"

	"litepan/internal/domain"
	"litepan/internal/startupwait"
)

const schedulerInterval = 10 * time.Second
const startupDelayAfterAuth = 15 * time.Second
const runStatusWriteTimeout = 5 * time.Second

func (s *Service) Start(ctx context.Context) {
	if s == nil || s.rules == nil {
		return
	}
	s.mu.Lock()
	if s.started || s.stopping {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.startupReady = false
	appCtx, cancel := context.WithCancel(ctx)
	s.appCtx, s.stopApp = appCtx, cancel
	gate := s.startupGate
	s.mu.Unlock()
	if s.runs != nil {
		writeCtx, cancelWrite := context.WithTimeout(appCtx, runStatusWriteTimeout)
		err := s.runs.InterruptRunning(writeCtx, time.Now(), "上次程序退出时联动执行中断")
		cancelWrite()
		if err != nil {
			s.log.Warn("恢复上次联动运行记录失败", "err", err)
		}
	}
	go func() {
		if !startupwait.Ready(appCtx, gate) {
			return
		}
		if gate != nil && !startupwait.Delay(appCtx, startupDelayAfterAuth) {
			return
		}
		s.releaseStartupQueue()
		s.schedulerLoop(appCtx)
	}()
}

func (s *Service) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.stopping = true
	s.pendingRuns = nil
	clear(s.pendingCount)
	if s.stopApp != nil {
		s.stopApp()
	}
	done := s.runDone
	s.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) schedulerLoop(ctx context.Context) {
	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()
	s.scheduleOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.scheduleOnce(ctx)
		}
	}
}

func (s *Service) scheduleOnce(ctx context.Context) {
	rules, err := s.rules.List(ctx, false)
	if err != nil {
		s.log.Warn("读取自动化调度列表失败", "err", err)
		return
	}
	now := time.Now()
	for _, rule := range rules {
		if rule == nil || rule.Status != domain.AutomationStatusRunning {
			continue
		}
		switch rule.TriggerType {
		case domain.AutomationTriggerDaily, domain.AutomationTriggerInterval, domain.AutomationTriggerAdvanced:
		default:
			continue
		}
		cfg := decodeMap(rule.TriggerConfig)
		nextRun := rule.NextRunAt
		if nextRun.IsZero() {
			nextRun = computeNextRun(rule.TriggerType, cfg, now)
		} else if rule.TriggerType == domain.AutomationTriggerDaily {
			nextRun = normalizeDailyRun(cfg, nextRun)
		}
		if nextRun.IsZero() {
			continue
		}
		due := !nextRun.After(now)
		if due {
			nextRun = advanceNextRunPast(rule.TriggerType, cfg, nextRun, now)
			if !nextRun.After(now) {
				continue
			}
		} else if nextRun.Equal(rule.NextRunAt) {
			continue
		}
		updated, err := s.rules.UpdateSchedule(ctx, rule, rule.Status, nextRun)
		if err != nil {
			s.log.Warn("更新下次运行时间失败", "rule_id", rule.ID, "err", err)
			continue
		}
		if updated && due {
			s.submitRun(rule.ID, "schedule", true)
		}
	}
}

// advanceNextRunPast 把停机期间错过的多次计划合并为一次补跑，并把下次时间推到现在之后。
func advanceNextRunPast(triggerType string, cfg map[string]any, current, now time.Time) time.Time {
	for steps := 0; steps < 100000 && !current.After(now); steps++ {
		next := advanceNextRun(triggerType, cfg, current)
		if next.IsZero() || !next.After(current) {
			break
		}
		current = next
	}
	if !current.After(now) {
		// 极端长时间停机（或异常旧时间）越过循环上限时，必须保证下次时间能推进到未来。
		current = computeNextRun(triggerType, cfg, now)
	}
	return current
}

func computeNextRun(triggerType string, cfg map[string]any, base time.Time) time.Time {
	switch triggerType {
	case domain.AutomationTriggerDaily:
		h, m := parseClock(anyString(cfg["time"]))
		next := time.Date(base.Year(), base.Month(), base.Day(), h, m, 0, 0, base.Location())
		if !next.After(base) {
			next = next.Add(24 * time.Hour)
		}
		return next
	case domain.AutomationTriggerInterval:
		return computeIntervalStartRun(cfg, base)
	case domain.AutomationTriggerAdvanced:
		return nextAdvancedRun(cfg, base)
	default:
		return time.Time{}
	}
}

func advanceNextRun(triggerType string, cfg map[string]any, current time.Time) time.Time {
	if current.IsZero() {
		return time.Time{}
	}
	switch triggerType {
	case domain.AutomationTriggerDaily:
		return advanceDailyRun(cfg, current)
	case domain.AutomationTriggerInterval:
		return advanceIntervalRun(cfg, current)
	case domain.AutomationTriggerAdvanced:
		return nextAdvancedRun(cfg, current)
	default:
		return time.Time{}
	}
}

func nextAdvancedRun(cfg map[string]any, base time.Time) time.Time {
	base = wallClockTime(base)
	h, m := parseClock(anyString(cfg["time"]))
	mode := anyString(cfg["schedule_mode"])
	selected := map[int]bool{}
	key := "weekdays"
	if mode == "monthly" {
		key = "month_days"
	}
	if values, ok := cfg[key].([]any); ok {
		for _, value := range values {
			selected[anyInt(value)] = true
		}
	}
	for day := 0; day <= 366; day++ {
		date := base.AddDate(0, 0, day)
		candidate := time.Date(date.Year(), date.Month(), date.Day(), h, m, 0, 0, date.Location())
		if !candidate.After(base) {
			continue
		}
		matches := selected[int(candidate.Weekday())]
		if candidate.Weekday() == time.Sunday {
			matches = selected[7]
		}
		if mode == "monthly" {
			matches = selected[candidate.Day()]
		}
		if matches {
			return candidate
		}
	}
	return time.Time{}
}

func advanceDailyRun(cfg map[string]any, current time.Time) time.Time {
	return advanceDailyRunAt(wallClockTime(current), cfg)
}

func advanceDailyRunAt(current time.Time, cfg map[string]any) time.Time {
	h, m := parseClock(anyString(cfg["time"]))
	nextDay := current.AddDate(0, 0, 1)
	return time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), h, m, 0, 0, nextDay.Location())
}

func normalizeDailyRun(cfg map[string]any, scheduled time.Time) time.Time {
	return normalizeDailyRunAt(cfg, wallClockTime(scheduled))
}

func normalizeDailyRunAt(cfg map[string]any, scheduled time.Time) time.Time {
	h, m := parseClock(anyString(cfg["time"]))
	if scheduled.Hour() == h && scheduled.Minute() == m {
		return scheduled
	}
	return time.Date(scheduled.Year(), scheduled.Month(), scheduled.Day(), h, m, 0, 0, scheduled.Location())
}

func computeIntervalStartRun(cfg map[string]any, base time.Time) time.Time {
	base = wallClockTime(base)
	return computeIntervalStartRunAt(base, cfg)
}

func computeIntervalStartRunAt(base time.Time, cfg map[string]any) time.Time {
	h, m := parseClock(anyString(cfg["start_time"]))
	next := time.Date(base.Year(), base.Month(), base.Day(), h, m, 0, 0, base.Location())
	if next.After(base) {
		return next
	}
	nextDay := next.AddDate(0, 0, 1)
	return time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), h, m, 0, 0, nextDay.Location())
}

func advanceIntervalRun(cfg map[string]any, current time.Time) time.Time {
	current = wallClockTime(current)
	return advanceIntervalRunAt(current, cfg)
}

func advanceIntervalRunAt(current time.Time, cfg map[string]any) time.Time {
	h, m := parseClock(anyString(cfg["start_time"]))
	interval := clampInt(anyInt(cfg["interval_hours"]), 1, 24*365)
	candidate := current.Add(time.Duration(interval) * time.Hour)
	if interval > 24 {
		return candidate
	}
	if sameLocalDay(candidate, current) {
		return candidate
	}
	nextDay := current.AddDate(0, 0, 1)
	return time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), h, m, 0, 0, nextDay.Location())
}

func sameLocalDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func wallClockTime(t time.Time) time.Time {
	return wallClockTimeIn(t, time.Local)
}

func wallClockTimeIn(t time.Time, fallback *time.Location) time.Time {
	if t.IsZero() {
		return t
	}
	loc := t.Location()
	if loc == nil || loc == time.UTC {
		loc = fallback
	}
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc)
}

func parseClock(text string) (int, int) {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) != 2 {
		return 0, 0
	}
	return clampInt(anyInt(parts[0]), 0, 23), clampInt(anyInt(parts[1]), 0, 59)
}
