package llmrec

import (
	"context"
	"errors"
	"iter"
	"os"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

// tpsFakeClock is a deterministic clock. Tests advance it only from the fake
// provider just before yielding an event; the recorder reads it at start, at each
// output event (before yield) and at finish. No test sleeps.
type tpsFakeClock struct{ t time.Time }

func newTPSFakeClock() *tpsFakeClock            { return &tpsFakeClock{t: time.Unix(1700000000, 0)} }
func (c *tpsFakeClock) now() time.Time          { return c.t }
func (c *tpsFakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

type tpsStep struct {
	advance time.Duration
	ev      llm.StreamEvent
	err     error
	act     func()
}

type tpsProvider struct {
	stream   func(ctx context.Context, yield func(llm.StreamEvent, error) bool)
	complete func(ctx context.Context) (llm.Message, string, llm.Usage, error)
}

func (p *tpsProvider) Stream(ctx context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		if p.stream != nil {
			p.stream(ctx, yield)
		}
	}
}

func (p *tpsProvider) Complete(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if p.complete != nil {
		return p.complete(ctx)
	}
	return llm.Message{}, "", llm.Usage{}, nil
}

func scriptedStream(clock *tpsFakeClock, steps ...tpsStep) func(ctx context.Context, yield func(llm.StreamEvent, error) bool) {
	return func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
		for _, st := range steps {
			if st.advance > 0 {
				clock.advance(st.advance)
			}
			if st.act != nil {
				st.act()
			}
			if !yield(st.ev, st.err) {
				return
			}
		}
	}
}

func newTPSRecorder(provider llm.Provider, clock *tpsFakeClock) (*Recorder, *[]db.LLMUsage) {
	rec := Wrap(provider, nil, "test-model", "test-profile", "", "", func() bool { return false })
	rec.now = clock.now
	rows := make([]db.LLMUsage, 0, 1)
	rec.usageSink = func(row *db.LLMUsage) { rows = append(rows, *row) }
	return rec, &rows
}

func tpsSessionCtx(session string) context.Context {
	return transcript.WithSessionID(context.Background(), session)
}

func intValue(p *int) int {
	if p == nil {
		return -999
	}
	return *p
}

func assertOneRow(t *testing.T, rows []db.LLMUsage) db.LLMUsage {
	t.Helper()
	if len(rows) != 1 {
		t.Fatalf("metering rows = %d, want exactly 1: %+v", len(rows), rows)
	}
	return rows[0]
}

