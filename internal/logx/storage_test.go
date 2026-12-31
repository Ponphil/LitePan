package logx

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStorageQueryPaginatesNewestFirstAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	writeLogEntries(t, dir, "2026-07-18.log", []Entry{
		{Timestamp: "2026-07-18T08:00:00+08:00", Level: LevelInfo, Module: "system", Message: "old-info"},
		{Timestamp: "2026-07-18T09:00:00+08:00", Level: LevelError, Module: "system", Message: "old-error"},
	})
	writeLogEntries(t, dir, "2026-07-19.log", []Entry{
		{Timestamp: "2026-07-19T08:00:00+08:00", Level: LevelInfo, Module: "system", Message: "new-info"},
		{Timestamp: "2026-07-19T09:00:00+08:00", Level: LevelError, Module: "system", Message: "new-error"},
		{Timestamp: "2026-07-19T10:00:00+08:00", Level: LevelInfo, Module: "system", Message: "newest"},
	})

	storage := &Storage{dir: dir}
	minLevel := LevelInfo
	got, err := storage.Query(QueryFilter{MinLevel: &minLevel, Limit: 3, Offset: 1})
	if err != nil {
		t.Fatalf("Query() error = %v", err)
	}
	if messages := entryMessages(got); !reflect.DeepEqual(messages, []string{"new-error", "new-info", "old-error"}) {
		t.Fatalf("Query() messages = %v", messages)
	}

	errorLevel := LevelError
	got, err = storage.Query(QueryFilter{Level: &errorLevel, Limit: 1, Offset: 1})
	if err != nil {
		t.Fatalf("Query(error) error = %v", err)
	}
	if messages := entryMessages(got); !reflect.DeepEqual(messages, []string{"old-error"}) {
		t.Fatalf("Query(error) messages = %v", messages)
	}
}

func TestScanLinesReverseStopsBeforeReadingEarlierLongLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-07-19.log")
	writeLogEntries(t, dir, filepath.Base(path), []Entry{
		{
			Timestamp: "2026-07-19T09:00:00+08:00",
			Level:     LevelInfo,
			Module:    "system",
			Message:   strings.Repeat("x", reverseReadBlockSize*2),
		},
		{Timestamp: "2026-07-19T10:00:00+08:00", Level: LevelInfo, Module: "system", Message: "newest"},
	})

	var messages []string
	stopped, err := scanLinesReverse(path, func(line []byte) bool {
		var entry Entry
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("json.Unmarshal() error = %v", err)
		}
		messages = append(messages, entry.Message)
		return false
	})
	if err != nil {
		t.Fatalf("scanLinesReverse() error = %v", err)
	}
	if !stopped {
		t.Fatal("scanLinesReverse() stopped = false")
	}
	if !reflect.DeepEqual(messages, []string{"newest"}) {
		t.Fatalf("scanLinesReverse() messages = %v", messages)
	}

	messages = nil
	stopped, err = scanLinesReverse(path, func(line []byte) bool {
		var entry Entry
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("json.Unmarshal(full scan) error = %v", err)
		}
		messages = append(messages, entry.Message)
		return true
	})
	if err != nil {
		t.Fatalf("scanLinesReverse(full scan) error = %v", err)
	}
	if stopped {
		t.Fatal("scanLinesReverse(full scan) stopped = true")
	}
	if len(messages) != 2 || messages[0] != "newest" || len(messages[1]) != reverseReadBlockSize*2 {
		t.Fatalf("scanLinesReverse(full scan) message lengths = %v", messageLengths(messages))
	}
}

func TestStatsFilteredCacheIsClonedAndCleanupInvalidatesIt(t *testing.T) {
	dir := t.TempDir()
	writeLogEntries(t, dir, "2026-07-19.log", []Entry{
		{Timestamp: "2026-07-19T09:00:00+08:00", Level: LevelInfo, Module: "system", Message: "one"},
		{Timestamp: "2026-07-19T10:00:00+08:00", Level: LevelInfo, Module: "system", Message: "two"},
	})
	storage := &Storage{dir: dir}

	first := storage.StatsFiltered(LevelInfo, "")
	if first.Total != 2 {
		t.Fatalf("StatsFiltered().Total = %d", first.Total)
	}
	first.ByLevel["INFO"] = 99
	if cached := storage.StatsFiltered(LevelInfo, ""); cached.ByLevel["INFO"] != 2 {
		t.Fatalf("cached ByLevel[INFO] = %d", cached.ByLevel["INFO"])
	}

	if _, err := storage.ClearAllLogs(); err != nil {
		t.Fatalf("ClearAllLogs() error = %v", err)
	}
	if afterCleanup := storage.StatsFiltered(LevelInfo, ""); afterCleanup.Total != 0 {
		t.Fatalf("StatsFiltered() after cleanup total = %d", afterCleanup.Total)
	}
}

