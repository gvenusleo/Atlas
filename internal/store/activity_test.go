package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSessionActivityTime(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	entry := Entry{Kind: "user", Body: `{}`}
	if _, err := db.Create(ctx, Info{ID: "session", Cwd: t.TempDir()}, entry); err != nil {
		t.Fatal(err)
	}
	// 固定已有会话的时间，避免写入落在同一毫秒时掩盖排序变化。
	before := time.UnixMilli(1)
	if err := db.change(ctx, "UPDATE sessions SET updated_at = ? WHERE id = ?",
		before.UnixMilli(), "session"); err != nil {
		t.Fatal(err)
	}
	if err := db.Rename(ctx, "session", "新标题"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetModel(ctx, "session", "provider/model", "high"); err != nil {
		t.Fatal(err)
	}
	info, err := db.Get(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	if !info.UpdatedAt.Equal(before) || info.Title != "新标题" ||
		info.Model != "provider/model" || info.Thinking != "high" {
		t.Fatalf("修改元信息后的记录 = %+v，期望保留更新时间 %v", info, before)
	}
	if _, err := db.Append(ctx, "session", info.LastSeq, entry); err != nil {
		t.Fatal(err)
	}
	info, err = db.Get(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	if !info.UpdatedAt.After(before) {
		t.Fatalf("保存消息后的更新时间 = %v，期望晚于 %v", info.UpdatedAt, before)
	}
}
