package store_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"uuid"

	_ "modernc.org/sqlite"

	"github.com/gvenusleo/atlas/internal/store"
)

// 追加只认调用方知道的最后序号：别的写入者先追加了，这次就冲突，什么也不写。
// 追加带上下文起点时，读出上下文只从起点开始；blob 与记录同属一个会话，按内容寻址。
func TestAppendAndRead(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	entry := func(kind string) store.Entry { return store.Entry{Kind: kind, Body: `{"k":"` + kind + `"}`} }
	id := uuid.NewV7().String()
	info, err := db.Create(ctx, store.Info{ID: id, Cwd: "/", Model: "p/m"},
		entry("system_prompt"), entry("user"))
	if err != nil || info.LastSeq != 2 || info.ContextFrom != 1 {
		t.Fatalf("Create = %+v（%v），期望 LastSeq 为 2、ContextFrom 为 1", info, err)
	}
	seq, err := db.Append(ctx, id, info.LastSeq, entry("assistant"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Append(ctx, id, info.LastSeq, entry("user")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("用过时的序号追加 = %v，期望 ErrConflict", err)
	}
	blob := store.Blob{Hash: "h", MIME: "image/png", Data: []byte{1, 2, 3}}
	compaction := store.Entry{
		Kind: "compaction", Body: `{"k":"compaction"}`, Blobs: []store.Blob{blob}, ContextFrom: 2,
	}
	if seq, err = db.Append(ctx, id, seq, compaction); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Append(ctx, id, seq, entry("user")); err != nil {
		t.Fatal(err)
	}

	got, records, err := db.Context(ctx, id)
	if err != nil || got.ContextFrom != 2 || len(records) != 4 || records[0].Seq != 2 {
		t.Fatalf("Context = %+v，%d 条（%v），期望从第 2 条起共 4 条", got, len(records), err)
	}
	page, err := db.Page(ctx, id, 4, 2)
	if err != nil || len(page) != 2 || page[0].Seq != 2 || page[1].Seq != 3 {
		t.Errorf("Page = %v（%v），期望第 2、3 条，正序", page, err)
	}
	users, err := db.ListKind(ctx, id, "user", 5)
	if err != nil || len(users) != 1 || users[0].Seq != 2 {
		t.Errorf("ListKind = %v（%v），期望只有第 2 条", users, err)
	}
	last, err := db.Latest(ctx, id, "compaction")
	if err != nil || last.Seq != 4 {
		t.Errorf("Latest = %v（%v），期望第 4 条", last, err)
	}
	if b, err := db.Blob(ctx, id, "h"); err != nil || string(b.Data) != "\x01\x02\x03" {
		t.Errorf("Blob = %v（%v），期望取回写入的数据", b, err)
	}
	rng, err := db.Range(ctx, id, 2, 4)
	if err != nil || len(rng) != 3 || rng[0].Seq != 2 || rng[2].Seq != 4 {
		t.Errorf("Range(2, 4) = %v（%v），期望第 2..4 条", rng, err)
	}
	if _, err := db.Range(ctx, "missing-session", 1, 10); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Range(不存在) = %v，期望 ErrNotFound", err)
	}

	// 验证子会话 meta 持久化、非法 JSON 拒绝与 DeleteWithOwned 原子级联删除。
	childID := uuid.NewV7().String()
	if _, err := db.Create(ctx, store.Info{
		ID: childID, Cwd: "/", Model: "p/m", Type: "subagent", OwnerID: id,
		Meta: `{"status":"running"}`,
	}, entry("user")); err != nil {
		t.Fatalf("Create subagent 失败：%v", err)
	}
	if err := db.SetMeta(ctx, childID, "not-json"); err == nil {
		t.Fatal("写入非法 JSON meta 应当被 CHECK 约束拒绝")
	}
	if err := db.SetMeta(ctx, childID, `{"status":"completed","requests":3}`); err != nil {
		t.Fatalf("SetMeta 失败：%v", err)
	}
	if childInfo, err := db.Get(ctx, childID); err != nil ||
		childInfo.Meta != `{"status":"completed","requests":3}` {
		t.Fatalf("Get subagent meta 异常：%+v（%v）", childInfo, err)
	}
	if err := db.DeleteWithOwned(ctx, "", "subagent"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("空 ID 调用 DeleteWithOwned 应返回 ErrNotFound：%v", err)
	}
	if err := db.DeleteWithOwned(ctx, id, "subagent"); err != nil {
		t.Fatalf("DeleteWithOwned 失败：%v", err)
	}
	if _, err := db.Get(ctx, childID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("级联删除后子会话应不存在：%v", err)
	}
}

func TestOpenReadOnly(t *testing.T) {
	ctx := t.Context()
	missing := filepath.Join(t.TempDir(), "missing.db")
	if _, err := store.OpenReadOnly(ctx, missing); err == nil {
		t.Fatal("打开不存在的数据库应当失败")
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenReadOnly 不应创建文件，stat err = %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "atlas.db")
	rw, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rw.Close() })

	id := uuid.NewV7().String()
	if _, err := rw.Create(ctx, store.Info{ID: id, Cwd: "/", Model: "p/m"},
		store.Entry{Kind: "user", Body: `{"text":"hello"}`}); err != nil {
		t.Fatal(err)
	}

	ro, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ro.Close() })

	records, err := ro.Range(ctx, id, 0, 0)
	if err != nil || len(records) != 1 || records[0].Seq != 1 {
		t.Fatalf("只读读取失败：records=%v err=%v", records, err)
	}
	if err := ro.Rename(ctx, id, "mutated"); err == nil {
		t.Fatal("只读连接应当拒绝写入")
	}

	// 验证 v1 旧表结构（无 session_type/owner_id）下只读分页与流式扫描均正常工作。
	v1Path := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", v1Path)
	if err != nil {
		t.Fatal(err)
	}
	v1SQL := `
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY, title TEXT NOT NULL, cwd TEXT NOT NULL,
			model TEXT NOT NULL, thinking TEXT NOT NULL,
			last_seq INTEGER NOT NULL, context_from INTEGER NOT NULL,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
		);
		CREATE TABLE messages (
			session_id TEXT NOT NULL, seq INTEGER NOT NULL,
			kind TEXT NOT NULL, body TEXT NOT NULL,
			PRIMARY KEY (session_id, seq)
		);
		PRAGMA user_version = 1;
		INSERT INTO sessions VALUES ('s1', 't', '/', 'p/m', '', 2, 1, 1, 1);
		INSERT INTO messages VALUES ('s1', 1, 'system_prompt', '{}');
		INSERT INTO messages VALUES ('s1', 2, 'tool_result', '{}');
	`
	if _, err := raw.ExecContext(ctx, v1SQL); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	roV1, err := store.OpenReadOnly(ctx, v1Path)
	if err != nil {
		t.Fatalf("打开 v1 只读库失败：%v", err)
	}
	t.Cleanup(func() { _ = roV1.Close() })
	page, total, err := roV1.RangePage(ctx, "s1", 0, 0, []string{"system_prompt"}, 0, 10)
	if err != nil || total != 1 || len(page) != 1 || page[0].Seq != 2 {
		t.Fatalf("v1 RangePage 异常：total=%d page=%v err=%v", total, page, err)
	}
	scanned := 0
	err = roV1.ScanKind(ctx, "s1", "tool_result", func(r store.Record) (bool, error) {
		scanned++
		return true, nil
	})
	if err != nil || scanned != 1 {
		t.Fatalf("v1 ScanKind 异常：scanned=%d err=%v", scanned, err)
	}
}