func TestStatsFilteredTracksRecentUnacknowledgedErrors(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	oldRecent := now.Add(-2 * time.Hour).Format(time.RFC3339)
	newRecent := now.Add(-30 * time.Minute).Format(time.RFC3339)
	stale := now.Add(-30 * time.Hour).Format(time.RFC3339)
	writeLogEntries(t, dir, now.Format("2006-01-02")+".log", []Entry{
		{Timestamp: stale, Level: LevelError, Module: "system", Message: "stale"},
		{Timestamp: oldRecent, Level: LevelError, Module: "system", Message: "old-recent"},
		{Timestamp: newRecent, Level: LevelError, Module: "system", Message: "new-recent"},
	})

	storage := &Storage{dir: dir}
	stats := storage.StatsFiltered(LevelInfo, oldRecent)
	if stats.RecentErrors != 2 {
		t.Fatalf("StatsFiltered().RecentErrors = %d", stats.RecentErrors)
	}
	if stats.RecentUnacknowledgedErrors != 1 {
		t.Fatalf("StatsFiltered().RecentUnacknowledgedErrors = %d", stats.RecentUnacknowledgedErrors)
	}
	if stats.LastRecentErrorAt != newRecent {
		t.Fatalf("StatsFiltered().LastRecentErrorAt = %q", stats.LastRecentErrorAt)
	}
}

func TestStatsRecentHourly(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	at := func(age time.Duration) string { return now.Add(-age).Format(time.RFC3339) }
	ack := at(23*time.Hour + time.Minute)
	writeLogEntries(t, dir, now.Format("2006-01-02")+".log", []Entry{
		{Timestamp: at(25 * time.Hour), Level: LevelError, Module: "system"},
		{Timestamp: ack, Level: LevelError, Module: "system"},
		{Timestamp: at(90 * time.Minute), Level: LevelWarn, Module: "cache"},
		{Timestamp: at(45 * time.Minute), Level: LevelDebug, Module: "cache"},
		{Timestamp: at(30 * time.Minute), Level: LevelInfo, Module: "cache"},
		{Timestamp: at(15 * time.Minute), Level: LevelError, Module: "system"},
	})

	storage := &Storage{dir: dir}
	got := storage.StatsRecent(LevelInfo, ack)
	if len(got.Hourly) != 24 || got.Total != 4 || got.RecentErrors != 2 || got.RecentUnacknowledgedErrors != 1 {
		t.Fatalf("最近 24 小时统计不符：%+v", got)
	}
	var total, errs int
	for i, hour := range got.Hourly {
		if !hour.Start.Equal(got.Hourly[0].Start.Add(time.Duration(i) * time.Hour)) {
			t.Fatalf("第 %d 个小时起点不符：%v", i, hour.Start)
		}
		total += hour.Total
		errs += hour.Errors
	}
	if total != got.Total || errs != got.RecentErrors || got.Hourly[0].Errors != 1 ||
		got.Hourly[22].Total != 1 || got.Hourly[23].Total != 2 || got.Hourly[23].Errors != 1 {
		t.Fatalf("小时分布与总计不符：%+v", got)
	}
	got.Hourly[23].Total = 99
	if cached := storage.StatsRecent(LevelInfo, ack); cached.Hourly[23].Total != 2 {
		t.Fatal("小时分布修改影响了缓存")
	}
}