// TestStreamFirstOutputTiming is the table-driven event-shape matrix: which events
// count as the first/last output and therefore define ttft_ms, last_output_ms and
// decode_ms = latency_ms - ttft_ms under the A (DSH aligned) definition.
func TestStreamFirstOutputTiming(t *testing.T) {
	const (
		text    = llm.SETextDelta
		think   = llm.SEThinkingDelta
		sig     = llm.SEThinkingSignature
		toolSt  = llm.SEToolUseStart
		toolIn  = llm.SEToolInputJSON
		msgSt   = llm.SEMessageStart
		msgDel  = llm.SEMessageDelta
		msgStop = llm.SEMessageStop
	)
	intp := func(v int) *int { return &v }

	cases := []struct {
		name        string
		steps       []tpsStep
		wantLatency int
		wantTTFT    *int
		wantLast    *int
		wantInput   int
		wantOutput  int
		wantFinal   bool
	}{
		{
			name: "text-only with empty delta and tail usage not counted",
			steps: []tpsStep{
				{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 10}}},
				{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: ""}},
				{advance: 25 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: "a"}},
				{advance: 15 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: "bc"}},
				{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 5}}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgStop}},
			},
			wantLatency: 300, wantTTFT: intp(175), wantLast: intp(190), wantInput: 10, wantOutput: 5, wantFinal: true,
		},
		{
			name: "thinking-only counts thinking deltas, signature excluded",
			steps: []tpsStep{
				{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 6}}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: think, Text: ""}},
				{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: think, Text: "deep thought"}},
				{advance: 15 * time.Millisecond, ev: llm.StreamEvent{Type: sig}},
				{advance: 105 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 4}}},
			},
			wantLatency: 200, wantTTFT: intp(80), wantLast: intp(80), wantInput: 6, wantOutput: 4, wantFinal: true,
		},
		{
			name: "thinking then signature then text",
			steps: []tpsStep{
				{advance: 40 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 7}}},
				{advance: 60 * time.Millisecond, ev: llm.StreamEvent{Type: think, Text: "t"}},
				{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: sig}},
				{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: "answer"}},
				{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 9}}},
			},
			wantLatency: 200, wantTTFT: intp(100), wantLast: intp(150), wantInput: 7, wantOutput: 9, wantFinal: true,
		},
		{
			name: "tool_use_start alone counts even with empty name",
			steps: []tpsStep{
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 3}}},
				{advance: 90 * time.Millisecond, ev: llm.StreamEvent{Type: toolSt, ToolID: "call_1", ToolName: ""}},
				{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 2}}},
			},
			wantLatency: 150, wantTTFT: intp(100), wantLast: intp(100), wantInput: 3, wantOutput: 2, wantFinal: true,
		},
		{
			name: "tool start and multiple input fragments; empty fragments ignored",
			steps: []tpsStep{
				{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 4}}},
				{advance: 80 * time.Millisecond, ev: llm.StreamEvent{Type: toolSt, ToolID: "call_1", ToolName: "bash"}},
				{advance: 5 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: ""}},
				{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: `{"cmd":`}},
				{advance: 15 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: `"ls"}`}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: ""}},
				{advance: 60 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 6}}},
			},
			wantLatency: 210, wantTTFT: intp(100), wantLast: intp(140), wantInput: 4, wantOutput: 6, wantFinal: true,
		},
		{
			name: "mixed thinking text and tool input",
			steps: []tpsStep{
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 2}}},
				{advance: 40 * time.Millisecond, ev: llm.StreamEvent{Type: think, Text: "plan"}},
				{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: "hi"}},
				{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: toolSt, ToolName: "pwsh"}},
				{advance: 25 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: "{}"}},
				{advance: 75 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 20}}},
			},
			wantLatency: 200, wantTTFT: intp(50), wantLast: intp(125), wantInput: 2, wantOutput: 20, wantFinal: true,
		},
		{
			name: "no non-empty output but non-zero usage: ok row with null timings",
			steps: []tpsStep{
				{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{InputTokens: 5}}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: ""}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: think, Text: ""}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: sig}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: toolIn, Text: ""}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{OutputTokens: 1}}},
			},
			wantLatency: 80, wantTTFT: nil, wantLast: nil, wantInput: 5, wantOutput: 1, wantFinal: true,
		},
		{
			name: "zero-only usage does not make usage final",
			steps: []tpsStep{
				{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: msgSt, Usage: llm.Usage{}}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: text, Text: ""}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgDel, Usage: llm.Usage{}}},
				{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: msgStop}},
			},
			wantLatency: 60, wantTTFT: nil, wantLast: nil, wantInput: 0, wantOutput: 0, wantFinal: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newTPSFakeClock()
			rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, tc.steps...)}, clock)
			for _, err := range rec.Stream(tpsSessionCtx("exp12-worker-i7"), llm.CompletionRequest{}) {
				if err != nil {
					t.Fatalf("unexpected stream error: %v", err)
				}
			}
			row := assertOneRow(t, *rows)

			if row.Streaming == nil || !*row.Streaming {
				t.Fatalf("streaming=%v, want true", row.Streaming)
			}
			if row.FinishKind != db.FinishKindOK || row.Status != "ok" {
				t.Fatalf("finish_kind=%q status=%q, want ok/ok", row.FinishKind, row.Status)
			}
			if row.LatencyMs != tc.wantLatency {
				t.Errorf("latency_ms=%d, want %d", row.LatencyMs, tc.wantLatency)
			}
			if intValue(row.TTFTMs) != intValue(tc.wantTTFT) {
				t.Errorf("ttft_ms=%v, want %v", row.TTFTMs, tc.wantTTFT)
			}
			if intValue(row.LastOutputMs) != intValue(tc.wantLast) {
				t.Errorf("last_output_ms=%v, want %v", row.LastOutputMs, tc.wantLast)
			}
			if row.TTFTMs != nil && row.LastOutputMs != nil && *row.LastOutputMs < *row.TTFTMs {
				t.Errorf("last_output_ms=%d < ttft_ms=%d", *row.LastOutputMs, *row.TTFTMs)
			}
			if row.InputTokens != tc.wantInput || row.OutputTokens != tc.wantOutput {
				t.Errorf("tokens=%d/%d, want %d/%d", row.InputTokens, row.OutputTokens, tc.wantInput, tc.wantOutput)
			}
			if row.UsageFinal == nil || *row.UsageFinal != tc.wantFinal {
				t.Errorf("usage_final=%v, want %v", row.UsageFinal, tc.wantFinal)
			}
			if row.SessionID != "exp12-worker-i7" || row.Worker != "worker" || row.TaskID != "12" || row.ExplorationID != 12 {
				t.Errorf("attribution session=%q worker=%q task=%q exp=%d", row.SessionID, row.Worker, row.TaskID, row.ExplorationID)
			}
			if row.TTFTMs != nil {
				decode := row.LatencyMs - *row.TTFTMs
				if decode != tc.wantLatency-intValue(tc.wantTTFT) || decode <= 0 {
					t.Errorf("decode_ms=%d, want %d (latency %d - ttft %d)", decode, tc.wantLatency-intValue(tc.wantTTFT), row.LatencyMs, *row.TTFTMs)
				}
			}
			if row.UsageFinal != nil && *row.UsageFinal == false && row.FinishKind != db.FinishKindOK {
				t.Errorf("non-ok row has usage_final unset: %+v", row)
			}
		})
	}
}

