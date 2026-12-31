package notification

import (
	"context"
	"sync"
	"testing"
	"time"

	"litepan/internal/domain"
	"litepan/internal/eventbus"
)

type fakeRepo struct {
	mu        sync.Mutex
	items     map[int64]*domain.Notification
	nextID    int64
	createErr error
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{items: map[int64]*domain.Notification{}}
}

func (r *fakeRepo) Create(_ context.Context, n *domain.Notification) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.createErr != nil {
		return 0, r.createErr
	}
	r.nextID++
	n.ID = r.nextID
	clone := *n
	r.items[n.ID] = &clone
	return n.ID, nil
}

func (r *fakeRepo) List(_ context.Context, _, _ int, unreadOnly bool) ([]*domain.Notification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*domain.Notification, 0, len(r.items))
	for _, it := range r.items {
		if unreadOnly && it.IsRead {
			continue
		}
		clone := *it
		out = append(out, &clone)
	}
	return out, nil
}

func (r *fakeRepo) UnreadCount(_ context.Context) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, it := range r.items {
		if !it.IsRead {
			count++
		}
	}
	return count, nil
}

func (r *fakeRepo) MarkRead(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if it, ok := r.items[id]; ok {
		it.IsRead = true
	}
	return nil
}

func (r *fakeRepo) MarkAllRead(_ context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for _, it := range r.items {
		if !it.IsRead {
			it.IsRead = true
			n++
		}
	}
	return n, nil
}

func (r *fakeRepo) Delete(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	return nil
}

func (r *fakeRepo) DeleteAll(_ context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := int64(len(r.items))
	r.items = map[int64]*domain.Notification{}
	return n, nil
}

func (r *fakeRepo) DeleteByRef(_ context.Context, category string, refID int64) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for id, it := range r.items {
		if it.Category == category && it.RefID == refID {
			delete(r.items, id)
			n++
		}
	}
	return n, nil
}

var _ domain.NotificationRepository = (*fakeRepo)(nil)

// waitCount 等待订阅通道推出期望的未读数；中途出现其它值直接跳过（推送只保证最终一致）。
func waitCount(t *testing.T, ch <-chan int, want int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got, ok := <-ch:
			if !ok {
				t.Fatalf("订阅通道已关闭，未等到未读数 %d", want)
			}
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("超时未收到未读数 %d", want)
		}
	}
}

func TestNotifyPublishesUnreadCount(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	ch, unsubscribe := svc.Subscribe()
	defer unsubscribe()

	svc.Notify(context.Background(), "info", "system", "标题", "内容", 0, 0)
	waitCount(t, ch, 1)

	svc.Notify(context.Background(), "info", "system", "标题2", "内容", 0, 0)
	waitCount(t, ch, 2)

	if _, err := svc.MarkAllRead(context.Background()); err != nil {
		t.Fatalf("MarkAllRead: %v", err)
	}
	waitCount(t, ch, 0)
}

// 已读 / 删除不发 eventbus 事件，必须同样推送未读数，否则多端不会同步。
func TestReadAndDeletePublishUnreadCount(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	ch, unsubscribe := svc.Subscribe()
	defer unsubscribe()

	id, err := svc.repo.Create(context.Background(), &domain.Notification{Level: "info", Category: "system"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.MarkRead(context.Background(), id); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	waitCount(t, ch, 0)

	svc.Notify(context.Background(), "info", "system", "标题", "内容", 0, 0)
	waitCount(t, ch, 1)

	if _, err := svc.DeleteAll(context.Background()); err != nil {
		t.Fatalf("DeleteAll: %v", err)
	}
	waitCount(t, ch, 0)
}

func TestUnsubscribeClosesChannelAndStopsPush(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	ch, unsubscribe := svc.Subscribe()
	unsubscribe()

	if _, ok := <-ch; ok {
		t.Fatal("退订后通道应已关闭")
	}
	// 退订后继续变更不应 panic，也不应再推送。
	svc.Notify(context.Background(), "info", "system", "标题", "内容", 0, 0)

	// 重复退订必须安全。
	unsubscribe()
}

// 慢客户端不能拖住发布方：通知写入不能被一个不消费的订阅者阻塞。
func TestSlowSubscriberDoesNotBlockPublish(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	_, unsubscribe := svc.Subscribe() // 故意不消费
	defer unsubscribe()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			svc.Notify(context.Background(), "info", "system", "标题", "内容", 0, 0)
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("慢订阅者拖住了发布方")
	}
}

func TestSlowSubscriberKeepsLatestCount(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	ch, unsubscribe := svc.Subscribe()
	defer unsubscribe()

	// 不消费第一次推送，让缓冲保持占满；第二次推送必须替换旧值。
	svc.Notify(context.Background(), "info", "system", "标题1", "内容", 0, 0)
	svc.Notify(context.Background(), "info", "system", "标题2", "内容", 0, 0)
	waitCount(t, ch, 2)
}

// 并发订阅/退订与推送交错，配合 -race 校验通道关闭与发送不会互相踩踏。
func TestSubscribeUnsubscribeUnderPublish(t *testing.T) {
	svc := NewService(Options{Repo: newFakeRepo()})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			svc.Notify(context.Background(), "info", "system", "标题", "内容", 0, 0)
		}
	}()

	for i := 0; i < 50; i++ {
		ch, unsubscribe := svc.Subscribe()
		go func() {
			for range ch {
			}
		}()
		unsubscribe()
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("并发订阅/退订下发布阻塞")
	}
}

