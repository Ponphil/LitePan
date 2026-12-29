package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"litepan/internal/buildinfo"
	"litepan/internal/domain"
)

func TestValidateMinHostVersion(t *testing.T) {
	tests := []struct {
		name     string
		required string
		host     string
		wantErr  bool
	}{
		{name: "空要求放行", required: "", host: "v1.1.0", wantErr: false},
		{name: "同版本放行", required: "v1.1.0", host: "v1.1.0", wantErr: false},
		{name: "更高补丁版放行", required: "v1.1.0", host: "v1.1.2", wantErr: false},
		{name: "更高次版本放行", required: "v1.1.5", host: "v1.2.0", wantErr: false},
		{name: "版本不足拦截", required: "v1.2.0", host: "v1.1.0", wantErr: true},
		{name: "正式版高于同号预发布版", required: "v1.2.0", host: "v1.2.0-beta.1", wantErr: true},
		{name: "正式版满足预发布要求", required: "v1.2.0-beta.1", host: "v1.2.0", wantErr: false},
		{name: "开发版放行", required: "v9.9.9", host: "dev", wantErr: false},
		{name: "非法格式报错", required: "latest", host: "v1.1.0", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateMinHostVersion(tc.required, tc.host)
			if tc.wantErr && err == nil {
				t.Fatalf("期望报错，但放行了 required=%q host=%q", tc.required, tc.host)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("期望放行，但报错: %v", err)
			}
		})
	}
}

func TestValidateNotificationSinkManifest(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			ID:             "notify-test",
			Name:           "通知测试",
			Author:         "Test",
			Version:        "1.0.0",
			APIVersion:     1,
			MinHostVersion: buildinfo.Version,
			Permissions:    []string{"notifications.sink"},
			Executables:    map[string]string{CurrentPlatformKey(): "bin/run"},
			Tools: []Tool{
				{ID: "deliver", Name: "投递通知", Hidden: true},
			},
			NotificationSink: &NotificationSinkSpec{DeliverTool: "deliver"},
		}
	}

	if err := ValidateManifest(base()); err != nil {
		t.Fatalf("合法通知插件校验失败: %v", err)
	}

	mNoPerm := base()
	mNoPerm.Permissions = nil
	if err := ValidateManifest(mNoPerm); err == nil || !strings.Contains(err.Error(), "notifications.sink") {
		t.Fatalf("缺少权限应报错，got: %v", err)
	}

	mBadTool := base()
	mBadTool.NotificationSink = &NotificationSinkSpec{DeliverTool: "missing"}
	if err := ValidateManifest(mBadTool); err == nil || !strings.Contains(err.Error(), "不存在的工具") {
		t.Fatalf("不存在的 deliver_tool 应报错，got: %v", err)
	}

	mHighVer := base()
	mHighVer.MinHostVersion = "v99.0.0"
	if err := ValidateManifest(mHighVer); err == nil || !strings.Contains(err.Error(), "请先升级主程序") {
		t.Fatalf("高于当前宿主版本应报错，got: %v", err)
	}
}

func TestDeliverNotificationRunsEnabledSink(t *testing.T) {
	svc, err := New(Options{RootDir: t.TempDir(), APIBaseURL: "http://127.0.0.1:5211"})
	if err != nil {
		t.Fatal(err)
	}
	captureFile := filepath.Join(t.TempDir(), "captured.json")
	script := "#!/bin/sh\ncat > " + captureFile + "\nprintf '{\"type\":\"result\",\"result\":{\"ok\":true,\"summary\":\"sent\"}}\\n'\n"
	manifest := Manifest{
		ID:          "notify-sink-test",
		Name:        "通知出口测试",
		Author:      "Test",
		Version:     "1.0.0",
		APIVersion:  1,
		Permissions: []string{"notifications.sink"},
		Executables: map[string]string{CurrentPlatformKey(): "bin/run.sh"},
		Tools:       []Tool{{ID: "deliver", Name: "投递", Hidden: true, TimeoutSeconds: 10}},
		NotificationSink: &NotificationSinkSpec{
			DeliverTool: "deliver",
		},
	}
	pkg := testPluginZip(t, manifest, script, nil)
	staged, err := svc.Stage(strings.NewReader(string(pkg)))
	if err != nil {
		t.Fatalf("Stage 失败: %v", err)
	}
	if _, err := svc.InstallStaged(staged.UploadID); err != nil {
		t.Fatalf("InstallStaged 失败: %v", err)
	}

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	svc.DeliverNotification(context.Background(), domain.NotificationDelivery{
		Event:       "notification",
		Level:       "error",
		Category:    "auth",
		Title:       "账号失效",
		Message:     "115 主盘已过期",
		AccountID:   7,
		AccountName: "115 主盘",
		CreatedAt:   now,
	})

	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("未收到通知投递: %v", err)
	}
	var envelope struct {
		Tool  string         `json:"tool"`
		Input map[string]any `json:"input"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("解析捕获输入失败: %v (raw=%s)", err, string(raw))
	}
	if envelope.Tool != "deliver" || envelope.Input["title"] != "账号失效" || envelope.Input["account_name"] != "115 主盘" ||
		envelope.Input["created_at"] != now.Format(time.RFC3339) {
		t.Fatalf("投递内容不符: %+v", envelope)
	}

	svc.DeliverNotification(t.Context(), domain.NotificationDelivery{
		Event: "organize_completed", Level: "success", TaskID: "org1", Title: "媒体整理完成", CreatedAt: now,
	})
	raw, err = os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Input["task_id"] != "org1" {
		t.Fatalf("未透传整理任务 ID: %s, err=%v", raw, err)
	}

	// 停用后不再投递
	if _, err := svc.Toggle("notify-sink-test"); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(captureFile)
	svc.DeliverNotification(context.Background(), domain.NotificationDelivery{
		Event: "notification", Level: "error", Title: "停用后不应收到",
	})
	if _, err := os.Stat(captureFile); err == nil {
		t.Fatal("停用后的插件仍收到了通知投递")
	}
}
