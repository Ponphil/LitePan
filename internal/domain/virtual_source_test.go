package domain

import "testing"

func TestVirtualSourceValidation(t *testing.T) {
	for _, path := range []string{"", "电影", "电视剧/国产", "a/b/c", "a b"} {
		if !ValidVirtualPath(path, true) {
			t.Errorf("ValidVirtualPath(%q, true) = false", path)
		}
	}
	for _, path := range []string{"", "/a", "a/", "a//b", "a/./b", "a/../b", `a\b`, "a/\x00b", "a/\xff"} {
		if ValidVirtualPath(path, false) {
			t.Errorf("ValidVirtualPath(%q, false) = true", path)
		}
	}
	for _, name := range []string{"电影", "a b", ".hidden", "第01集.m3u8"} {
		if !ValidVirtualEntryName(name) {
			t.Errorf("ValidVirtualEntryName(%q) = false", name)
		}
	}
	for _, name := range []string{"", " a", "a ", ".", "..", "a/b", `a\b`, "a\x00b"} {
		if ValidVirtualEntryName(name) {
			t.Errorf("ValidVirtualEntryName(%q) = true", name)
		}
	}
}
