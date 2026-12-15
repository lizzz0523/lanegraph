package tui

import "testing"

func newTestPaletteState(items []paletteItem) *paletteState {
	state := &paletteState{stack: []paletteFrame{{items: items}}}
	state.setQuery("")
	return state
}

func TestPaletteStateFilterAndNavigation(t *testing.T) {
	ran := ""
	state := newTestPaletteState([]paletteItem{
		{label: "Push current branch", execute: func() { ran = "push" }},
		{label: "Stash local changes", available: func() bool { return false }, execute: func() { ran = "stash" }},
		{label: "Pull current branch", execute: func() { ran = "pull" }},
	})

	state.setQuery("  CURRENT ")
	entries := state.entries()
	if len(entries) != 2 || entries[0].item.label != "Push current branch" || entries[1].item.label != "Pull current branch" {
		t.Fatalf("filtered entries = %+v, want push and pull", entries)
	}
	if state.current() != 0 || state.query() != "  CURRENT " {
		t.Errorf("after query: current=%d query=%q", state.current(), state.query())
	}

	// 单步移动首尾循环，翻页移动收拢到边界。
	state.move(1)
	if state.current() != 1 {
		t.Errorf("current after move(1) = %d, want 1", state.current())
	}
	state.move(1)
	if state.current() != 0 {
		t.Errorf("current after wrap down = %d, want 0", state.current())
	}
	state.move(-1)
	if state.current() != 1 {
		t.Errorf("current after wrap up = %d, want 1", state.current())
	}
	state.move(10)
	if state.current() != 1 {
		t.Errorf("current after page beyond end = %d, want 1", state.current())
	}
	state.setCurrent(-5)
	if state.current() != 0 {
		t.Errorf("current after negative set = %d, want 0", state.current())
	}

	// 无匹配时 current 为 -1，激活无效果。
	state.setQuery("no-such-command")
	if state.count() != 0 || state.current() != -1 {
		t.Errorf("empty filter: count=%d current=%d, want 0 and -1", state.count(), state.current())
	}
	if action, execute := state.activate(); action != paletteActivateNone || execute != nil {
		t.Errorf("activate on empty = (%v, nil=%v), want none", action, execute == nil)
	}

	// 禁用项保留在列表中但不可激活。
	state.setQuery("stash")
	entries = state.entries()
	if len(entries) != 1 || entries[0].enabled {
		t.Fatalf("stash entries = %+v, want one disabled entry", entries)
	}
	if action, execute := state.activate(); action != paletteActivateNone || execute != nil {
		t.Errorf("activate disabled = (%v, nil=%v), want none", action, execute == nil)
	}

	state.setQuery("push")
	action, execute := state.activate()
	if action != paletteActivateRun || execute == nil {
		t.Fatalf("activate push = (%v, nil=%v), want run", action, execute == nil)
	}
	execute()
	if ran != "push" {
		t.Errorf("ran = %q, want push", ran)
	}
}

func TestPaletteStatePushPopRestoresFrame(t *testing.T) {
	state := newTestPaletteState([]paletteItem{
		{label: "Show help", execute: func() {}},
		{
			label: "Delete branch or tag",
			children: func() []paletteItem {
				return []paletteItem{
					{label: "Branch: main", execute: func() {}},
					{label: "Tag: v1.0", execute: func() {}},
				}
			},
		},
		{label: "Quit", execute: func() {}},
	})

	state.setQuery("delete")
	if action, _ := state.activate(); action != paletteActivatePush {
		t.Fatalf("activate children = %v, want push", action)
	}
	if state.depth() != 2 {
		t.Fatalf("depth = %d, want 2", state.depth())
	}
	if state.query() != "" || state.count() != 2 || state.current() != 0 {
		t.Errorf("pushed frame: query=%q count=%d current=%d", state.query(), state.count(), state.current())
	}

	state.setQuery("v1")
	if state.depth() != 2 || state.count() != 1 {
		t.Fatalf("filtered child frame: depth=%d count=%d", state.depth(), state.count())
	}

	// 返回上一层恢复搜索文本、过滤结果和选中项。
	if !state.pop() {
		t.Fatal("pop from child returned false")
	}
	if state.depth() != 1 || state.query() != "delete" || state.count() != 1 || state.current() != 0 {
		t.Errorf("restored frame: depth=%d query=%q count=%d current=%d",
			state.depth(), state.query(), state.count(), state.current())
	}
	if state.top().items[state.top().filtered[0]].label != "Delete branch or tag" {
		t.Errorf("restored label = %q", state.top().items[state.top().filtered[0]].label)
	}

	// 清空过滤后选第二项进入下级，返回时恢复选中项。
	state.setQuery("")
	state.move(1)
	if state.current() != 1 {
		t.Fatalf("current = %d, want 1", state.current())
	}
	if action, _ := state.activate(); action != paletteActivatePush {
		t.Fatalf("second activate children = %v, want push", action)
	}
	if !state.pop() || state.current() != 1 {
		t.Errorf("current after pop = %d, want 1", state.current())
	}
	if state.pop() {
		t.Error("pop from root returned true")
	}
}
