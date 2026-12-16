package tui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// key 统一表示可打印字符和 tcell.Key 按键，便于集中比较和生成展示文本。
type key struct {
	code tcell.Key
	ch   rune // 仅 code == tcell.KeyRune 时有效
}

func keyRune(r rune) key {
	return key{code: tcell.KeyRune, ch: r}
}

func keyCode(k tcell.Key) key {
	return key{code: k}
}

func keyFromEvent(event *tcell.EventKey) key {
	if event.Key() == tcell.KeyRune {
		return key{code: tcell.KeyRune, ch: event.Rune()}
	}
	return key{code: event.Key()}
}

// label 生成帮助弹窗和命令面板里展示的按键文本；字母统一小写，大写字母带 shift + 。
func (k key) label() string {
	if k.code == tcell.KeyRune {
		switch {
		case k.ch == ' ':
			return "space"
		case k.ch >= 'a' && k.ch <= 'z':
			return string(k.ch)
		case k.ch >= 'A' && k.ch <= 'Z':
			return "shift + " + string(k.ch-'A'+'a')
		default:
			return string(k.ch)
		}
	}
	if k.code >= tcell.KeyCtrlA && k.code <= tcell.KeyCtrlZ {
		return "ctrl + " + string(rune('a'+int(k.code-tcell.KeyCtrlA)))
	}
	return ""
}

