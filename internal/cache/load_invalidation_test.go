package cache

import (
	"context"
	"testing"
	"time"
)

func TestGetOrLoadDiscardsStaleLoadAfterInvalidation(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	const key = "dir:1:root"
	started := make(chan struct{})
	release := make(chan struct{})
	oldDone := make(chan error, 1)
	go func() {
		_, _, err := c.GetOrLoad(context.Background(), key, time.Hour, func(context.Context) (any, error) {
			close(started)
			<-release
			return "stale", nil
		})
		oldDone <- err
	}()
	<-started
	c.InvalidateKey(key)

	fresh := make(chan struct{})
	go func() {
		got, _, err := c.GetOrLoad(context.Background(), key, time.Hour, func(context.Context) (any, error) {
			return "fresh", nil
		})
		if err != nil || got != "fresh" {
			t.Errorf("失效后的新请求结果 = %#v, %v", got, err)
		}
		close(fresh)
	}()
	select {
	case <-fresh:
	case <-time.After(2 * time.Second):
		t.Fatal("失效后的新请求不应等待失效前的加载")
	}
	close(release)
	select {
	case err := <-oldDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("旧加载未结束")
	}
	if v, ok := c.Get(key); !ok || v != "fresh" {
		t.Fatalf("失效前开始的加载不应写回缓存，实际 = %#v, %v", v, ok)
	}
}

func TestSetAtEpochRejectsInvalidatedLoad(t *testing.T) {
	c := NewService(Options{MaxItems: 16})
	t.Cleanup(c.Close)
	const key = "download_url:1:file"
	epoch := c.Epoch()
	c.InvalidateKey(key)
	if c.SetAtEpoch(key, "stale", time.Hour, epoch) {
		t.Fatal("失效前捕获的 epoch 不应再写入缓存")
	}
	if _, ok := c.Get(key); ok {
		t.Fatal("失效后的旧结果不应出现在缓存")
	}
	if !c.SetAtEpoch(key, "fresh", time.Hour, c.Epoch()) {
		t.Fatal("当前 epoch 的写入应成功")
	}
	if got, ok := c.Get(key); !ok || got != "fresh" {
		t.Fatalf("当前 epoch 写入结果 = %#v, %v", got, ok)
	}
}
