package traffic

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A full index fails every record. One line per failure put 14.6M identical
// rows into server_logs on one node; the rest must be counted, not logged.
func TestRecordFailLogRateLimits(t *testing.T) {
	var l recordFailLog
	l.limit, l.window = 2, time.Hour
	for i := 0; i < 5; i++ {
		l.logf("[traffic] 记录 %d 失败", i)
	}
	if l.seen != 2 || l.dropped != 3 {
		t.Fatalf("seen=%d dropped=%d，应为 2/3", l.seen, l.dropped)
	}
	// A new window logs again and reports what the previous one suppressed.
	l.start = time.Now().Add(-2 * time.Hour)
	l.logf("[traffic] 记录 x 失败")
	if l.seen != 1 || l.dropped != 0 {
		t.Fatalf("新窗口 seen=%d dropped=%d，应为 1/0", l.seen, l.dropped)
	}
}

// ex_fts is contentless, so its segments outlive the rows they describe. When
// every exchange is gone and a merge cannot run (no pages to allocate), the
// index is pure garbage and must be droppable — that is what frees the space.
// The threshold is lowered here because a production index is gigabytes while a
// unit-test one is kilobytes; the decision logic under test is the same.
func TestDropContentlessIndexIfEmpty(t *testing.T) {
	tr, _ := openTraffic(t)
	if !tr.fts {
		t.Skip("驱动未启用 FTS5")
	}
	const host = "text.example.com"
	body := []byte("hello searchable world " + strings.Repeat("x", 2000))
	for i := 0; i < 200; i++ {
		tr.record(newFlow(host, "GET", "/page", nil, body, withRespType("text/html")))
	}
	tr.reaping.Wait()
	ctx := context.Background()
	conn, err := tr.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if dropped, err := dropContentlessIndexIfEmpty(ctx, conn); err != nil || dropped {
		t.Fatalf("有存活行时 dropped=%v err=%v，应为 false/nil", dropped, err)
	}

	// Delete without the background reclamation: the state a node ends up in
	// when the merge step cannot allocate pages.
	for _, stmt := range []string{
		`DELETE FROM ex_fts WHERE rowid IN (SELECT rowid FROM exchanges)`,
		`DELETE FROM exchange_bodies WHERE id IN (SELECT id FROM exchanges)`,
		`DELETE FROM blob_refs WHERE exchange_id IN (SELECT id FROM exchanges)`,
		`DELETE FROM exchanges`,
	} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	segmentBytes := func() int64 {
		var n int64
		if err := conn.QueryRowContext(ctx, `SELECT coalesce(sum(length(block)),0) FROM ex_fts_data`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := segmentBytes()
	if before == 0 {
		t.Fatal("样本没有留下任何段数据")
	}

	// Default threshold: an index this small is left alone.
	if dropped, err := dropContentlessIndexIfEmpty(ctx, conn); err != nil || dropped {
		t.Fatalf("低于阈值时 dropped=%v err=%v，应为 false/nil", dropped, err)
	}

	old := dropContentlessMinBytes
	dropContentlessMinBytes = 1
	dropped, err := dropContentlessIndexIfEmpty(ctx, conn)
	dropContentlessMinBytes = old
	if err != nil {
		t.Fatalf("dropContentlessIndexIfEmpty: %v", err)
	}
	if !dropped {
		t.Fatal("无存活行时应丢弃全文索引")
	}
	if after := segmentBytes(); after >= before {
		t.Fatalf("丢弃后段数据 %d 字节，未减少（之前 %d）", after, before)
	}
	// Idempotent under the real threshold.
	if dropped, err := dropContentlessIndexIfEmpty(ctx, conn); err != nil || dropped {
		t.Fatalf("二次调用 dropped=%v err=%v，应为 false/nil", dropped, err)
	}
}

func TestIsIndexFullError(t *testing.T) {
	if !isIndexFullError(errString("database or disk is full (13)")) {
		t.Fatal("SQLITE_FULL 文案应被识别")
	}
	if isIndexFullError(errString("database is locked")) {
		t.Fatal("锁错误不应被识别为索引已满")
	}
	if isIndexFullError(nil) {
		t.Fatal("nil 不应被识别为索引已满")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
