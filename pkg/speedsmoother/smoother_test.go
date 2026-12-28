package speedsmoother

import (
	"math"
	"testing"
	"time"
)

func TestDisplayAcrossPhases(t *testing.T) {
	var tracker Tracker
	start := time.Unix(1700000000, 0)
	// 固定旧版显示值，覆盖零值启动、预热、分片切换、突增和停滞衰减。
	for _, tc := range []struct {
		ms, mib int
		message string
		want    float64
	}{
		{0, 0, "准备上传", 0},
		{125, 0, "上传分片（1/3）", 0},
		{375, 1, "上传分片（1/3）", 3704968.533333333},
		{460, 2, "上传分片(2/3)", 3704968.533333333},
		{875, 4, "上传分片(3/3)", 4596957.184},
		{1175, 30, "正在上传", 12877687.68512},
		{1475, 30, "正在上传", 12877687.68512},
		{1975, 30, "正在上传", 11121639.36442182},
		{2175, 30, "校验", 2780409.841105455},
		{5200, 30, "校验", 0},
	} {
		now := start.Add(time.Duration(tc.ms) * time.Millisecond)
		got := tracker.Sample(int64(tc.mib)<<20, now, PhaseKey(tc.message)).Display
		if math.Abs(got-tc.want) > 1e-6 {
			t.Fatalf("%dms %s 显示速度 %v，期望 %v", tc.ms, tc.message, got, tc.want)
		}
	}
}
