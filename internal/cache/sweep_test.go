package cache

import (
	"testing"
	"time"
)

func TestSweepExpiredRemovesOnlyExpiredEntries(t *testing.T) {
	s := NewService(Options{})
	t.Cleanup(s.Close)

	past := time.Now().Add(-time.Minute)
	s.setEntry("expired1", "v1", past)
	s.setEntry("expired2", "v2", past)
	s.Set("alive", "v3", time.Hour)
	s.Set("forever", "v4", 0)

	n, size := s.ExpiredStats()
	if n != 2 || size <= 0 || s.Stats().Items != 4 {
		t.Fatalf("统计不应清除条目：过期 %d，字节 %d，统计 %+v", n, size, s.Stats())
	}
	if count, bytes := s.SweepExpired(); count != n || bytes != size {
		t.Fatalf("清理结果 (%d, %d)，期望 (%d, %d)", count, bytes, n, size)
	}
	if st := s.Stats(); st.Items != 2 || st.Expirations != 2 {
		t.Fatalf("清理后统计异常：%+v", st)
	}
	for _, key := range []string{"alive", "forever"} {
		if _, ok := s.Get(key); !ok {
			t.Fatalf("%s 不应被清理", key)
		}
	}
}

func TestSweepExpiredClearsExpiredMutationFence(t *testing.T) {
	s := NewService(Options{})
	t.Cleanup(s.Close)

	expiredKey := dirCoolKey(7, "old-parent")
	aliveKey := dirCoolKey(7, "new-parent")
	s.fence.mu.Lock()
	s.fence.until = map[string]time.Time{
		expiredKey: time.Now().Add(-time.Second),
		aliveKey:   time.Now().Add(time.Minute),
	}
	s.fence.mu.Unlock()

	s.SweepExpired()

	s.fence.mu.Lock()
	defer s.fence.mu.Unlock()
	if _, ok := s.fence.until[expiredKey]; ok {
		t.Fatal("过期冷却记录应被清理")
	}
	if _, ok := s.fence.until[aliveKey]; !ok {
		t.Fatal("未过期冷却记录不应被清理")
	}
}

func TestMutationFenceNormalizesRootAliases(t *testing.T) {
	var f mutationFence
	f.mark(7, "0")
	if !f.cooling(7, "") {
		t.Fatal("根目录 0 与空串应共用同一冷却记录")
	}
	f.clear(7, "")
	if f.cooling(7, "0") {
		t.Fatal("清理空串时应同时清理根目录 0")
	}
}
