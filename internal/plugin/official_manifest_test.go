package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOfficialPluginManifestsValidate(t *testing.T) {
	paths, err := filepath.Glob("../../plugins/*/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("未找到官方插件 manifest")
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取 %s: %v", path, err)
		}
		var manifest Manifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatalf("解析 %s: %v", path, err)
		}
		if _, ok := manifest.Executables[CurrentPlatformKey()]; !ok {
			continue
		}
		if err := ValidateManifest(manifest); err != nil {
			t.Fatalf("%s 不是可安装的官方插件 manifest：%v", path, err)
		}
	}
}
