package core

import (
	"fmt"
	"testing"
	"time"
)

func TestAppendDebugLog(t *testing.T) {
	disabled := &State{}
	disabled.AppendDebugLog("ignored")
	if disabled.DebugLog != nil {
		t.Fatalf("disabled DebugLog = %v, want nil", disabled.DebugLog)
	}

	var empty *DebugLog
	if entries := empty.Entries(); entries != nil {
		t.Fatalf("nil DebugLog Entries = %v, want nil", entries)
	}

	state := &State{Debug: true}
	state.AppendDebugLog("")
	if state.DebugLog == nil {
		t.Fatal("DebugLog is nil after first AppendDebugLog")
	}
	if entries := state.DebugLog.Entries(); len(entries) != 0 {
		t.Fatalf("empty log length = %d, want 0", len(entries))
	}

	for i := 0; i < debugLogLimit+5; i++ {
		state.AppendDebugLog(fmt.Sprintf("m%d", i))
	}
	entries := state.DebugLog.Entries()
	if len(entries) != debugLogLimit {
		t.Fatalf("len(Entries) = %d, want %d", len(entries), debugLogLimit)
	}
	if got, want := entries[0].Message, "m5"; got != want {
		t.Errorf("Entries[0].Message = %q, want %q", got, want)
	}
	if got, want := entries[len(entries)-1].Message, fmt.Sprintf("m%d", debugLogLimit+4); got != want {
		t.Errorf("Entries[last].Message = %q, want %q", got, want)
	}
}

func TestRecordRepaintDisabled(t *testing.T) {
	state := &State{}
	at := time.Unix(1700000000, 0)
	state.RecordRepaintRequest(at, false)
	state.RecordRepaintFrame(at, at.Add(time.Millisecond), at.Add(2*time.Millisecond))
	if state.Repaint != nil {
		t.Fatalf("Repaint = %v, want nil", state.Repaint)
	}
}

func TestRecordRepaint(t *testing.T) {
	state := &State{Debug: true}
	at := time.Unix(1700000000, 0)
	state.RecordRepaintFrame(at, at.Add(2*time.Millisecond), at.Add(3*time.Millisecond))
	state.RecordRepaintRequest(at, false)
	state.RecordRepaintRequest(at.Add(100*time.Millisecond), true)

	if state.Repaint == nil {
		t.Fatal("Repaint is nil after RecordRepaint")
	}
	columns := state.Repaint.Columns(at, 1)
	if len(columns) != 1 {
		t.Fatalf("len(Columns) = %d, want 1", len(columns))
	}
	got := columns[0]
	if got.Seconds != 1 {
		t.Errorf("Seconds = %d, want 1", got.Seconds)
	}
	if got.Requests != 2 {
		t.Errorf("Requests = %d, want 2", got.Requests)
	}
	if got.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1", got.Skipped)
	}
	if got.Frames != 1 {
		t.Errorf("Frames = %d, want 1", got.Frames)
	}
	if got.Peak != 3*time.Millisecond {
		t.Errorf("Peak = %v, want 3ms", got.Peak)
	}
}

func TestRepaintStatsAggregates(t *testing.T) {
	base := time.Unix(1700000000, 0)
	stats := &RepaintStats{}
	stats.Request(base, false)
	stats.Request(base.Add(100*time.Millisecond), true)
	stats.Request(base.Add(2*time.Second), false)
	stats.Frame(base, base.Add(2*time.Millisecond), base.Add(3*time.Millisecond))

	columns := stats.Columns(base.Add(2*time.Second), 3)
	if len(columns) != 3 {
		t.Fatalf("len(Columns) = %d, want 3", len(columns))
	}
	got := columns[2]
	if got.Seconds != 3 {
		t.Errorf("Seconds = %d, want 3", got.Seconds)
	}
	if got.Requests != 3 {
		t.Errorf("Requests = %d, want 3", got.Requests)
	}
	if got.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1", got.Skipped)
	}
	if got.Frames != 1 {
		t.Errorf("Frames = %d, want 1", got.Frames)
	}
	if got.Draw != 2*time.Millisecond {
		t.Errorf("Draw = %v, want 2ms", got.Draw)
	}
	if got.Flush != 1*time.Millisecond {
		t.Errorf("Flush = %v, want 1ms", got.Flush)
	}
	if got.Peak != 3*time.Millisecond {
		t.Errorf("Peak = %v, want 3ms", got.Peak)
	}
}

func TestRepaintStatsExpires(t *testing.T) {
	base := time.Unix(1700000000, 0)
	stats := &RepaintStats{}
	stats.Request(base, false)
	stats.Frame(base, base.Add(time.Millisecond), base.Add(2*time.Millisecond))

	columns := stats.Columns(base.Add(61*time.Second), 60)
	var requests, frames int
	for _, col := range columns {
		requests += col.Requests
		frames += col.Frames
	}
	if requests != 0 || frames != 0 {
		t.Errorf("expired stats: requests = %d, frames = %d, want 0, 0", requests, frames)
	}
}

func TestRepaintStatsGroupsColumns(t *testing.T) {
	base := time.Unix(1700000000, 0)
	stats := &RepaintStats{}
	for sec := 0; sec < repaintWindow; sec++ {
		stats.Request(base.Add(time.Duration(sec)*time.Second), false)
	}

	columns := stats.Columns(base.Add((repaintWindow-1)*time.Second), 5)
	if len(columns) != 5 {
		t.Fatalf("len(Columns) = %d, want 5", len(columns))
	}
	for i, col := range columns {
		if col.Seconds != 12 {
			t.Errorf("column %d Seconds = %d, want 12", i, col.Seconds)
		}
		if col.Requests != 12 {
			t.Errorf("column %d Requests = %d, want 12", i, col.Requests)
		}
	}
}

func TestRepaintStatsFrameUsesStartSecond(t *testing.T) {
	base := time.Unix(1700000000, 0)
	stats := &RepaintStats{}
	stats.Frame(base, base.Add(200*time.Millisecond), base.Add(300*time.Millisecond))
	stats.Frame(base.Add(1100*time.Millisecond), base.Add(1200*time.Millisecond), base.Add(1300*time.Millisecond))

	// 60 列时每列正好一秒；窗口从 2 秒前开始，前 57 列是统计开始前的空桶。
	columns := stats.Columns(base.Add(2*time.Second), 60)
	if got := columns[57].Frames; got != 1 {
		t.Errorf("second 0 Frames = %d, want 1", got)
	}
	if got := columns[58].Frames; got != 1 {
		t.Errorf("second 1 Frames = %d, want 1", got)
	}
	if got := columns[58].Peak; got != 200*time.Millisecond {
		t.Errorf("second 1 Peak = %v, want 200ms", got)
	}
	if got := columns[59].Frames; got != 0 {
		t.Errorf("second 2 Frames = %d, want 0", got)
	}
}