func TestStreamFinishKinds(t *testing.T) {
	t.Run("anthropic split usage across message_start and message_delta", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 11}}},
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "z"}},
			{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 3}}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.UsageFinal == nil || !*row.UsageFinal {
			t.Fatalf("finish=%q usage_final=%v", row.FinishKind, row.UsageFinal)
		}
		if row.InputTokens != 11 || row.OutputTokens != 3 || row.LatencyMs != 150 || intValue(row.TTFTMs) != 50 || intValue(row.LastOutputMs) != 50 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("openai trailing usage chunk", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "x"}},
			{advance: 50 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "y"}},
			{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 9, OutputTokens: 7}}},
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStop}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-main-s2"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.UsageFinal == nil || !*row.UsageFinal || row.Status != "ok" {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if row.LatencyMs != 210 || intValue(row.TTFTMs) != 50 || intValue(row.LastOutputMs) != 100 || row.OutputTokens != 7 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("responses clean EOF without usage is ok but not usage_final", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "x"}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.Status != "ok" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if row.LatencyMs != 100 || intValue(row.TTFTMs) != 100 || row.OutputTokens != 0 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("responses completed carries usage", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 40 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "hi"}},
			{advance: 60 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 12, OutputTokens: 8}}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.UsageFinal == nil || !*row.UsageFinal || row.LatencyMs != 100 || row.OutputTokens != 8 || row.InputTokens != 12 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("provider error before first output", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 9}}},
			{advance: 20 * time.Millisecond, err: errors.New("boom")},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		var sawErr bool
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				sawErr = true
			}
		}
		if !sawErr {
			t.Fatal("provider error was not forwarded to the consumer")
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindProviderError || row.Status != "error" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if row.TTFTMs != nil || row.LastOutputMs != nil || row.LatencyMs != 50 || row.InputTokens != 9 || row.OutputTokens != 0 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("provider error after first output keeps timing but is not eligible", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 6}}},
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "a"}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 4}}},
			{advance: 20 * time.Millisecond, err: errors.New("mid-stream drop")},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		sawErr := false
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				sawErr = true
			}
		}
		if !sawErr {
			t.Fatal("expected mid-stream error event")
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindProviderError || row.Status != "error" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if intValue(row.TTFTMs) != 30 || intValue(row.LastOutputMs) != 30 || row.LatencyMs != 80 || row.OutputTokens != 4 {
			t.Fatalf("row=%+v", row)
		}
		if got := row.LatencyMs - *row.TTFTMs; got != 50 {
			t.Fatalf("decode_ms=%d, want 50", got)
		}
	})

	t.Run("consumer breaks without cancel is consumer_stopped not ok", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 5}}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "a"}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "b"}},
			{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 9}}},
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStop}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		ctx := tpsSessionCtx("exp1-worker-i1")
		for ev, err := range rec.Stream(ctx, llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
			if ev.Type == llm.SETextDelta {
				break
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindConsumerStopped || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q usage_final=%v, want consumer_stopped/false", row.FinishKind, row.UsageFinal)
		}
		// Legacy status stays ok for a consumer break without ctx cancellation
		// (old code passed nil to finish); qualification still excludes it via finish_kind.
		if row.Status != "ok" {
			t.Fatalf("status=%q, want legacy ok", row.Status)
		}
		if intValue(row.TTFTMs) != 50 || intValue(row.LastOutputMs) != 50 || row.LatencyMs != 50 || row.OutputTokens != 0 || row.InputTokens != 5 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("consumer breaks after non-zero usage still not usage_final", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 5}}},
			{advance: 40 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 9}}},
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStop}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for ev, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
			if ev.Type == llm.SEMessageDelta {
				break
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindConsumerStopped || row.UsageFinal == nil || *row.UsageFinal || row.Status != "ok" {
			t.Fatalf("row=%+v", row)
		}
		if row.TTFTMs != nil || row.LastOutputMs != nil || row.LatencyMs != 50 || row.InputTokens != 5 || row.OutputTokens != 9 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("consumer cancels then breaks is canceled", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 5}}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "a"}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "b"}},
			{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 9}}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		ctx, cancel := context.WithCancel(tpsSessionCtx("exp1-worker-i1"))
		for ev, err := range rec.Stream(ctx, llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
			if ev.Type == llm.SETextDelta {
				cancel()
				break
			}
		}
		cancel()
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindCanceled || row.Status != "error" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if intValue(row.TTFTMs) != 40 || intValue(row.LastOutputMs) != 40 || row.LatencyMs != 40 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("ctx canceled before any output and consumer breaks", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 10}}},
			{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "a"}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		ctx, cancel := context.WithCancel(tpsSessionCtx("exp1-worker-i1"))
		for ev, err := range rec.Stream(ctx, llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
			if ev.Type == llm.SEMessageStart {
				cancel()
				break
			}
		}
		cancel()
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindCanceled || row.Status != "error" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if row.TTFTMs != nil || row.LastOutputMs != nil || row.LatencyMs != 20 || row.InputTokens != 10 || row.OutputTokens != 0 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("ctx canceled and provider returns context error is canceled not provider_error", func(t *testing.T) {
		clock := newTPSFakeClock()
		ctx, cancel := context.WithCancel(tpsSessionCtx("exp1-worker-i1"))
		defer cancel()
		provider := &tpsProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
			clock.advance(10 * time.Millisecond)
			if !yield(llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 5}}, nil) {
				return
			}
			clock.advance(15 * time.Millisecond)
			cancel()
			clock.advance(5 * time.Millisecond)
			yield(llm.StreamEvent{}, context.Canceled)
		}}
		rec, rows := newTPSRecorder(provider, clock)
		sawErr := false
		for _, err := range rec.Stream(ctx, llm.CompletionRequest{}) {
			if err != nil {
				sawErr = true
			}
		}
		if !sawErr {
			t.Fatal("expected cancellation error event")
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindCanceled || row.Status != "error" || row.UsageFinal == nil || *row.UsageFinal {
			t.Fatalf("finish=%q status=%q usage_final=%v", row.FinishKind, row.Status, row.UsageFinal)
		}
		if row.TTFTMs != nil || row.LatencyMs != 30 || row.InputTokens != 5 {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("gemini thought signature tool call and usage", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEThinkingDelta, Text: "plan"}},
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEThinkingSignature}},
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEToolUseStart, ToolName: "search"}},
			{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEToolInputJSON, Text: "{}"}},
			{advance: 40 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 15, OutputTokens: 14}}},
		}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i3"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.UsageFinal == nil || !*row.UsageFinal {
			t.Fatalf("row=%+v", row)
		}
		if intValue(row.TTFTMs) != 20 || intValue(row.LastOutputMs) != 80 || row.LatencyMs != 120 || row.OutputTokens != 14 {
			t.Fatalf("row=%+v", row)
		}
	})

}

