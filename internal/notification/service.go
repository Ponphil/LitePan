package notification

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

// Sink 将通知事件异步投递给外部通知插件。
type Sink interface {
	DeliverNotification(ctx context.Context, event domain.NotificationDelivery)
}

const (
	sinkQueueSize = 64
	sinkTimeout   = 20 * time.Second
)

type Options struct {
	Repo     domain.NotificationRepository
	Accounts domain.AccountRepository
	Sink     Sink
	Log      *slog.Logger
}

type Service struct {
	repo     domain.NotificationRepository
	accounts domain.AccountRepository
	sink     Sink
	sinkCh   chan domain.NotificationDelivery
	log      *slog.Logger

	// subs 是未读数订阅者（前端 SSE 长连接）。每个通道带 1 个缓冲，
	// 推送采用非阻塞写：慢客户端只保留最新值，不会拖住发布方。
	subMu   sync.Mutex
	subs    map[int64]chan int
	nextSub int64
}

func NewService(opts Options) *Service {
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	s := &Service{
		repo:     opts.Repo,
		accounts: opts.Accounts,
		sink:     opts.Sink,
		log:      log,
		subs:     map[int64]chan int{},
	}
	if opts.Sink != nil {
		s.sinkCh = make(chan domain.NotificationDelivery, sinkQueueSize)
		go s.sinkLoop()
	}
	return s
}

func (s *Service) sinkLoop() {
	for event := range s.sinkCh {
		ctx, cancel := context.WithTimeout(context.Background(), sinkTimeout)
		s.sink.DeliverNotification(ctx, event)
		cancel()
	}
}

func (s *Service) enqueueSink(event domain.NotificationDelivery) {
	if s == nil || s.sinkCh == nil {
		return
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	select {
	case s.sinkCh <- event:
	default:
		s.log.Warn("外部通知投递队列已满，已丢弃", "event", event.Event, "title", event.Title)
	}
}

// Subscribe 订阅未读数变化，返回只读通道和退订函数；退订可重复调用。
func (s *Service) Subscribe() (<-chan int, func()) {
	if s == nil {
		closed := make(chan int)
		close(closed)
		return closed, func() {}
	}
	ch := make(chan int, 1)
	s.subMu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch
	s.subMu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.subMu.Lock()
			if current, ok := s.subs[id]; ok {
				delete(s.subs, id)
				close(current)
			}
			s.subMu.Unlock()
		})
	}
}

// publishUnread 重算未读数并推给所有订阅者。通知已落库后才调用，因此用独立上下文，
// 避免发布方请求结束时上下文已取消导致推送丢失。
func (s *Service) publishUnread() {
	if s == nil || s.repo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	count, err := s.repo.UnreadCount(ctx)
	if err != nil {
		return
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for _, ch := range s.subs {
		select {
		case ch <- count:
		default:
			// 缓冲中已有旧值时用最新值替换，避免突发通知后铃铛停留在旧数量。
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- count:
			default:
			}
		}
	}
}

func (s *Service) Register(bus *eventbus.Bus) {
	if s == nil || bus == nil {
		return
	}
	eventbus.Subscribe(bus, s.onAuthFailed)
	eventbus.Subscribe(bus, s.onAuthRecovered)
	eventbus.Subscribe(bus, s.onCreated)
	eventbus.Subscribe(bus, s.onOfflineCompleted)
	eventbus.Subscribe(bus, s.onOrganizeCompleted)
}