func TestScanRecentFileBudgetKeepsNewestEntries(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	name := now.Format("2006-01-02") + ".log"
	old := now.Add(-time.Hour).Format(time.RFC3339)
	newest := now.Format(time.RFC3339)
	writeLogEntries(t, dir, name, []Entry{
		{Timestamp: old, Level: LevelInfo, Module: "system", Message: strings.Repeat("x", 256)},
		{Timestamp: newest, Level: LevelError, Module: "system", Message: "newest-error"},
	})

	storage := &Storage{dir: dir}
	stats := newRecentStats(now.Add(-recentStatsWindow))
	_, exhausted := storage.scanRecentFile(name, LevelInfo, "", &stats, 64)
	if !exhausted {
		t.Fatal("小预算应提前结束统计")
	}
	if stats.RecentErrors != 1 || stats.LastRecentErrorAt != newest || stats.Hourly[23].Errors != 1 {
		t.Fatalf("应优先保留最新错误，实际 %+v", stats)
	}
}

func writeLogEntries(t *testing.T, dir, name string, entries []Entry) {
	t.Helper()
	var data []byte
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		data = append(data, line...)
		data = append(data, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
}

func entryMessages(entries []Entry) []string {
	messages := make([]string, 0, len(entries))
	for _, entry := range entries {
		messages = append(messages, entry.Message)
	}
	return messages
}

func messageLengths(messages []string) []int {
	lengths := make([]int, 0, len(messages))
	for _, message := range messages {
		lengths = append(lengths, len(message))
	}
	return lengths
}

func TestEnqueueOverflowDropsInsteadOfWritingFallback(t *testing.T) {
	dir := t.TempDir()
	s := &Storage{dir: dir, queue: make(chan Entry, 2), fallback: filepath.Join(dir, fallbackFileName)}

	for i := 0; i < 2; i++ {
		s.Enqueue(Entry{Level: LevelInfo, Module: "system", Message: "queued"})
	}
	// 队列已满：不得在调用方 goroutine 里同步写兜底文件，只能计数
	s.Enqueue(Entry{Level: LevelInfo, Module: "system", Message: "over-1"})
	s.Enqueue(Entry{Level: LevelInfo, Module: "system", Message: "over-2"})

	if _, err := os.Stat(s.fallback); !os.IsNotExist(err) {
		t.Fatalf("队列满时不应同步写兜底文件, err=%v", err)
	}
	if got := s.dropped.Load(); got != 2 {
		t.Fatalf("丢弃计数 = %d, want 2", got)
	}

	batch := s.appendDropNotice(nil)
	if len(batch) != 1 {
		t.Fatalf("应汇总出一条丢弃告警, 实际 %d 条", len(batch))
	}
	if batch[0].Level != LevelWarn || !strings.Contains(batch[0].Message, "2") {
		t.Fatalf("告警内容异常: %+v", batch[0])
	}
	if got := s.dropped.Load(); got != 0 {
		t.Fatalf("生成告警后计数应清零, 实际 %d", got)
	}
	if again := s.appendDropNotice(nil); len(again) != 0 {
		t.Fatalf("无丢弃时不应产生告警, 实际 %d 条", len(again))
	}
}

func TestFallbackLogIsListedAndCleanedByAge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fallbackFileName)
	if err := os.WriteFile(path, []byte("{\"level\":30}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Storage{dir: dir, fallback: path}

	files, err := s.listFiles()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range files {
		if name == fallbackFileName {
			found = true
		}
	}
	if !found {
		t.Fatalf("兜底日志应出现在日志列表中, 实际 %v", files)
	}

	// 保留 3 天，把兜底文件改成 10 天前写入 → 应被清理
	old := time.Now().AddDate(0, 0, -10)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.CleanupOldLogs(3)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("清理数 = %d, want 1", deleted)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("过期的兜底日志应被删除, err=%v", err)
	}
}

func TestRecordToEntryConvertsErrorDetailToString(t *testing.T) {
	record := slog.NewRecord(time.Now(), slog.LevelError, "操作失败", 0)
	record.AddAttrs(slog.Any("err", errors.New("连接源盘超时")))
	entry := recordToEntry(record, nil, nil)
	got, ok := entry.Details["err"].(string)
	if !ok || got != "连接源盘超时" {
		t.Fatalf("日志错误详情应为可读文本：%#v", entry.Details["err"])
	}
}

