package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestKeymapNoConflicts(t *testing.T) {
	global := map[string]key{
		"quit":                 keymap.quit,
		"forceQuit":            keymap.forceQuit,
		"suspend":              keymap.suspend,
		"amend":                keymap.amend,
		"palette":              keymap.palette,
		"console":              keymap.console,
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
	navigation := map[string]key{
		"listDown":  keymap.listDown,
		"listUp":    keymap.listUp,
		"listFirst": keymap.listFirst,
		"listLast":  keymap.listLast,
		"escape":    keymap.escape,
		"enter":     keymap.enter,
		"tab":       keymap.tab,
		"backtab":   keymap.backtab,
		"up":        keymap.up,
		"down":      keymap.down,
		"left":      keymap.left,
		"right":     keymap.right,
		"pgUp":      keymap.pgUp,
		"pgDn":      keymap.pgDn,
		"home":      keymap.home,
		"end":       keymap.end,
	}

	covered := make(map[string]bool)
	assertUnique := func(scope string, keys map[string]key) map[key]string {
		t.Helper()
		seen := make(map[key]string, len(keys))
		for name, k := range keys {
			covered[name] = true
			if k == (key{}) {
				t.Errorf("%s key %s is zero", scope, name)
				continue
			}
			if prev, exists := seen[k]; exists {
				t.Errorf("%s duplicate key %q for %s and %s", scope, k.label(), prev, name)
			}
			seen[k] = name
		}
		return seen
	}

	globalSeen := assertUnique("Global", global)
	navSeen := assertUnique("Navigation", navigation)
	for k, navName := range navSeen {
		if gName, exists := globalSeen[k]; exists {
			t.Errorf("Global.%s conflicts with Navigation.%s on key %q", gName, navName, k.label())
		}
	}

	// 主面板局部快捷键不能内部冲突，也不能与全局/导航键冲突（全局捕获先拦截）。
	panels := map[string]map[string]key{
		"Sidebar": {
			"refPrimary":        keymap.refPrimary,
			"refDelete":         keymap.refDelete,
			"refRename":         keymap.refRename,
			"refFastForward":    keymap.refFastForward,
			"refInclude":        keymap.refInclude,
			"refExclude":        keymap.refExclude,
			"refWorktree":       keymap.refWorktree,
			"reset":             keymap.reset,
			"rebase":            keymap.rebase,
			"interactiveRebase": keymap.interactiveRebase,
			"merge":             keymap.merge,
			"revert":            keymap.revert,
			"cherryPick":        keymap.cherryPick,
			"copy":              keymap.copy,
		},
		"Worktrees": {
			"worktreeSwitch": keymap.worktreeSwitch,
			"worktreeDelete": keymap.worktreeDelete,
			"worktreeLock":   keymap.worktreeLock,
			"copy":           keymap.copy,
		},
		"All Commits": {
			"commitCreateBranch": keymap.commitCreateBranch,
			"commitCreateTag":    keymap.commitCreateTag,
			"commitJumpParent":   keymap.commitJumpParent,
			"commitJumpChild":    keymap.commitJumpChild,
			"commitOnlyMine":     keymap.commitOnlyMine,
			"commitDetail":       keymap.commitDetail,
			"reset":              keymap.reset,
			"rebase":             keymap.rebase,
			"interactiveRebase":  keymap.interactiveRebase,
			"reword":             keymap.reword,
			"merge":              keymap.merge,
			"revert":             keymap.revert,
			"cherryPick":         keymap.cherryPick,
			"copy":               keymap.copy,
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
		for k, name := range panelSeen {
			if gName, exists := globalSeen[k]; exists {
				t.Errorf("%s.%s shadowed by Global.%s on key %q", panel, name, gName, k.label())
			}
			if navName, exists := navSeen[k]; exists {
				t.Errorf("%s.%s conflicts with Navigation.%s on key %q", panel, name, navName, k.label())
			}
		}
	}

	// 弹窗内的快捷键在弹窗打开时不受主面板全局键影响，只校验自身及列表导航不冲突。
	rebase := map[string]key{
		"rebasePrev":     keymap.rebasePrev,
		"rebaseNext":     keymap.rebaseNext,
		"rebaseMoveUp":   keymap.rebaseMoveUp,
		"rebaseMoveDown": keymap.rebaseMoveDown,
		"listDown":       keymap.listDown,
		"listUp":         keymap.listUp,
		"listFirst":      keymap.listFirst,
		"listLast":       keymap.listLast,
		"dialogClose":    keymap.dialogClose,
	}
	assertUnique("Interactive Rebase", rebase)

	// 用反射校验所有 keymap 字段都已被某个作用域覆盖，防止新增快捷键忘了写进测试。
	keymapType := reflect.TypeOf(keymap)
	all := make(map[string]bool, keymapType.NumField())
	for i := 0; i < keymapType.NumField(); i++ {
		all[keymapType.Field(i).Name] = true
	}
	for name := range all {
		if !covered[name] {
			t.Errorf("keymap.%s is not covered by any scope in TestKeymapNoConflicts", name)
		}
	}
	for name := range covered {
		if !all[name] {
			t.Errorf("scope references unknown keymap field %q", name)
		}
	}
}

func TestKeyFromEvent(t *testing.T) {
	cases := []struct {
		name  string
		event *tcell.EventKey
		want  key
	}{
		{"uppercase rune", tcell.NewEventKey(tcell.KeyRune, 'P', tcell.ModShift), runeKey('P')},
		{"space", tcell.NewEventKey(tcell.KeyRune, ' ', tcell.ModNone), runeKey(' ')},
		{"ctrl+a", tcell.NewEventKey(tcell.KeyCtrlA, 0, tcell.ModCtrl), keymap.amend},
		{"ctrl+z", tcell.NewEventKey(tcell.KeyCtrlZ, 0, tcell.ModCtrl), keymap.suspend},
		{"ctrl+c", tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModCtrl), keymap.forceQuit},
		{"ctrl+r", tcell.NewEventKey(tcell.KeyCtrlR, 0, tcell.ModCtrl), keymap.refRename},
	}
	for _, tc := range cases {
		if got := keyFromEvent(tc.event); got != tc.want {
			t.Errorf("%s: keyFromEvent = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestRenderKeyBindingsFormatting(t *testing.T) {
	if got := runeKey(' ').label(); got != "space" {
		t.Errorf("space label = %q, want space", got)
	}
	if got := runeKey('q').label(); got != "q" {
		t.Errorf("q label = %q, want q", got)
	}
	if got := runeKey('?').label(); got != "?" {
		t.Errorf("? label = %q, want ?", got)
	}
	if got := runeKey('P').label(); got != "shift + p" {
		t.Errorf("P label = %q, want shift + p", got)
	}
	if got := keymap.amend.label(); got != "ctrl + a" {
		t.Errorf("amend label = %q, want ctrl + a", got)
	}
	if got := keymap.suspend.label(); got != "ctrl + z" {
		t.Errorf("suspend label = %q, want ctrl + z", got)
	}
	if got := keymap.forceQuit.label(); got != "ctrl + c" {
		t.Errorf("forceQuit label = %q, want ctrl + c", got)
	}
	for k, want := range map[key]string{
		keymap.escape:  "esc",
		keymap.enter:   "enter",
		keymap.tab:     "tab",
		keymap.backtab: "shift + tab",
		keymap.up:      "↑",
		keymap.down:    "↓",
		keymap.left:    "←",
		keymap.right:   "→",
		keymap.pgUp:    "pgup",
		keymap.pgDn:    "pgdn",
		keymap.home:    "home",
		keymap.end:     "end",
		keymap.console: "f12",
	} {
		if got := k.label(); got != want {
			t.Errorf("key %+v label = %q, want %q", k, got, want)
		}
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