func (s *Service) List(ctx context.Context, limit, offset int) ([]*domain.Notification, error) {
	if s.repo == nil {
		return nil, domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	return s.repo.List(ctx, limit, offset)
}

func (s *Service) UnreadCount(ctx context.Context) (int, error) {
	if s.repo == nil {
		return 0, domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	return s.repo.UnreadCount(ctx)
}

func (s *Service) MarkRead(ctx context.Context, id int64) error {
	if s.repo == nil {
		return domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	if err := s.repo.MarkRead(ctx, id); err != nil {
		return err
	}
	s.publishUnread()
	return nil
}

func (s *Service) MarkAllRead(ctx context.Context) (int64, error) {
	if s.repo == nil {
		return 0, domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	n, err := s.repo.MarkAllRead(ctx)
	if err != nil {
		return 0, err
	}
	s.publishUnread()
	return n, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if s.repo == nil {
		return domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	s.publishUnread()
	return nil
}

func (s *Service) DeleteAll(ctx context.Context) (int64, error) {
	if s.repo == nil {
		return 0, domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	n, err := s.repo.DeleteAll(ctx)
	if err != nil {
		return 0, err
	}
	s.publishUnread()
	return n, nil
}

func (s *Service) DeleteByRef(ctx context.Context, category string, refID int64) (int64, error) {
	if s.repo == nil {
		return 0, domain.Errorf(domain.CodeInternal, "通知仓储未就绪")
	}
	n, err := s.repo.DeleteByRef(ctx, category, refID)
	if err != nil {
		return 0, err
	}
	s.publishUnread()
	return n, nil
}

func (s *Service) Notify(ctx context.Context, level, category, title, message string, accountID, refID int64) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	// 普通成功消息只外推，认证恢复仍在铃铛中与失效告警配对。
	if s.repo != nil && (level != "success" || category == "auth") {
		_, err := s.repo.Create(ctx, &domain.Notification{
			Level:     level,
			Category:  category,
			Title:     title,
			Message:   message,
			AccountID: accountID,
			RefID:     refID,
		})
		if err != nil {
			s.log.Warn("写入通知失败", "title", title, "err", err)
		} else {
			s.publishUnread()
		}
	}
	if s.sinkCh == nil {
		return
	}
	if category == domain.NotificationCategoryStrmScanWarn || category == domain.NotificationCategoryStrmScrapeWarn {
		message, _, _ = strings.Cut(message, domain.NotificationDetailSeparator)
	}
	s.enqueueSink(domain.NotificationDelivery{
		Event:       "notification",
		Level:       level,
		Category:    category,
		Title:       title,
		Message:     message,
		AccountID:   accountID,
		AccountName: s.accountName(ctx, accountID),
		RefID:       refID,
	})
}

func (s *Service) onAuthFailed(ctx context.Context, e eventbus.AccountAuthFailed) {
	if !e.Fatal {
		return
	}
	msg := e.Reason
	if name := s.accountName(ctx, e.AccountID); name != "" {
		msg = name + "：" + e.Reason
	}
	s.Notify(ctx, "error", "auth", "存储账号认证已失效", msg, e.AccountID, 0)
}

func (s *Service) onAuthRecovered(ctx context.Context, e eventbus.AccountAuthRecovered) {
	name := s.accountName(ctx, e.AccountID)
	if name == "" {
		name = fmt.Sprintf("账号 #%d", e.AccountID)
	}
	s.Notify(ctx, "success", "auth", "存储账号认证已恢复", name+" 认证已恢复正常", e.AccountID, 0)
}

func (s *Service) onCreated(ctx context.Context, e eventbus.NotificationCreated) {
	category := e.Category
	if category == "" {
		category = "system"
	}
	level := e.Level
	if level == "" {
		level = "info"
	}
	s.Notify(ctx, level, category, e.Title, e.Message, e.AccountID, e.RefID)
}

func (s *Service) onOfflineCompleted(ctx context.Context, e eventbus.OfflineDownloadCompleted) {
	if s.sinkCh == nil {
		return
	}
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	accName := s.accountName(lookupCtx, e.AccountID)
	msg := e.FileName
	if e.TargetDisplayPath != "" {
		msg = fmt.Sprintf("%s → %s", e.FileName, e.TargetDisplayPath)
	}
	if accName != "" {
		msg = accName + "：" + msg
	}
	s.enqueueSink(domain.NotificationDelivery{
		Event:       "offline_completed",
		TaskID:      e.TaskID,
		Level:       "success",
		Category:    "offline",
		Title:       "离线下载已完成",
		Message:     msg,
		AccountID:   e.AccountID,
		AccountName: accName,
		CreatedAt:   time.Now(),
	})
}

func (s *Service) onOrganizeCompleted(_ context.Context, e eventbus.MediaOrganizeCompleted) {
	if s.sinkCh == nil {
		return
	}
	s.enqueueSink(domain.NotificationDelivery{
		Event:     "organize_completed",
		TaskID:    e.TaskID,
		Level:     "success",
		Category:  "organize",
		Title:     fmt.Sprintf("媒体整理「%s」已完成", e.TaskName),
		Message:   formatOrganizeSummary(e.Summary),
		CreatedAt: time.Now(),
	})
}

func formatOrganizeSummary(summary map[string]any) string {
	if len(summary) == 0 {
		return "媒体整理任务已执行完成"
	}
	intVal := func(keys ...string) int {
		for _, k := range keys {
			switch v := summary[k].(type) {
			case int:
				return v
			case int64:
				return int(v)
			case float64:
				return int(v)
			}
		}
		return 0
	}
	renamed := intVal("renamed")
	moved := intVal("moved")
	done := renamed + moved
	skipped := intVal("skipped")
	failed := intVal("failed")
	if done == 0 && skipped == 0 && failed == 0 {
		return "媒体整理任务已执行完成"
	}
	return fmt.Sprintf("完成 %d 项（重命名 %d，移动 %d），跳过 %d 项，失败 %d 项", done, renamed, moved, skipped, failed)
}

func (s *Service) accountName(ctx context.Context, accountID int64) string {
	if s.accounts == nil || accountID <= 0 {
		return ""
	}
	acc, err := s.accounts.Get(ctx, accountID)
	if err != nil || acc == nil {
		return ""
	}
	return acc.Name
}
