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
	state.page(1)
	if state.current() != 1 {
		t.Errorf("current after page(1) at end = %d, want 1", state.current())
	}
	state.page(10)
	if state.current() != 1 {
		t.Errorf("current after page beyond end = %d, want 1", state.current())
	}
	state.setCurrent(0)
	state.page(-1)
	if state.current() != 0 {
		t.Errorf("current after page(-1) at start = %d, want 0", state.current())
	}
	state.page(-10)
	if state.current() != 0 {
		t.Errorf("current after page beyond start = %d, want 0", state.current())
	}
	state.setCurrent(-5)
	if state.current() != 0 {
		t.Errorf("current after negative set = %d, want 0", state.current())
	}

	// 无匹配时 current 为 -1，移动与激活均安全无效果。
	state.setQuery("no-such-command")
	if state.count() != 0 || state.current() != -1 {
		t.Errorf("empty filter: count=%d current=%d, want 0 and -1", state.count(), state.current())
	}
	state.move(1)
	state.move(-1)
	state.page(1)
	state.page(-1)
	if state.current() != -1 {
		t.Errorf("move on empty filter: current=%d, want -1", state.current())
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
		{label: "Help", execute: func() {}},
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
	if entries := state.entries(); len(entries) != 1 || entries[0].item.label != "Delete branch or tag" {
		t.Errorf("restored entries = %+v", entries)
	}

	// 禁用且带 children 的条目不可激活，也不能压栈。
	childState := newTestPaletteState([]paletteItem{
		{
			label:     "Disabled group",
			available: func() bool { return false },
			children:  func() []paletteItem { return []paletteItem{{label: "Child"}} },
		},
		{
			label:    "Empty group",
			children: func() []paletteItem { return nil },
		},
	})
	if action, execute := childState.activate(); action != paletteActivateNone || execute != nil || childState.depth() != 1 {
		t.Errorf("activate disabled children = (%v, nil=%v, depth=%d), want none at depth 1",
			action, execute == nil, childState.depth())
	}

	// children 返回空列表时仍正常压栈，子层无选中项且 pop 可恢复父层。
	childState.move(1)
	if action, _ := childState.activate(); action != paletteActivatePush {
		t.Fatalf("activate empty children = %v, want push", action)
	}
	if childState.depth() != 2 || childState.count() != 0 || childState.current() != -1 {
		t.Errorf("empty child frame: depth=%d count=%d current=%d",
			childState.depth(), childState.count(), childState.current())
	}
	if action, execute := childState.activate(); action != paletteActivateNone || execute != nil {
		t.Errorf("activate in empty child frame = (%v, nil=%v), want none", action, execute == nil)
	}
	if !childState.pop() || childState.depth() != 1 || childState.current() != 1 {
		t.Errorf("pop from empty child frame: depth=%d current=%d", childState.depth(), childState.current())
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
