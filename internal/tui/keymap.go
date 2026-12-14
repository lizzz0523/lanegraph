package tui

import (
	"strings"

	"github.com/mattn/go-runewidth"
)

// keymap 集中定义 TUI 中所有可打印字符快捷键。
// Ctrl 组合键、Esc、Tab、Enter 等 tcell.Key 不在其中，仍在各控件里直接判断。
var keymap = struct {
	quit rune
	help rune
	copy rune

	globalPull           rune
	globalPush           rune
	globalFetch          rune
	globalCreateWorktree rune
	globalCreateBranch   rune
	globalCreateTag      rune
	globalStash          rune
	globalContinue       rune
	globalAbort          rune

	refPrimary     rune
	refDelete      rune
	refRename      rune
	refFastForward rune
	refInclude     rune
	refExclude     rune
	refWorktree    rune

	worktreeSwitch rune
	worktreeDelete rune
	worktreeLock   rune

	commitReset             rune
	commitRebase            rune
	commitInteractiveRebase rune
	commitReword            rune
	commitMerge             rune
	commitRevert            rune
	commitCherryPick        rune
	commitBranch            rune
	commitTag               rune
	commitParent            rune
	commitChild             rune
	commitOnlyMine          rune
	commitDetail            rune

	rebasePrev     rune
	rebaseNext     rune
	rebaseMoveUp   rune
	rebaseMoveDown rune

	fileOpen    rune
	fileHistory rune

	changeStage   rune
	changeDiscard rune

	diffWhitespace  rune
	diffSideBySide  rune
	diffContextDown rune
	diffContextUp   rune
	diffFullContext rune
	diffChangeNext  rune
	diffChangePrev  rune
	diffStage       rune
	diffDiscard     rune

	listDown  rune
	listUp    rune
	listFirst rune
	listLast  rune

	dialogClose rune
}{
	quit: 'q',
	help: '?',
	copy: 'y',

	globalPull:           'p',
	globalPush:           'P',
	globalFetch:          'f',
	globalCreateWorktree: 'W',
	globalCreateBranch:   'B',
	globalCreateTag:      'T',
	globalStash:          'S',
	globalContinue:       'C',
	globalAbort:          'A',

	refPrimary:     ' ',
	refDelete:      'd',
	refRename:      'r',
	refFastForward: 'F',
	refInclude:     'm',
	refExclude:     'M',
	refWorktree:    'w',

	worktreeSwitch: ' ',
	worktreeDelete: 'd',
	worktreeLock:   'l',

	commitReset:             'R',
	commitRebase:            'r',
	commitInteractiveRebase: 'i',
	commitReword:            'w',
	commitMerge:             'm',
	commitRevert:            'v',
	commitCherryPick:        'c',
	commitBranch:            'b',
	commitTag:               't',
	commitParent:            'n',
	commitChild:             'N',
	commitOnlyMine:          'M',
	commitDetail:            ' ',

	rebasePrev:     'h',
	rebaseNext:     'l',
	rebaseMoveUp:   '[',
	rebaseMoveDown: ']',

	fileOpen:    'o',
	fileHistory: 'h',

	changeStage:   ' ',
	changeDiscard: 'd',

	diffWhitespace:  'w',
	diffSideBySide:  's',
	diffContextDown: '[',
	diffContextUp:   ']',
	diffFullContext: 'a',
	diffChangeNext:  'n',
	diffChangePrev:  'N',
	diffStage:       ' ',
	diffDiscard:     'd',

	listDown:  'j',
	listUp:    'k',
	listFirst: 'g',
	listLast:  'G',

	dialogClose: 'q',
}

// keyLabel 把 rune 转成帮助弹窗里展示的按键文本；统一小写，大写字母编码的快捷键带 shift + 。
func keyLabel(key rune) string {
	switch {
	case key == ' ':
		return "space"
	case key >= 'a' && key <= 'z':
		return string(key)
	case key >= 'A' && key <= 'Z':
		return "shift + " + string(key-'A'+'a')
	default:
		return string(key)
	}
}

// keyBinding 描述一个快捷键及其说明。
type keyBinding struct {
	keys string
	desc string
}

