package cache

import (
	"os"
	"time"
)

// ExpiredStats 统计过期缓存，不执行清理。
func (s *Service) ExpiredStats() (count int, bytes int64) {
	return s.expiredStats(false)
}

// SweepExpired 清理过期缓存，返回清理数量和估算字节数。
func (s *Service) SweepExpired() (count int, bytes int64) {
	return s.expiredStats(true)
}

func (s *Service) expiredStats(remove bool) (count int, bytes int64) {
	if s == nil {
		return 0, 0
	}
	now := time.Now()
	if remove {
		s.fence.sweep(now)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, el := range s.items {
		en := el.Value.(*entry)
		if en.expiresAt.IsZero() || !now.After(en.expiresAt) {
			continue
		}
		count++
		bytes += en.size
		if remove {
			s.removeElement(el)
			s.expirations.Add(1)
		}
	}
	return count, bytes
}

// RemoveSnapshot 删除持久化缓存快照。缓存持久化关闭后清空全部缓存时使用。
func (s *Service) RemoveSnapshot(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.Remove(snapshotPath(dir)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
