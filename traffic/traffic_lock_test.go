package traffic

import (
	"testing"
	"time"
)

// TestRecordDoesNotBlockOnHeldWriteLock is the regression for the "recording
// proxy accepted connections and never answered" failure. Index maintenance
// (reclamation, WAL truncate, VACUUM) holds wmu for a long time on a large
// capture; record() runs in the go-mitmproxy Response addon, before the proxy
// replies. Waiting for the lock there makes every proxied request hang, which
// workers then report as a dead proxy at 127.0.0.1:8788.
//
// A capture must be dropped after recordLockWait instead, and recording must
// resume as soon as the lock is free.
func TestRecordDoesNotBlockOnHeldWriteLock(t *testing.T) {
	tr, _ := openTraffic(t)

	tr.wmu.Lock()
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		tr.record(newFlow("locked.example.com", "GET", "/dropped", nil, []byte("dropped")))
		done <- time.Since(start)
	}()

	select {
	case elapsed := <-done:
		if elapsed > recordLockWait+2*time.Second {
			t.Fatalf("record() 等待写锁用了 %s，超过预算 %s", elapsed, recordLockWait)
		}
	case <-time.After(recordLockWait + 3*time.Second):
		t.Fatal("record() 被维护中的写锁卡住，代理响应会一起挂起")
	}
	tr.wmu.Unlock()

	var n int
	if err := tr.DB().QueryRow(`SELECT COUNT(*) FROM exchanges WHERE host = ?`, "locked.example.com").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("锁被占用期间不应写入录制，实际写入 %d 条", n)
	}

	// The lock is free again: recording must be synchronous and complete as before.
	tr.record(newFlow("locked.example.com", "GET", "/kept", nil, []byte("kept")))
	if err := tr.DB().QueryRow(`SELECT COUNT(*) FROM exchanges WHERE host = ?`, "locked.example.com").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("释放写锁后应记录 1 条，实际 %d 条", n)
	}
}

// TestJournalSizeLimitApplied guards the WAL-growth guard: without it a WAL
// that could not be checkpointed grows without any upper bound on disk.
func TestJournalSizeLimitApplied(t *testing.T) {
	tr, _ := openTraffic(t)
	var limit int
	if err := tr.DB().QueryRow(`PRAGMA journal_size_limit`).Scan(&limit); err != nil {
		t.Fatal(err)
	}
	if limit != journalSizeLimit {
		t.Fatalf("journal_size_limit=%d，应为 %d", limit, journalSizeLimit)
	}
}
