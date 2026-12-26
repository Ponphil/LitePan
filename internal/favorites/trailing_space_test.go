package favorites

import (
	"testing"
)

func TestPreservesTrailingSpaceIDs(t *testing.T) {
	svc := newTestFavoritesService(t.TempDir())
	_, err := svc.Put(t.Context(), 1, AccountState{
		Items: []Item{
			{ID: "电影 ", Name: "电影 ", Crumbs: []Crumb{{ID: "root ", Name: "根目录 "}}},
			{ID: "电影", Name: "电影", Crumbs: []Crumb{{ID: "root", Name: "根目录"}}},
			{ID: "电影 ", Name: "重复"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := svc.Get(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Items) != 2 || state.Items[0].ID != "电影 " || state.Items[1].ID != "电影" {
		t.Fatalf("收藏目录 ID 应保留尾空格并按原值去重：%+v", state.Items)
	}
	if state.Items[0].Crumbs[0].ID != "root " || state.Items[1].Crumbs[0].ID != "root" {
		t.Fatalf("面包屑 ID 应保留原值：%+v", state.Items)
	}
	if state.Items[0].Name != "电影" {
		t.Fatalf("显示名称仍可去空格：%+v", state.Items[0])
	}
}