func TestRecordToEntryRedactsSensitiveQuery(t *testing.T) {
	raw := `Get "https://open-api-drive.quark.cn/file?access_token=secret-access&refresh_token=secret-refresh&app_ver=1": context canceled`
	record := slog.NewRecord(time.Now(), slog.LevelError, "操作失败", 0)
	record.AddAttrs(slog.Any("err", errors.New(raw)), slog.String("url", raw))
	entry := recordToEntry(record, nil, nil)
	got, _ := entry.Details["err"].(string)
	for _, secret := range []string{"secret-access", "secret-refresh"} {
		if strings.Contains(got, secret) {
			t.Fatalf("日志错误详情泄露了敏感参数：%s", got)
		}
	}
	if !strings.Contains(got, "access_token=***") || !strings.Contains(got, "app_ver=1") {
		t.Fatalf("日志应只遮蔽敏感参数并保留其它查询参数：%s", got)
	}
	if field, _ := entry.Details["url"].(string); strings.Contains(field, "secret-access") {
		t.Fatalf("普通字符串字段也不能写入敏感参数：%s", field)
	}
}

func TestStdoutAlsoRedactsSensitiveQuery(t *testing.T) {
	var out bytes.Buffer
	m, err := New(Options{DisableFile: true, Stdout: &out, Level: "info"})
	if err != nil {
		t.Fatal(err)
	}
	m.Root().Warn(
		"请求失败?access_token=message-secret",
		"err", errors.New(`Get "https://example.test/file?refresh_token=error-secret"`),
		"url", "https://example.test/file?token=url-secret",
		slog.Group("request", "url", "https://example.test/file?signature=group-secret"),
	)
	got := out.String()
	for _, secret := range []string{"message-secret", "error-secret", "url-secret", "group-secret"} {
		if strings.Contains(got, secret) {
			t.Fatalf("stdout 日志泄露了敏感参数 %q：%s", secret, got)
		}
	}
	if !strings.Contains(got, "access_token=***") || !strings.Contains(got, "refresh_token=***") {
		t.Fatalf("stdout 日志没有保留脱敏后的字段：%s", got)
	}
}

func TestRedactNestedQueryAndAPIKeys(t *testing.T) {
	const raw = "https://example.test/info?page=3&api_key=test-secret&lang=zh"
	nested := map[string]string{"url": "https://example.test/?access_token=test-secret", "ApiKey": "test-secret"}
	r := slog.NewRecord(time.Now(), slog.LevelWarn, "模拟", 0)
	r.Add("query", "api_key=test-secret&language=zh", "only", "Token=test-secret", "safe", "other_api_key=keep")
	r.AddAttrs(slog.Any("err", errors.New(raw)), slog.Any("meta", map[string]any{"items": []map[string]string{nested}}), slog.Group("group", "url", raw, "apiKey", "test-secret"))
	var out bytes.Buffer
	if err := newStdoutHandler(&out, new(slog.LevelVar)).Handle(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(recordToEntry(r, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{out.String(), string(data)} {
		if strings.Contains(text, "test-secret") || !strings.Contains(text, "language=zh") || !strings.Contains(text, "other_api_key=keep") || !strings.Contains(text, "api_key=***") || !strings.Contains(text, "access_token=***") || !strings.Contains(text, "lang=zh") {
			t.Fatalf("日志脱敏异常 %s", text)
		}
	}
	if nested["ApiKey"] != "test-secret" || !strings.Contains(nested["url"], "test-secret") {
		t.Fatal("日志脱敏修改了原数据")
	}
}

func TestRecordToEntryKeepsStructuredAnyDetail(t *testing.T) {
	meta := map[string]any{"season": 1}
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "操作完成", 0)
	record.AddAttrs(slog.Any("meta", meta))
	entry := recordToEntry(record, nil, nil)
	got, ok := entry.Details["meta"].(map[string]any)
	if !ok || got["season"] != 1 {
		t.Fatalf("非 error 的结构化字段不应被改写：%#v", entry.Details["meta"])
	}
}

func TestLogRetentionThresholdUsesLocalCalendarDay(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 22, 9, 30, 0, 0, loc)
	if got, want := logRetentionThreshold(now, 1), time.Date(2026, 12, 22, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("保留 1 天的截止点 = %v，期望本地零点 %v", got, want)
	}
	if got, want := logRetentionThreshold(now, 3), time.Date(2026, 12, 20, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("保留 3 天的截止点 = %v，期望本地零点 %v", got, want)
	}
}