// keyBindings 按面板分组维护快捷键说明，同时用于帮助弹窗。
var keyBindings = []struct {
	name     string
	bindings []keyBinding
}{
	{"Global", []keyBinding{
		{keyLabel(keymap.help), "Show this help"},
		{keyLabel(keymap.quit) + " / ctrl + c", "Quit"},
		{"ctrl + p", "Open command palette"},
		{"ctrl + z", "Suspend to background"},
		{keyLabel(keymap.globalPull), "Pull current branch"},
		{keyLabel(keymap.globalPush), "Push current branch"},
		{keyLabel(keymap.globalFetch), "Fetch remote branches and tags"},
		{keyLabel(keymap.globalCreateWorktree), "Create worktree with a new branch from HEAD"},
		{keyLabel(keymap.globalCreateBranch), "Create and checkout branch from HEAD"},
		{keyLabel(keymap.globalCreateTag), "Create tag from HEAD"},
		{keyLabel(keymap.globalStash), "Stash local changes on Local Changes tab"},
		{keyLabel(keymap.globalContinue), "Continue unfinished rebase, merge, squash, revert or cherry-pick"},
		{keyLabel(keymap.globalAbort), "Abort unfinished rebase, merge, squash, revert or cherry-pick"},
		{"ctrl + a", "Toggle amend on Local Changes tab"},
	}},
	{"Sidebar", []keyBinding{
		{keyLabel(keymap.refPrimary), "Checkout branch or tag, apply stash"},
		{keyLabel(keymap.refDelete), "Delete branch, tag or stash"},
		{keyLabel(keymap.refRename), "Rename local branch or tag"},
		{keyLabel(keymap.refFastForward), "Fast-forward local branch from its upstream"},
		{keyLabel(keymap.refInclude), "Show only commits of branch"},
		{keyLabel(keymap.refExclude), "Hide commits of branch"},
		{keyLabel(keymap.refWorktree), "Create worktree from branch"},
		{keyLabel(keymap.copy), "Copy ref name"},
	}},
	{"Worktrees", []keyBinding{
		{keyLabel(keymap.worktreeSwitch), "Switch to worktree"},
		{keyLabel(keymap.worktreeDelete), "Delete worktree"},
		{keyLabel(keymap.worktreeLock), "Lock or unlock worktree"},
		{keyLabel(keymap.copy), "Copy worktree path"},
	}},
	{"All Commits", []keyBinding{
		{keyLabel(keymap.commitReset), "Reset current branch to selected commit"},
		{keyLabel(keymap.commitRebase), "Rebase current branch onto selected commit"},
		{keyLabel(keymap.commitInteractiveRebase), "Start interactive rebase"},
		{keyLabel(keymap.commitReword), "Reword selected commit"},
		{keyLabel(keymap.commitMerge), "Merge selected commit into current branch"},
		{keyLabel(keymap.commitRevert), "Revert selected commit"},
		{keyLabel(keymap.commitCherryPick), "Cherry-pick selected commit onto current branch"},
		{keyLabel(keymap.commitBranch), "Create and checkout branch from selected commit"},
		{keyLabel(keymap.commitTag), "Create tag from selected commit"},
		{keyLabel(keymap.commitParent), "Jump to first parent of selected commit"},
		{keyLabel(keymap.commitChild), "Jump to first child of selected commit"},
		{keyLabel(keymap.commitOnlyMine), "Show only my commits"},
		{keyLabel(keymap.copy), "Copy short hash and subject"},
	}},
	{"Interactive Rebase", []keyBinding{
		{"← / " + keyLabel(keymap.rebasePrev), "Previous rebase action"},
		{"→ / " + keyLabel(keymap.rebaseNext), "Next rebase action"},
		{keyLabel(keymap.rebaseMoveUp) + " / " + keyLabel(keymap.rebaseMoveDown), "Move selected commit up or down"},
	}},
	{"Commit Detail", []keyBinding{
		{keyLabel(keymap.commitDetail), "Show or close full commit detail"},
	}},
	{"Commit Files", []keyBinding{
		{keyLabel(keymap.fileOpen), "Open file in default app"},
		{keyLabel(keymap.fileHistory), "Show file history"},
		{keyLabel(keymap.copy), "Copy file or folder path"},
	}},
	{"Local Changes", []keyBinding{
		{keyLabel(keymap.changeStage), "Stage or unstage file or folder"},
		{keyLabel(keymap.changeDiscard), "Discard changes"},
		{keyLabel(keymap.fileOpen), "Open file in default app"},
		{keyLabel(keymap.fileHistory), "Show file history"},
		{keyLabel(keymap.copy), "Copy file or folder path"},
	}},
	{"File Diff", []keyBinding{
		{keyLabel(keymap.diffStage), "Stage or unstage selected lines"},
		{keyLabel(keymap.diffDiscard), "Discard selected lines"},
		{keyLabel(keymap.diffWhitespace), "Toggle whitespace"},
		{keyLabel(keymap.diffSideBySide), "Toggle side-by-side view"},
		{keyLabel(keymap.diffFullContext), "Toggle full file diff"},
		{keyLabel(keymap.diffChangeNext), "Jump to next change"},
		{keyLabel(keymap.diffChangePrev), "Jump to previous change"},
		{keyLabel(keymap.diffContextDown) + " / " + keyLabel(keymap.diffContextUp), "Decrease or increase diff context"},
		{keyLabel(keymap.copy), "Copy selected lines"},
	}},
	{"Navigation", []keyBinding{
		{"↑ / ↓ or " + keyLabel(keymap.listDown) + " / " + keyLabel(keymap.listUp), "Move cursor"},
		{"pgup / pgdn", "Page up or down"},
		{"home / end or " + keyLabel(keymap.listFirst) + " / " + keyLabel(keymap.listLast), "First or last item"},
		{"tab / shift + tab", "Switch focus"},
		{"enter", "Confirm or expand folder"},
		{"esc", "Close popup or leave input"},
		{keyLabel(keymap.dialogClose), "Close popup"},
	}},
}

// renderKeyBindings 生成帮助弹窗展示的快捷键列表。
func renderKeyBindings() string {
	width := 0
	for _, group := range keyBindings {
		for _, binding := range group.bindings {
			if w := runewidth.StringWidth(binding.keys); w > width {
				width = w
			}
		}
	}

	var text strings.Builder
	for i, group := range keyBindings {
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(colorAccent.markup(group.name, true))
		text.WriteString("\n")
		for _, binding := range group.bindings {
			text.WriteString("  ")
			text.WriteString(colorAccent.markup(binding.keys))
			text.WriteString(strings.Repeat(" ", width-runewidth.StringWidth(binding.keys)))
			text.WriteString("   ")
			text.WriteString(binding.desc)
			text.WriteString("\n")
		}
	}
	return text.String()
}
