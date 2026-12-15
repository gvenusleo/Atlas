package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Entry 是要追加到历史的一条记录。store 不解析 Body，Kind 由调用方给出。
type Entry struct {
	Kind  string
	Body  string // JSON 对象
	Blobs []Blob // Body 引用的二进制，与记录在同一个事务里写入
	// ContextFrom 不为 0 时，把会话的上下文起点设为这个序号（压缩记录用）。
	ContextFrom int64
}

// Record 是历史里的一条记录；Seq 从 1 起连续，也是分页游标。
type Record struct {
	Seq  int64
	Kind string
	Body string
}

// Blob 是消息引用的二进制数据，以内容哈希寻址，属于某个会话。
type Blob struct {
	Hash string
	MIME string
	Data []byte
}

// insert 在调用方的事务里插入一条记录和它引用的 blob；序号与会话表由调用方维护。
func insert(ctx context.Context, tx *sql.Tx, id string, seq int64, e Entry) error {
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO messages (session_id, seq, kind, body) VALUES (?, ?, ?, ?)",
		id, seq, e.Kind, e.Body); err != nil {
		return err
	}
	for _, b := range e.Blobs {
		if _, err := tx.ExecContext(ctx,
			"INSERT OR IGNORE INTO blobs (session_id, hash, mime, data) VALUES (?, ?, ?, ?)",
			id, b.Hash, b.MIME, b.Data); err != nil {
			return err
		}
	}
	return nil
}

// Append 追加一条记录并返回它的序号。lastSeq 是调用方知道的最后序号；库里的不是它时说明
// 别的写入者追加过，返回 ErrConflict，什么也不写。
func (d *DB) Append(ctx context.Context, id string, lastSeq int64, e Entry) (int64, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var seq int64
	err = tx.QueryRowContext(ctx, `UPDATE sessions
        SET last_seq = last_seq + 1, updated_at = max(updated_at, ?),
            context_from = CASE WHEN ? > 0 THEN ? ELSE context_from END
        WHERE id = ? AND last_seq = ?
        RETURNING last_seq`,
		time.Now().UnixMilli(), e.ContextFrom, e.ContextFrom, id, lastSeq).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if tx.QueryRowContext(ctx, "SELECT 1 FROM sessions WHERE id = ?", id).Scan(&exists) == nil {
			return 0, ErrConflict
		}
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if err := insert(ctx, tx, id, seq, e); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return seq, nil
}

// Context 读出会话的元信息，和从上下文起点到最后一条的全部记录，正序；
// 序号必须连续，到元信息的 LastSeq 为止。
func (d *DB) Context(ctx context.Context, id string) (Info, []Record, error) {
	info, err := d.Get(ctx, id)
	if err != nil {
		return Info{}, nil, err
	}
	records, err := d.query(ctx, id, "seq >= ? AND seq <= ? ORDER BY seq",
		info.ContextFrom, info.LastSeq)
	if err != nil {
		return Info{}, nil, err
	}
	for i, r := range records {
		if want := info.ContextFrom + int64(i); r.Seq != want {
			return Info{}, nil, fmt.Errorf("会话 %s 在记录 %d 前缺少记录", id, want)
		}
	}
	if want := info.LastSeq - info.ContextFrom + 1; int64(len(records)) != max(want, 0) {
		return Info{}, nil, fmt.Errorf("会话 %s 的记录数量与元信息不一致", id)
	}
	return info, records, nil
}

