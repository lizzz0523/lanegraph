package tui

import (
	"strings"
	"testing"

	"github.com/rivo/tview"
)

func TestKeymapNoConflicts(t *testing.T) {
	global := map[string]rune{
		"quit":                 keymap.quit,
		"palette":              keymap.palette,
		"globalPull":           keymap.globalPull,
		"globalPush":           keymap.globalPush,
		"globalFetch":          keymap.globalFetch,
		"globalCreateWorktree": keymap.globalCreateWorktree,
		"globalCreateBranch":   keymap.globalCreateBranch,
		"globalCreateTag":      keymap.globalCreateTag,
		"globalStash":          keymap.globalStash,
		"globalContinue":       keymap.globalContinue,
		"globalAbort":          keymap.globalAbort,
	}
	navigation := map[string]rune{
		"listDown":  keymap.listDown,
		"listUp":    keymap.listUp,
		"listFirst": keymap.listFirst,
		"listLast":  keymap.listLast,
	}

	assertUnique := func(scope string, keys map[string]rune) map[rune]string {
		t.Helper()
		seen := make(map[rune]string, len(keys))
		for name, r := range keys {
			if r == 0 {
				t.Errorf("%s key %s is zero", scope, name)
				continue
			}
			if prev, exists := seen[r]; exists {
				t.Errorf("%s duplicate key %q for %s and %s", scope, r, prev, name)
			}
			seen[r] = name
		}
		return seen
	}

	globalSeen := assertUnique("Global", global)
	navSeen := assertUnique("Navigation", navigation)
	for r, navName := range navSeen {
		if gName, exists := globalSeen[r]; exists {
			t.Errorf("Global.%s conflicts with Navigation.%s on key %q", gName, navName, r)
		}
	}

	// 主面板局部快捷键不能内部冲突，也不能与全局/导航键冲突（全局捕获先拦截）。
	panels := map[string]map[string]rune{
		"Sidebar": {
			"refPrimary":     keymap.refPrimary,
			"refDelete":      keymap.refDelete,
			"refRename":      keymap.refRename,
			"refFastForward": keymap.refFastForward,
			"refInclude":     keymap.refInclude,
			"refExclude":     keymap.refExclude,
			"refWorktree":    keymap.refWorktree,
			"copy":           keymap.copy,
		},
		"Worktrees": {
			"worktreeSwitch": keymap.worktreeSwitch,
			"worktreeDelete": keymap.worktreeDelete,
			"worktreeLock":   keymap.worktreeLock,
			"copy":           keymap.copy,
		},
		"All Commits": {
			"commitReset":             keymap.commitReset,
			"commitRebase":            keymap.commitRebase,
			"commitInteractiveRebase": keymap.commitInteractiveRebase,
			"commitReword":            keymap.commitReword,
			"commitMerge":             keymap.commitMerge,
			"commitRevert":            keymap.commitRevert,
			"commitCherryPick":        keymap.commitCherryPick,
			"commitBranch":            keymap.commitBranch,
			"commitTag":               keymap.commitTag,
			"commitParent":            keymap.commitParent,
			"commitChild":             keymap.commitChild,
			"commitOnlyMine":          keymap.commitOnlyMine,
			"commitDetail":            keymap.commitDetail,
			"copy":                    keymap.copy,
		},
		"Commit Files": {
			"fileOpen":    keymap.fileOpen,
			"fileHistory": keymap.fileHistory,
			"copy":        keymap.copy,
		},
		"Local Changes": {
			"changeStage":   keymap.changeStage,
			"changeDiscard": keymap.changeDiscard,
			"fileOpen":      keymap.fileOpen,
			"fileHistory":   keymap.fileHistory,
			"copy":          keymap.copy,
		},
		"File Diff": {
			"diffWhitespace":  keymap.diffWhitespace,
			"diffSideBySide":  keymap.diffSideBySide,
			"diffContextDown": keymap.diffContextDown,
			"diffContextUp":   keymap.diffContextUp,
			"diffFullContext": keymap.diffFullContext,
			"diffChangeNext":  keymap.diffChangeNext,
			"diffChangePrev":  keymap.diffChangePrev,
			"diffStage":       keymap.diffStage,
			"diffDiscard":     keymap.diffDiscard,
			"copy":            keymap.copy,
		},
	}

	for panel, keys := range panels {
		panelSeen := assertUnique(panel, keys)
		for r, name := range panelSeen {
			if gName, exists := globalSeen[r]; exists {
				t.Errorf("%s.%s shadowed by Global.%s on key %q", panel, name, gName, r)
			}
			if navName, exists := navSeen[r]; exists {
				t.Errorf("%s.%s conflicts with Navigation.%s on key %q", panel, name, navName, r)
			}
		}
	}

	// 弹窗内的快捷键在弹窗打开时不受主面板全局键影响，只校验自身及列表导航不冲突。
	assertUnique("Interactive Rebase", map[string]rune{
		"rebasePrev":     keymap.rebasePrev,
		"rebaseNext":     keymap.rebaseNext,
		"rebaseMoveUp":   keymap.rebaseMoveUp,
		"rebaseMoveDown": keymap.rebaseMoveDown,
		"listDown":       keymap.listDown,
		"listUp":         keymap.listUp,
		"listFirst":      keymap.listFirst,
		"listLast":       keymap.listLast,
		"dialogClose":    keymap.dialogClose,
	})
}

func TestRenderKeyBindingsFormatting(t *testing.T) {
	if got := keyLabel(' '); got != "space" {
		t.Errorf("keyLabel(' ') = %q, want space", got)
	}
	if got := keyLabel('q'); got != "q" {
		t.Errorf("keyLabel('q') = %q, want q", got)
	}
	if got := keyLabel('?'); got != "?" {
		t.Errorf("keyLabel('?') = %q, want ?", got)
	}
	if got := keyLabel('P'); got != "shift + p" {
		t.Errorf("keyLabel('P') = %q, want shift + p", got)
	}

	rendered := renderKeyBindings()
	for _, group := range keyBindings {
		if !strings.Contains(rendered, group.name) {
			t.Errorf("renderKeyBindings missing group %q", group.name)
		}
	}

	// 所有绑定行的说明列必须对齐到同一视觉列（包含 ←/→/↑/↓ 等按键标签）。
	var bindingDescs []string
	for _, group := range keyBindings {
		for _, binding := range group.bindings {
			bindingDescs = append(bindingDescs, binding.desc)
		}
	}
	descCol := -1
	idx := 0
	for _, line := range strings.Split(rendered, "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		if idx >= len(bindingDescs) {
			t.Fatalf("unexpected extra binding line: %q", line)
		}
		prefix, _, ok := strings.Cut(line, bindingDescs[idx])
		if !ok {
			t.Fatalf("binding line %q missing desc %q", line, bindingDescs[idx])
		}
		idx++
		col := tview.TaggedStringWidth(prefix)
		if descCol < 0 {
			descCol = col
		} else if col != descCol {
			t.Errorf("binding line %q desc column = %d, want %d", line, col, descCol)
		}
	}
	if idx != len(bindingDescs) {
		t.Errorf("rendered %d binding lines, want %d", idx, len(bindingDescs))
	}
	if descCol <= 2 {
		t.Errorf("expected non-trivial desc column, got %d", descCol)
	}
}
