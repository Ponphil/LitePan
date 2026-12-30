package api

import (
	"net/url"
	"testing"

	"litepan/internal/domain"
)

func TestFileDownloadIntent(t *testing.T) {
	for _, tc := range []struct {
		query, ua string
		want      bool
	}{
		{"download=1", "Chrome", true},
		{"download=1&force_proxy=1", "Chrome", true},
		{"inline=1&download=1", "aria2/1.37", false},
		{"hls=1", "aria2/1.37", false},
		{"force_proxy=1", "IDM/6", false},
		{"", "aria2/1.37", true},
		{"", "Aria2-Next/2.8.6", true},
		{"", "NeatDownloadManager V 1.3", true},
		{"", "Internet Download Manager", true},
		{"", "IDM/6", true},
		{"", "Mozilla/5.0 Chrome Quark Thunder 115Browser", false},
		{"", "curl/8", false},
		{"", "", false},
	} {
		query, _ := url.ParseQuery(tc.query)
		if got := isFileDownload(query, tc.ua); got != tc.want {
			t.Errorf("query=%q UA=%q 完整下载=%t", tc.query, tc.ua, got)
		}
	}
}

func TestFavoriteItemsFromDTOPreservesIDs(t *testing.T) {
	items := favoriteItemsFromDTO([]favoriteItemDTO{
		{ID: "电影 ", Name: "电影 ", Crumbs: []favoriteCrumbDTO{{ID: "root ", Name: "根目录 "}}},
	})
	if len(items) != 1 || items[0].ID != "电影 " || items[0].Crumbs[0].ID != "root " {
		t.Fatalf("接口转换不应裁掉收藏 ID：%+v", items)
	}
}

func TestFileDTOIdentifiesPathBasedID(t *testing.T) {
	if got := fileToDTO(domain.FileItem{ID: "/电影", IDKind: domain.IDPath}).IDKind; got != "path" {
		t.Fatalf("路径型 ID 应标记 id_kind=path，实际 %q", got)
	}
	if got := fileToDTO(domain.FileItem{ID: "stable-id", IDKind: domain.IDStable}).IDKind; got != "" {
		t.Fatalf("稳定 ID 不应带路径型标记，实际 %q", got)
	}
}
