package toolguard

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
)

// FloorEvent contains no command text or tool arguments. Observers can attach
// task attribution without exposing credentials embedded in a rejected command.
type FloorEvent struct {
	Source        string
	Pattern       string
	CommandDigest string
}

type FloorObserver func(context.Context, FloorEvent)
type floorObserverKey struct{}

// WithFloorObserver scopes audit attribution to one tool invocation. It avoids
// process-wide mutable callbacks, which can mix concurrent tasks or servers.
func WithFloorObserver(ctx context.Context, observer FloorObserver) context.Context {
	return context.WithValue(ctx, floorObserverKey{}, observer)
}

// RecordFloorBlock records an already made block decision. Audit failures and
// observer panics never turn the block into permission to start a process.
func RecordFloorBlock(ctx context.Context, source string, hit *FloorHit) {
	if hit == nil || ctx == nil {
		return
	}
	observer, _ := ctx.Value(floorObserverKey{}).(FloorObserver)
	if observer == nil {
		return
	}
	defer func() {
		if recover() != nil {
			log.Print("[floor] audit observer failed; command remains blocked")
		}
	}()
	observer(ctx, FloorEvent{
		Source: source, Pattern: hit.Pattern,
		CommandDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(hit.Command))),
	})
}