func TestIsOutputEvent(t *testing.T) {
	cases := []struct {
		name string
		ev   llm.StreamEvent
		want bool
	}{
		{"text non-empty", llm.StreamEvent{Type: llm.SETextDelta, Text: "x"}, true},
		{"text empty", llm.StreamEvent{Type: llm.SETextDelta, Text: ""}, false},
		{"thinking non-empty", llm.StreamEvent{Type: llm.SEThinkingDelta, Text: "x"}, true},
		{"thinking empty", llm.StreamEvent{Type: llm.SEThinkingDelta, Text: ""}, false},
		{"tool input non-empty", llm.StreamEvent{Type: llm.SEToolInputJSON, Text: "{}"}, true},
		{"tool input empty", llm.StreamEvent{Type: llm.SEToolInputJSON, Text: ""}, false},
		{"tool use start empty name", llm.StreamEvent{Type: llm.SEToolUseStart}, true},
		{"tool use start named", llm.StreamEvent{Type: llm.SEToolUseStart, ToolName: "bash"}, true},
		{"thinking signature", llm.StreamEvent{Type: llm.SEThinkingSignature}, false},
		{"message start", llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{OutputTokens: 5}}, false},
		{"message delta usage", llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 5}}, false},
		{"message stop", llm.StreamEvent{Type: llm.SEMessageStop}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isOutputEvent(tc.ev); got != tc.want {
				t.Fatalf("isOutputEvent(%+v)=%v want %v", tc.ev, got, tc.want)
			}
		})
	}
}

