package api

import (
	"testing"

	"litepan/internal/domain"
)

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