// keymap 集中定义 TUI 中所有快捷键。
// Esc、Tab、Enter、方向键等界面基础按键仍由各控件直接判断。
var keymap = struct {
	quit      key
	forceQuit key
	suspend   key
	amend     key
	copy      key
	palette   key

	globalPull           key
	globalPush           key
	globalFetch          key
	globalCreateWorktree key
	globalCreateBranch   key
	globalCreateTag      key
	globalStash          key
	globalContinue       key
	globalAbort          key

	refPrimary     key
	refDelete      key
	refRename      key
	refFastForward key
	refInclude     key
	refExclude     key
	refWorktree    key

	worktreeSwitch key
	worktreeDelete key
	worktreeLock   key

	commitReset             key
	commitRebase            key
	commitInteractiveRebase key
	commitReword            key
	commitMerge             key
	commitRevert            key
	commitCherryPick        key
	commitBranch            key
	commitTag               key
	commitParent            key
	commitChild             key
	commitOnlyMine          key
	commitDetail            key

	rebasePrev     key
	rebaseNext     key
	rebaseMoveUp   key
	rebaseMoveDown key

	fileOpen    key
	fileHistory key

	changeStage   key
	changeDiscard key

	diffWhitespace  key
	diffSideBySide  key
	diffContextDown key
	diffContextUp   key
	diffFullContext key
	diffChangeNext  key
	diffChangePrev  key
	diffStage       key
	diffDiscard     key

	listDown  key
	listUp    key
	listFirst key
	listLast  key

	dialogClose key
}{
	quit:      keyRune('q'),
	forceQuit: keyCode(tcell.KeyCtrlC),
	suspend:   keyCode(tcell.KeyCtrlZ),
	amend:     keyCode(tcell.KeyCtrlA),
	copy:      keyRune('y'),
	palette:   keyRune('?'),

	globalPull:           keyRune('p'),
	globalPush:           keyRune('P'),
	globalFetch:          keyRune('f'),
	globalCreateWorktree: keyRune('W'),
	globalCreateBranch:   keyRune('B'),
	globalCreateTag:      keyRune('T'),
	globalStash:          keyRune('S'),
	globalContinue:       keyRune('C'),
	globalAbort:          keyRune('A'),

	refPrimary:     keyRune(' '),
	refDelete:      keyRune('d'),
	refRename:      keyRune('r'),
	refFastForward: keyRune('F'),
	refInclude:     keyRune('m'),
	refExclude:     keyRune('M'),
	refWorktree:    keyRune('w'),

	worktreeSwitch: keyRune(' '),
	worktreeDelete: keyRune('d'),
	worktreeLock:   keyRune('l'),

	commitReset:             keyRune('R'),
	commitRebase:            keyRune('r'),
	commitInteractiveRebase: keyRune('i'),
	commitReword:            keyRune('w'),
	commitMerge:             keyRune('m'),
	commitRevert:            keyRune('v'),
	commitCherryPick:        keyRune('c'),
	commitBranch:            keyRune('b'),
	commitTag:               keyRune('t'),
	commitParent:            keyRune('n'),
	commitChild:             keyRune('N'),
	commitOnlyMine:          keyRune('M'),
	commitDetail:            keyRune(' '),

	rebasePrev:     keyRune('h'),
	rebaseNext:     keyRune('l'),
	rebaseMoveUp:   keyRune('['),
	rebaseMoveDown: keyRune(']'),

	fileOpen:    keyRune('o'),
	fileHistory: keyRune('h'),

	changeStage:   keyRune(' '),
	changeDiscard: keyRune('d'),

	diffWhitespace:  keyRune('w'),
	diffSideBySide:  keyRune('s'),
	diffContextDown: keyRune('['),
	diffContextUp:   keyRune(']'),
	diffFullContext: keyRune('a'),
	diffChangeNext:  keyRune('n'),
	diffChangePrev:  keyRune('N'),
	diffStage:       keyRune(' '),
	diffDiscard:     keyRune('d'),

	listDown:  keyRune('j'),
	listUp:    keyRune('k'),
	listFirst: keyRune('g'),
	listLast:  keyRune('G'),

	dialogClose: keyRune('q'),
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
		{keymap.quit.label() + " / " + keymap.forceQuit.label(), "Quit"},
		{keymap.palette.label(), "Open command palette"},
		{keymap.suspend.label(), "Suspend to background"},
		{keymap.globalPull.label(), "Pull current branch"},
		{keymap.globalPush.label(), "Push current branch"},
		{keymap.globalFetch.label(), "Fetch remote branches and tags"},
		{keymap.globalCreateWorktree.label(), "Create worktree with a new branch from HEAD"},
		{keymap.globalCreateBranch.label(), "Create and checkout branch from HEAD"},
		{keymap.globalCreateTag.label(), "Create tag from HEAD"},
		{keymap.globalStash.label(), "Stash local changes on Local Changes tab"},
		{keymap.amend.label(), "Toggle amend on Local Changes tab"},
		{keymap.globalContinue.label(), "Continue unfinished rebase, merge, squash, revert or cherry-pick"},
		{keymap.globalAbort.label(), "Abort unfinished rebase, merge, squash, revert or cherry-pick"},
	}},
	{"Sidebar", []keyBinding{
		{keymap.refPrimary.label(), "Checkout branch or tag, apply stash"},
		{keymap.refDelete.label(), "Delete branch, tag or stash"},
		{keymap.refRename.label(), "Rename local branch or tag"},
		{keymap.refFastForward.label(), "Fast-forward local branch from its upstream"},
		{keymap.refInclude.label(), "Show only commits of branch"},
		{keymap.refExclude.label(), "Hide commits of branch"},
		{keymap.refWorktree.label(), "Create worktree from branch"},
		{keymap.copy.label(), "Copy ref name"},
	}},
	{"Worktrees", []keyBinding{
		{keymap.worktreeSwitch.label(), "Switch to worktree"},
		{keymap.worktreeDelete.label(), "Delete worktree"},
		{keymap.worktreeLock.label(), "Lock or unlock worktree"},
		{keymap.copy.label(), "Copy worktree path"},
	}},
	{"All Commits", []keyBinding{
		{keymap.commitReset.label(), "Reset current branch to selected commit"},
		{keymap.commitRebase.label(), "Rebase current branch onto selected commit"},
		{keymap.commitInteractiveRebase.label(), "Start interactive rebase"},
		{keymap.commitReword.label(), "Reword selected commit"},
		{keymap.commitMerge.label(), "Merge selected commit into current branch"},
		{keymap.commitRevert.label(), "Revert selected commit"},
		{keymap.commitCherryPick.label(), "Cherry-pick selected commit onto current branch"},
		{keymap.commitBranch.label(), "Create and checkout branch from selected commit"},
		{keymap.commitTag.label(), "Create tag from selected commit"},
		{keymap.commitParent.label(), "Jump to first parent of selected commit"},
		{keymap.commitChild.label(), "Jump to first child of selected commit"},
		{keymap.commitOnlyMine.label(), "Show only my commits"},
		{keymap.copy.label(), "Copy short hash and subject"},
	}},
	{"Interactive Rebase", []keyBinding{
		{"← / " + keymap.rebasePrev.label(), "Previous rebase action"},
		{"→ / " + keymap.rebaseNext.label(), "Next rebase action"},
		{keymap.rebaseMoveUp.label() + " / " + keymap.rebaseMoveDown.label(), "Move selected commit up or down"},
	}},
	{"Commit Detail", []keyBinding{
		{keymap.commitDetail.label(), "Show or close full commit detail"},
	}},
	{"Commit Files", []keyBinding{
		{keymap.fileOpen.label(), "Open file in default app"},
		{keymap.fileHistory.label(), "Show file history"},
		{keymap.copy.label(), "Copy file or folder path"},
	}},
	{"Local Changes", []keyBinding{
		{keymap.changeStage.label(), "Stage or unstage file or folder"},
		{keymap.changeDiscard.label(), "Discard changes"},
		{keymap.fileOpen.label(), "Open file in default app"},
		{keymap.fileHistory.label(), "Show file history"},
		{keymap.copy.label(), "Copy file or folder path"},
	}},
	{"File Diff", []keyBinding{
		{keymap.diffStage.label(), "Stage or unstage selected lines"},
		{keymap.diffDiscard.label(), "Discard selected lines"},
		{keymap.diffWhitespace.label(), "Toggle whitespace"},
		{keymap.diffSideBySide.label(), "Toggle side-by-side view"},
		{keymap.diffFullContext.label(), "Toggle full file diff"},
		{keymap.diffChangeNext.label(), "Jump to next change"},
		{keymap.diffChangePrev.label(), "Jump to previous change"},
		{keymap.diffContextDown.label() + " / " + keymap.diffContextUp.label(), "Decrease or increase diff context"},
		{keymap.copy.label(), "Copy selected lines"},
	}},
	{"Navigation", []keyBinding{
		{"↑ / ↓ or " + keymap.listDown.label() + " / " + keymap.listUp.label(), "Move cursor"},
		{"pgup / pgdn", "Page up or down"},
		{"home / end or " + keymap.listFirst.label() + " / " + keymap.listLast.label(), "First or last item"},
		{"tab / shift + tab", "Switch focus"},
		{"enter", "Confirm or expand folder"},
		{"esc", "Close popup or leave input"},
		{keymap.dialogClose.label(), "Close popup"},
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
