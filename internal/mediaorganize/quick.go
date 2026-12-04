package mediaorganize

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"litepan/internal/domain"
)

const (
	quickTaskPrefix = "quick-"
	quickTaskTTL    = 2 * time.Hour
	maxQuickTasks   = 8
)

type quickTask struct {
	task      domain.MediaOrganizeTask
	plan      []byte
	expiresAt time.Time
}

func isQuickTaskID(id string) bool {
	return strings.HasPrefix(id, quickTaskPrefix)
}

func (s *Service) CreateQuickTask(task *domain.MediaOrganizeTask, sourceParentID *string, directToTarget bool) (*domain.MediaOrganizeTask, error) {
	if err := s.validateTaskForSave(task); err != nil {
		return nil, err
	}
	cfg, err := s.loadTaskConfig(task)
	if err != nil {
		return nil, err
	}
	source := stringFromAny(cfg["target_directory"])
	sourceID := stringFromAny(cfg["target_directory_id"])
	if !strings.HasPrefix(source, "/") || path.Clean(source) == "/" || strings.TrimSpace(sourceID) == "" {
		return nil, domain.Errorf(domain.CodeValidation, "请选择要整理的目录")
	}
	switch stringFromAny(cfg["action_type"]) {
	case "rename":
	case "move":
		target := stringFromAny(cfg["target_root"])
		if !strings.HasPrefix(target, "/") {
			return nil, domain.Errorf(domain.CodeValidation, "请选择整理的目标目录")
		}
		source, target = path.Clean(source), path.Clean(target)
		targetID := strings.TrimSpace(stringFromAny(cfg["target_root_id"]))
		if targetID == "" {
			if target != "/" {
				return nil, domain.Errorf(domain.CodeValidation, "请选择整理的目标目录")
			}
			targetID = "0"
		}
		if sourceID == targetID || target == source || strings.HasPrefix(target, source+"/") {
			return nil, domain.Errorf(domain.CodeValidation, "目标目录不能是整理目录或其中的子目录")
		}
		cfg["target_root_id"] = targetID
		if directToTarget {
			cfg["direct_to_target"] = true
		}
	default:
		return nil, domain.Errorf(domain.CodeValidation, "不支持的整理方式")
	}
	if sourceParentID != nil {
		parentID := strings.TrimSpace(*sourceParentID)
		if parentID == "" {
			parentID = "0"
		}
		cfg["source_parent_id"] = parentID
	}
	task.Config, err = json.Marshal(cfg)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneQuickTasksLocked()
	if len(s.quickTasks) >= maxQuickTasks {
		return nil, domain.Errorf(domain.CodeValidation, "一次性整理过多，请关闭已有的整理窗口后重试")
	}
	task.ID = quickTaskPrefix + uuid.NewString()
	task.Status = domain.MediaOrganizeStatusIdle
	s.quickTasks[task.ID] = &quickTask{task: *task, expiresAt: time.Now().Add(quickTaskTTL)}
	return task, nil
}

func (s *Service) pruneQuickTasksLocked() {
	now := time.Now()
	for id, quick := range s.quickTasks {
		if _, running := s.running[id]; !running && !now.Before(quick.expiresAt) {
			s.removeQuickTaskLocked(id)
		}
	}
}

func (s *Service) removeQuickTaskLocked(id string) {
	delete(s.quickTasks, id)
	delete(s.taskLogs, id)
	delete(s.taskProgress, id)
	delete(s.stopRequests, id)
}

func (s *Service) getQuickTask(id string) (*domain.MediaOrganizeTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneQuickTasksLocked()
	quick := s.quickTasks[id]
	if quick == nil {
		return nil, quickTaskExpired()
	}
	task := quick.task
	return &task, nil
}

func (s *Service) deleteQuickTask(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, running := s.running[id]; running {
		return domain.Errorf(domain.CodeValidation, "整理仍在进行，请等待结束")
	}
	s.removeQuickTaskLocked(id)
	return nil
}

func (s *Service) updateRunTask(ctx context.Context, task *domain.MediaOrganizeTask) error {
	if !isQuickTaskID(task.ID) {
		return s.repo.Update(ctx, task)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if quick := s.quickTasks[task.ID]; quick != nil {
		quick.task = *task
	}
	return nil
}

func (s *Service) loadQuickPlan(id string) (*Plan, error) {
	s.mu.Lock()
	s.pruneQuickTasksLocked()
	quick := s.quickTasks[id]
	if quick == nil {
		s.mu.Unlock()
		return nil, quickTaskExpired()
	}
	data := quick.plan
	s.mu.Unlock()
	if len(data) == 0 {
		return nil, nil
	}
	return ParsePlan(data)
}

func (s *Service) storeQuickPlan(id string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	quick := s.quickTasks[id]
	if quick == nil {
		return quickTaskExpired()
	}
	quick.plan = data
	return nil
}

func (s *Service) claimQuickPlanEdit(id string) (func(), error) {
	if !isQuickTaskID(id) {
		return func() {}, nil
	}
	if !s.beginRun(id, 0) {
		return nil, domain.Errorf(domain.CodeValidation, "整理正在进行或已过期")
	}
	return func() { s.finishRun(id) }, nil
}

func quickTaskExpired() error {
	return domain.Errorf(domain.CodeNotFound, "一次性整理已关闭或过期，请从文件列表重新打开")
}
