package file

import (
	"context"
	"testing"
	"time"

	"litepan/internal/cache"
	"litepan/internal/eventbus"
)

func TestPublishMutationMarksSynchronouslyHandledCache(t *testing.T) {
	c := cache.NewService(cache.Options{MaxItems: 16})
	t.Cleanup(c.Close)
	bus := eventbus.New(nil)
	t.Cleanup(func() { _ = bus.Close(context.Background()) })
	events := make(chan eventbus.FileMutated, 1)
	eventbus.Subscribe(bus, func(_ context.Context, event eventbus.FileMutated) { events <- event })
	svc := NewService(nil, c, nil, bus, nil, nil)
	svc.publishMutation(context.Background(), eventbus.FileMutated{
		AccountID: 1, Op: "delete", ParentID: "parent", FileID: "file",
	})
	select {
	case event := <-events:
		if !event.CacheHandled {
			t.Fatal("文件服务同步失效缓存后，事件应标记 CacheHandled")
		}
	case <-time.After(time.Second):
		t.Fatal("等待 FileMutated 事件超时")
	}
}