type contextCheckingRepo struct{ *fakeRepo }

func (r *contextCheckingRepo) Create(ctx context.Context, n *domain.Notification) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return r.fakeRepo.Create(ctx, n)
}

func TestPersistSurvivesCanceledContext(t *testing.T) {
	repo := &contextCheckingRepo{fakeRepo: newFakeRepo()}
	svc := NewService(Options{Repo: repo})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc.Notify(ctx, "info", "auth", "标题", "正文", 0, 0)
	if got := len(repo.items); got != 1 {
		t.Fatalf("取消后的请求上下文不应丢掉异步通知，得到 %d 条", got)
	}
}

type fakeSink struct {
	ch chan domain.NotificationDelivery
}

func (f *fakeSink) DeliverNotification(_ context.Context, event domain.NotificationDelivery) {
	f.ch <- event
}

func TestBellWriteFailureStillDelivers(t *testing.T) {
	repo := newFakeRepo()
	repo.createErr = context.DeadlineExceeded
	sink := &fakeSink{ch: make(chan domain.NotificationDelivery, 1)}
	svc := NewService(Options{Repo: repo, Sink: sink})
	defer close(svc.sinkCh)
	unread, cancel := svc.Subscribe()
	defer cancel()

	svc.Notify(t.Context(), "error", domain.NotificationCategoryAutomation, "联动失败", "整理失败", 0, 7)
	select {
	case got := <-sink.ch:
		if got.Level != "error" || got.RefID != 7 || got.Message != "整理失败" {
			t.Fatalf("外推内容不符: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("铃铛写入失败后未收到外推")
	}
	select {
	case count := <-unread:
		t.Fatalf("写入失败不应刷新未读数，收到 %d", count)
	default:
	}
}

func TestPersistAndBusinessEventsDeliverToSink(t *testing.T) {
	repo := newFakeRepo()
	sink := &fakeSink{ch: make(chan domain.NotificationDelivery, 8)}
	svc := NewService(Options{Repo: repo, Sink: sink})
	defer close(svc.sinkCh)
	bus := eventbus.New(nil)
	defer func() { _ = bus.Close(context.Background()) }()
	svc.Register(bus)

	// 1. 站内告警落库并外推
	svc.Notify(context.Background(), "error", "auth", "账号失效", "115 已过期", 3, 0)
	select {
	case got := <-sink.ch:
		if got.CreatedAt.IsZero() || got.Event != "notification" || got.Level != "error" || got.Title != "账号失效" {
			t.Fatalf("告警投递内容不符: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超时未收到站内告警外推")
	}

	// 2. 离线下载完成只外推，不写站内通知
	bus.Publish(context.Background(), eventbus.OfflineDownloadCompleted{
		TaskID:            "t1",
		AccountID:         3,
		FileName:          "Dune.mkv",
		TargetDisplayPath: "/Movies",
	})
	select {
	case got := <-sink.ch:
		if got.CreatedAt.IsZero() || got.Event != "offline_completed" || got.Category != "offline" || got.TaskID != "t1" {
			t.Fatalf("离线完成投递内容不符: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超时未收到离线完成外推")
	}
	if len(repo.items) != 1 {
		t.Fatalf("离线完成事件不应写入站内通知，实际条数=%d", len(repo.items))
	}

	// 3. 媒体整理完成只外推，不写站内通知（使用 summarizePlan 真实字段）
	bus.Publish(context.Background(), eventbus.MediaOrganizeCompleted{
		TaskID:   "org1",
		TaskName: "电影",
		Summary:  map[string]any{"renamed": 3, "moved": 2, "skipped": 1, "failed": 0},
	})
	select {
	case got := <-sink.ch:
		if got.CreatedAt.IsZero() || got.Event != "organize_completed" || got.TaskID != "org1" || got.Title != "媒体整理「电影」已完成" ||
			got.Message != "完成 5 项（重命名 3，移动 2），跳过 1 项，失败 0 项" {
			t.Fatalf("整理完成投递内容不符: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超时未收到整理完成外推")
	}
	if len(repo.items) != 1 {
		t.Fatalf("整理完成事件不应写入站内通知，实际条数=%d", len(repo.items))
	}
}

func TestStrmFailureDetailsStayInBell(t *testing.T) {
	repo := newFakeRepo()
	sink := &fakeSink{ch: make(chan domain.NotificationDelivery, 1)}
	svc := NewService(Options{Repo: repo, Sink: sink})
	defer close(svc.sinkCh)
	const summary = "任务有 1 项失败"
	const details = summary + domain.NotificationDetailSeparator + `[{"path":"/个人目录/样片.mkv","reason":"写入失败"}]`
	for _, tc := range []struct{ category, message, want string }{
		{domain.NotificationCategoryStrmScanWarn, details, summary},
		{domain.NotificationCategoryStrmScrapeWarn, details, summary},
		{domain.NotificationCategoryStrmScanWarn, "清理已暂停", "清理已暂停"},
		{domain.NotificationCategoryAutomation, details, details},
	} {
		svc.Notify(t.Context(), "warning", tc.category, "测试", tc.message, 0, 1)
		if got := repo.items[repo.nextID].Message; got != tc.message {
			t.Fatalf("%s 站内正文被改写: %q", tc.category, got)
		}
		select {
		case got := <-sink.ch:
			if got.Message != tc.want {
				t.Fatalf("%s 外推正文为 %q，期望 %q", tc.category, got.Message, tc.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s 未收到外推", tc.category)
		}
	}
}

func TestNotifyRouting(t *testing.T) {
	for _, external := range []bool{false, true} {
		repo := newFakeRepo()
		opts := Options{Repo: repo}
		deliveries := make(chan domain.NotificationDelivery, 4)
		if external {
			opts.Sink = &fakeSink{ch: deliveries}
		}
		svc := NewService(opts)
		ctx := context.Background()
		svc.Notify(ctx, "success", domain.NotificationCategoryAutomation, "联动完成", "已同步", 0, 1)
		svc.Notify(ctx, "error", domain.NotificationCategoryAutomation, "联动失败", "整理失败", 0, 2)
		svc.Notify(ctx, "warning", domain.NotificationCategoryAutomation, "部分完成", "部分跳过", 0, 3)
		svc.onAuthRecovered(ctx, eventbus.AccountAuthRecovered{AccountID: 9})

		titles := []string{"联动完成", "联动失败", "部分完成", "存储账号认证已恢复"}
		if len(repo.items) != 3 {
			t.Fatalf("外推=%v，失败、警告和认证恢复应写入铃铛，实际 %d 条", external, len(repo.items))
		}
		for i, title := range titles[1:] {
			if got := repo.items[int64(i+1)].Title; got != title {
				t.Fatalf("外推=%v，铃铛消息为 %q，期望 %q", external, got, title)
			}
		}
		if external {
			for i, level := range []string{"success", "error", "warning", "success"} {
				select {
				case got := <-deliveries:
					if got.Title != titles[i] || got.Level != level {
						t.Fatalf("外推内容不符: %+v", got)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("未收到外推: %s", titles[i])
				}
			}
		}
	}
}
