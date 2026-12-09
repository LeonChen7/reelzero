package communication

import (
	"testing"
	"unicode/utf8"
)

// 修复前按字节截断 content[:50]：中文切在半个字中间，proto3 的 string 字段序列化时会拒绝非法 UTF-8。
func TestExcerptKeepsValidUTF8(t *testing.T) {
	text := "这个视频拍得真好看，尤其是最后那个镜头，光线和构图都很讲究，期待下一期"
	if utf8.ValidString(text[:50]) {
		t.Skip("this sample happens to split on a rune boundary")
	}
	got := Excerpt(text, 20)
	if !utf8.ValidString(got) {
		t.Fatalf("Excerpt produced invalid UTF-8: %q", got)
	}
	if want := string([]rune(text)[:20]) + "..."; got != want {
		t.Fatalf("Excerpt = %q, want %q", got, want)
	}
	if Excerpt("短评", 20) != "短评" {
		t.Fatal("short text must be returned unchanged")
	}
}

func TestEventIDsAreStableAndFit(t *testing.T) {
	const maxID = int64(9223372036854775807)
	for _, id := range []string{LikeEventID(maxID, maxID), FavoriteEventID(maxID, maxID), CommentEventID(maxID)} {
		if len(id) > 64 {
			t.Fatalf("event id %q is %d chars; messages.event_id is varchar(64)", id, len(id))
		}
	}
	if LikeEventID(1, 2) != LikeEventID(1, 2) {
		t.Fatal("the same like must map to the same event id")
	}
	if LikeEventID(1, 2) == FavoriteEventID(1, 2) {
		t.Fatal("a like and a favorite on the same video must not deduplicate each other")
	}
}