// Exists 检查会话是否存在，只查主表主键，兼容各版本数据库。
func (d *DB) Exists(ctx context.Context, id string) error {
	var exists int
	err := d.db.QueryRowContext(ctx, "SELECT 1 FROM sessions WHERE id = ?", id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Range 读取指定序号区间 [from, to] 内的记录，正序；from<=0 从 1 起，to<=0 表示不设上限。
func (d *DB) Range(ctx context.Context, id string, from, to int64) ([]Record, error) {
	if err := d.Exists(ctx, id); err != nil {
		return nil, err
	}
	where, args, empty := rangeWhere(id, from, to, nil)
	if empty {
		return nil, nil
	}
	var records []Record
	err := d.scan(ctx, where+" ORDER BY seq", args, func(r Record) (bool, error) {
		records = append(records, r)
		return true, nil
	})
	return records, err
}

// RangePage 按序号区间与排除种类分页读取记录并返回匹配总数，仅读取当前页正文。
func (d *DB) RangePage(
	ctx context.Context, id string, from, to int64, excludeKinds []string, offset, limit int,
) ([]Record, int, error) {
	if err := d.Exists(ctx, id); err != nil {
		return nil, 0, err
	}
	where, args, empty := rangeWhere(id, from, to, excludeKinds)
	if empty {
		return nil, 0, nil
	}
	var total int
	if err := d.db.QueryRowContext(
		ctx, "SELECT COUNT(*) FROM messages WHERE "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 || offset >= total || limit <= 0 {
		return nil, total, nil
	}
	pageArgs := append(slices.Clone(args), limit, offset)
	var records []Record
	err := d.scan(
		ctx, where+" ORDER BY seq LIMIT ? OFFSET ?", pageArgs,
		func(r Record) (bool, error) {
			records = append(records, r)
			return true, nil
		},
	)
	return records, total, err
}

// ScanRange 按序号正序逐条扫描记录；回调返回 false 或错误时提前结束。
func (d *DB) ScanRange(
	ctx context.Context, id string, from, to int64, excludeKinds []string,
	fn func(Record) (bool, error),
) error {
	if err := d.Exists(ctx, id); err != nil {
		return err
	}
	where, args, empty := rangeWhere(id, from, to, excludeKinds)
	if empty {
		return nil
	}
	return d.scan(ctx, where+" ORDER BY seq", args, fn)
}

// ScanKind 按序号正序逐条扫描指定种类的记录；回调返回 false 或错误时提前结束。
func (d *DB) ScanKind(
	ctx context.Context, id, kind string, fn func(Record) (bool, error),
) error {
	if err := d.Exists(ctx, id); err != nil {
		return err
	}
	return d.scan(ctx, "session_id = ? AND kind = ? ORDER BY seq", []any{id, kind}, fn)
}

// ScanKindRangesReverse 在单个只读快照事务中复用预编译语句，依次按序号倒序扫描每个闭区间 [from, to]
// 内指定种类的记录；from<=0 从 1 起，to<=0 不设上限；回调返回 false 时结束当前区间并进入下一个区间。
// 与 Page、ListKind 一致，不额外校验会话是否存在。
func (d *DB) ScanKindRangesReverse(
	ctx context.Context, id, kind string, ranges [][2]int64,
	fn func(index int, r Record) (bool, error),
) error {
	if len(ranges) == 0 {
		return nil
	}
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(
		ctx,
		"SELECT seq, kind, body FROM messages "+
			"WHERE session_id = ? AND kind = ? AND seq >= ? AND seq <= ? ORDER BY seq DESC",
	)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, rng := range ranges {
		from, to := rng[0], rng[1]
		if from <= 0 {
			from = 1
		}
		if to <= 0 {
			to = math.MaxInt64
		}
		if from > to {
			continue
		}
		if err := scanStmt(ctx, stmt, []any{id, kind, from, to}, func(r Record) (bool, error) {
			return fn(i, r)
		}); err != nil {
			return err
		}
	}
	return nil
}

func scanStmt(
	ctx context.Context, stmt *sql.Stmt, args []any, fn func(Record) (bool, error),
) error {
	rows, err := stmt.QueryContext(ctx, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.Seq, &r.Kind, &r.Body); err != nil {
			return err
		}
		cont, err := fn(r)
		if err != nil {
			return err
		}
		if !cont {
			return nil
		}
	}
	return rows.Err()
}

func rangeWhere(id string, from, to int64, excludeKinds []string) (string, []any, bool) {
	if from <= 0 {
		from = 1
	}
	if to <= 0 {
		to = math.MaxInt64
	}
	if from > to {
		return "", nil, true
	}
	where := "session_id = ? AND seq >= ? AND seq <= ?"
	args := []any{id, from, to}
	if len(excludeKinds) > 0 {
		where += " AND kind NOT IN (" + strings.Repeat("?,", len(excludeKinds)-1) + "?)"
		for _, k := range excludeKinds {
			args = append(args, k)
		}
	}
	return where, args, false
}

// Page 取 before 之前的 limit 条记录，正序；before 为 0 时取最新的一页。
func (d *DB) Page(ctx context.Context, id string, before int64, limit int) ([]Record, error) {
	if before == 0 {
		before = 1<<63 - 1
	}
	records, err := d.query(ctx, id, "seq < ? ORDER BY seq DESC LIMIT ?", before, limit)
	slices.Reverse(records)
	return records, err
}

// ListKind 取 before 之前某一种类的全部记录，正序；before 为 0 时不设上限。
func (d *DB) ListKind(ctx context.Context, id, kind string, before int64) ([]Record, error) {
	if before == 0 {
		before = 1<<63 - 1
	}
	return d.query(ctx, id, "kind = ? AND seq < ? ORDER BY seq", kind, before)
}

// Latest 取某一种类最新的一条记录，没有时返回 ErrNotFound。
func (d *DB) Latest(ctx context.Context, id, kind string) (Record, error) {
	records, err := d.query(ctx, id, "kind = ? ORDER BY seq DESC LIMIT 1", kind)
	if err != nil {
		return Record{}, err
	}
	if len(records) == 0 {
		return Record{}, ErrNotFound
	}
	return records[0], nil
}

// Blob 读出会话引用的二进制数据，没有时返回 ErrNotFound。
func (d *DB) Blob(ctx context.Context, id, hash string) (Blob, error) {
	b := Blob{Hash: hash}
	err := d.db.QueryRowContext(ctx,
		"SELECT mime, data FROM blobs WHERE session_id = ? AND hash = ?", id, hash).
		Scan(&b.MIME, &b.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return Blob{}, ErrNotFound
	}
	return b, err
}

// query 按条件读出一个会话的记录。
func (d *DB) query(ctx context.Context, id, where string, args ...any) ([]Record, error) {
	var records []Record
	err := d.scan(ctx, "session_id = ? AND "+where, append([]any{id}, args...),
		func(r Record) (bool, error) {
			records = append(records, r)
			return true, nil
		})
	return records, err
}

func (d *DB) scan(
	ctx context.Context, where string, args []any, fn func(Record) (bool, error),
) error {
	rows, err := d.db.QueryContext(ctx,
		"SELECT seq, kind, body FROM messages WHERE "+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.Seq, &r.Kind, &r.Body); err != nil {
			return err
		}
		cont, err := fn(r)
		if err != nil {
			return err
		}
		if !cont {
			return nil
		}
	}
	return rows.Err()
}
