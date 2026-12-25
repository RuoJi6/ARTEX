package agent

import (
	"context"
	"testing"
)

// Once the background compaction deadline expires, the remaining blocks must
// not be folded: each would only log "context deadline exceeded" and count as
// an LLM call in llm_usage.
func TestFoldBlocksStopsWhenContextExpires(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	blocks := []block{{Members: []int64{1, 2}}, {Members: []int64{3, 4}}, {Members: []int64{5, 6}}, {Members: []int64{7, 8}}}
	folded := 0
	n := foldBlocks(ctx, blocks, func(b block) {
		folded++
		if folded == 2 {
			cancel() // simulate the deadline expiring mid-fold
		}
	})
	if n != 2 || folded != 2 {
		t.Fatalf("foldBlocks folded %d blocks (visited %d), want 2", n, folded)
	}
}

func TestFoldBlocksFoldsEverythingWithoutDeadline(t *testing.T) {
	blocks := []block{{Members: []int64{1, 2}}, {Members: []int64{3, 4}}}
	folded := 0
	if n := foldBlocks(context.Background(), blocks, func(block) { folded++ }); n != 2 || folded != 2 {
		t.Fatalf("foldBlocks = %d (visited %d), want 2", n, folded)
	}
}

func TestFoldBlocksEmpty(t *testing.T) {
	if n := foldBlocks(context.Background(), nil, func(block) { t.Fatal("must not fold") }); n != 0 {
		t.Fatalf("foldBlocks = %d, want 0", n)
	}
}

// A compress call on an already-expired context fails without touching the
// provider, so no llm_usage row is recorded for a call that never ran.
func TestCompressReturnsContextErrorBeforeCallingProvider(t *testing.T) {
	prov := &autoTitleProvider{reply: "body"}
	c := &Compactor{prov: prov}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.compress(ctx, newColdGraph(nil, nil), block{Members: []int64{1, 2}}, nil); err == nil {
		t.Fatal("expected an error for an expired context")
	}
	if prov.req.Messages != nil {
		t.Fatal("provider was called despite the expired context")
	}
}