func TestCompleteRecordsNonStreaming(t *testing.T) {
	msg := llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("answer")}}

	t.Run("ok", func(t *testing.T) {
		clock := newTPSFakeClock()
		provider := &tpsProvider{complete: func(context.Context) (llm.Message, string, llm.Usage, error) {
			clock.advance(250 * time.Millisecond)
			return msg, "stop", llm.Usage{InputTokens: 7, OutputTokens: 3}, nil
		}}
		rec, rows := newTPSRecorder(provider, clock)
		_, _, _, err := rec.Complete(tpsSessionCtx("exp12-worker-i7"), llm.CompletionRequest{})
		if err != nil {
			t.Fatal(err)
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindOK || row.Status != "ok" || row.LatencyMs != 250 {
			t.Fatalf("row=%+v", row)
		}
		if row.Streaming == nil || *row.Streaming {
			t.Fatalf("streaming=%v, want non-nil false", row.Streaming)
		}
		if row.TTFTMs != nil || row.LastOutputMs != nil {
			t.Fatalf("Complete must not fill ttft/last_output: ttft=%v last=%v", row.TTFTMs, row.LastOutputMs)
		}
		if row.UsageFinal != nil {
			t.Fatalf("Complete usage_final should stay unmeasured NULL, got %v", *row.UsageFinal)
		}
		if row.InputTokens != 7 || row.OutputTokens != 3 || row.SessionID != "exp12-worker-i7" || row.Worker != "worker" {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("provider error", func(t *testing.T) {
		clock := newTPSFakeClock()
		provider := &tpsProvider{complete: func(context.Context) (llm.Message, string, llm.Usage, error) {
			clock.advance(40 * time.Millisecond)
			return llm.Message{}, "", llm.Usage{}, errors.New("provider down")
		}}
		rec, rows := newTPSRecorder(provider, clock)
		_, _, _, err := rec.Complete(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{})
		if err == nil {
			t.Fatal("expected error")
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindProviderError || row.Status != "error" || row.LatencyMs != 40 {
			t.Fatalf("row=%+v", row)
		}
		if row.Streaming == nil || *row.Streaming || row.TTFTMs != nil || row.LastOutputMs != nil || row.UsageFinal != nil {
			t.Fatalf("row=%+v", row)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		clock := newTPSFakeClock()
		ctx, cancel := context.WithCancel(tpsSessionCtx("exp1-worker-i1"))
		defer cancel()
		provider := &tpsProvider{complete: func(context.Context) (llm.Message, string, llm.Usage, error) {
			clock.advance(60 * time.Millisecond)
			cancel()
			return llm.Message{}, "", llm.Usage{InputTokens: 4}, context.Canceled
		}}
		rec, rows := newTPSRecorder(provider, clock)
		_, _, _, err := rec.Complete(ctx, llm.CompletionRequest{})
		if err == nil {
			t.Fatal("expected cancellation error")
		}
		row := assertOneRow(t, *rows)
		if row.FinishKind != db.FinishKindCanceled || row.Status != "error" || row.LatencyMs != 60 || row.InputTokens != 4 {
			t.Fatalf("row=%+v", row)
		}
		if row.Streaming == nil || *row.Streaming || row.TTFTMs != nil || row.LastOutputMs != nil || row.UsageFinal != nil {
			t.Fatalf("row=%+v", row)
		}
	})
}

func TestRecordUsageSkipRuleUnchanged(t *testing.T) {
	t.Run("empty model and zero tokens skips row", func(t *testing.T) {
		clock := newTPSFakeClock()
		rec := Wrap(&tpsProvider{stream: scriptedStream(clock,
			tpsStep{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: ""}},
		)}, nil, "", "p", "", "", func() bool { return false })
		rec.now = clock.now
		rows := []db.LLMUsage{}
		rec.usageSink = func(row *db.LLMUsage) { rows = append(rows, *row) }
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(rows) != 0 {
			t.Fatalf("rows=%d, want 0 for empty model + zero tokens", len(rows))
		}
	})

	t.Run("non-empty model with zero tokens still records a row", func(t *testing.T) {
		clock := newTPSFakeClock()
		steps := []tpsStep{{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "x"}}}
		rec, rows := newTPSRecorder(&tpsProvider{stream: scriptedStream(clock, steps...)}, clock)
		for _, err := range rec.Stream(tpsSessionCtx("exp1-worker-i1"), llm.CompletionRequest{}) {
			if err != nil {
				t.Fatal(err)
			}
		}
		if len(*rows) != 1 {
			t.Fatalf("rows=%d, want 1", len(*rows))
		}
		if (*rows)[0].FinishKind != db.FinishKindOK {
			t.Fatalf("finish=%q", (*rows)[0].FinishKind)
		}
	})
}

// TestRecorderPersistsMeasurementsPG is the real-PostgreSQL check for the new
// explicit-column INSERT: a streamed row and a Complete row round-trip with
// session/finish/timing columns, and task attribution follows WithTaskID.
func TestRecorderPersistsMeasurementsPG(t *testing.T) {
	dsn := os.Getenv("ARTEX_PG_DSN")
	if dsn == "" {
		t.Skip("requires ARTEX_PG_DSN")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "tps-llmrec-" + uuid.NewString()
	defer func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) }()

	ctx := transcript.WithSessionID(context.Background(), "exp12-worker-i7")
	ctx = WithTaskID(ctx, "task-registry-42")

	clock := newTPSFakeClock()
	streamSteps := []tpsStep{
		{advance: 100 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 10}}},
		{advance: 20 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEThinkingDelta, Text: "t"}},
		{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEThinkingSignature}},
		{advance: 30 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SETextDelta, Text: "hi"}},
		{advance: 120 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageDelta, Usage: llm.Usage{OutputTokens: 6, CacheReadTokens: 3}}},
		{advance: 10 * time.Millisecond, ev: llm.StreamEvent{Type: llm.SEMessageStop}},
	}
	rec := Wrap(&tpsProvider{stream: scriptedStream(clock, streamSteps...)}, pg, "test-model", profile, "", "", func() bool { return false })
	rec.now = clock.now
	for _, err := range rec.Stream(ctx, llm.CompletionRequest{}) {
		if err != nil {
			t.Fatal(err)
		}
	}

	var (
		session, finishKind, status, worker, taskID, model string
		streaming, usageFinal                              bool
		ttft, lastOutput, output, cacheRead, latency       int
		expID                                              int64
	)
	err = pg.QueryRow(`SELECT COALESCE(session_id,''), COALESCE(finish_kind,''), streaming, usage_final,
		COALESCE(ttft_ms,-1), COALESCE(last_output_ms,-1), output_tokens, cache_read, latency_ms,
		status, COALESCE(worker,''), COALESCE(task_id,''), exploration_id, model
		FROM llm_usage WHERE profile_name=$1 AND finish_kind IS NOT NULL`, profile).
		Scan(&session, &finishKind, &streaming, &usageFinal, &ttft, &lastOutput, &output, &cacheRead, &latency, &status, &worker, &taskID, &expID, &model)
	if err != nil {
		t.Fatalf("query streamed row: %v", err)
	}
	if session != "exp12-worker-i7" || finishKind != db.FinishKindOK || !streaming || !usageFinal {
		t.Fatalf("persisted stream semantics: session=%q finish=%q streaming=%v usage_final=%v", session, finishKind, streaming, usageFinal)
	}
	if ttft != 120 || lastOutput != 160 || latency != 290 || output != 6 || cacheRead != 3 || status != "ok" {
		t.Fatalf("persisted timing/tokens: ttft=%d last=%d latency=%d output=%d cache=%d status=%q", ttft, lastOutput, latency, output, cacheRead, status)
	}
	if worker != "worker" || taskID != "task-registry-42" || expID != 12 || model != "test-model" {
		t.Fatalf("persisted attribution: worker=%q task=%q exp=%d model=%q", worker, taskID, expID, model)
	}

	// A Complete row must persist streaming=false with NULL ttft/last_output/usage_final.
	clock.advance(0)
	completeProvider := &tpsProvider{complete: func(context.Context) (llm.Message, string, llm.Usage, error) {
		clock.advance(90 * time.Millisecond)
		return llm.Message{}, "stop", llm.Usage{InputTokens: 3, OutputTokens: 2}, nil
	}}
	recComplete := Wrap(completeProvider, pg, "test-model", profile, "", "", func() bool { return false })
	recComplete.now = clock.now
	if _, _, _, err := recComplete.Complete(ctx, llm.CompletionRequest{}); err != nil {
		t.Fatal(err)
	}
	var (
		cStreaming        bool
		cFinish, cStatus  string
		cTTFT, cLast      *int
		cUsageFinal       *bool
		cLatency, cOutput int
	)
	err = pg.QueryRow(`SELECT COALESCE(finish_kind,''), status, streaming, usage_final, ttft_ms, last_output_ms, latency_ms, output_tokens
		FROM llm_usage WHERE profile_name=$1 AND streaming = false`, profile).
		Scan(&cFinish, &cStatus, &cStreaming, &cUsageFinal, &cTTFT, &cLast, &cLatency, &cOutput)
	if err != nil {
		t.Fatalf("query Complete row: %v", err)
	}
	if cStreaming || cFinish != db.FinishKindOK || cStatus != "ok" || cTTFT != nil || cLast != nil || cUsageFinal != nil {
		t.Fatalf("Complete row: finish=%q status=%q streaming=%v ttft=%v last=%v usage_final=%v", cFinish, cStatus, cStreaming, cTTFT, cLast, cUsageFinal)
	}
	if cLatency != 90 || cOutput != 2 {
		t.Fatalf("Complete row latency=%d output=%d, want 90/2", cLatency, cOutput)
	}
}
