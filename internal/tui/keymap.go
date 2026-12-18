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

func runeKey(r rune) key {
	return key{code: tcell.KeyRune, ch: r}
}

func codeKey(k tcell.Key) key {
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
	switch k.code {
	case tcell.KeyEscape:
		return "esc"
	case tcell.KeyEnter:
		return "enter"
	case tcell.KeyTab:
		return "tab"
	case tcell.KeyBacktab:
		return "shift + tab"
	case tcell.KeyUp:
		return "↑"
	case tcell.KeyDown:
		return "↓"
	case tcell.KeyLeft:
		return "←"
	case tcell.KeyRight:
		return "→"
	case tcell.KeyPgUp:
		return "pgup"
	case tcell.KeyPgDn:
		return "pgdn"
	case tcell.KeyHome:
		return "home"
	case tcell.KeyEnd:
		return "end"
	case tcell.KeyF12:
		return "f12"
	}
	if k.code >= tcell.KeyCtrlA && k.code <= tcell.KeyCtrlZ {
		return "ctrl + " + string(rune('a'+int(k.code-tcell.KeyCtrlA)))
	}
	return ""
}

// keymap 集中定义 TUI 中所有按键绑定，包括界面基础按键。
// tcell.KeyRune 等事件类型判断、tview 内置控件行为和合成按键事件不属于绑定定义。
var keymap = struct {
	quit        key
	forceQuit   key
	suspend     key
	amend       key
	copy        key
	palette     key
	console     key
	dialogClose key

	globalPull           key
	globalPush           key
	globalFetch          key
	globalCreateWorktree key
	globalCreateBranch   key
	globalCreateTag      key
	globalStash          key
	globalContinue       key
	globalAbort          key

	reset             key
	rebase            key
	interactiveRebase key
	reword            key
	merge             key
	revert            key
	cherryPick        key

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

	commitCreateBranch key
	commitCreateTag    key
	commitJumpParent   key
	commitJumpChild    key
	commitOnlyMine     key
	commitFilterUser   key
	commitDetail       key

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

	escape  key
	enter   key
	tab     key
	backtab key
	up      key
	down    key
	left    key
	right   key
	pgUp    key
	pgDn    key
	home    key
	end     key
}{
	quit:        runeKey('q'),
	forceQuit:   codeKey(tcell.KeyCtrlC),
	suspend:     codeKey(tcell.KeyCtrlZ),
	amend:       codeKey(tcell.KeyCtrlA),
	copy:        runeKey('y'),
	palette:     runeKey('?'),
	console:     codeKey(tcell.KeyF12),
	dialogClose: runeKey('q'),

	globalPull:           runeKey('p'),
	globalPush:           runeKey('P'),
	globalFetch:          runeKey('f'),
	globalCreateWorktree: runeKey('W'),
	globalCreateBranch:   runeKey('B'),
	globalCreateTag:      runeKey('T'),
	globalStash:          runeKey('S'),
	globalContinue:       runeKey('C'),
	globalAbort:          runeKey('A'),

	reset:             runeKey('R'),
	rebase:            runeKey('r'),
	interactiveRebase: runeKey('i'),
	reword:            runeKey('w'),
	merge:             runeKey('m'),
	revert:            runeKey('v'),
	cherryPick:        runeKey('c'),

	refPrimary:     runeKey(' '),
	refDelete:      runeKey('d'),
	refRename:      runeKey('e'),
	refFastForward: runeKey('F'),
	refInclude:     runeKey('o'),
	refExclude:     runeKey('O'),
	refWorktree:    runeKey('w'),

	worktreeSwitch: runeKey(' '),
	worktreeDelete: runeKey('d'),
	worktreeLock:   runeKey('l'),

	commitCreateBranch: runeKey('b'),
	commitCreateTag:    runeKey('t'),
	commitJumpParent:   runeKey('n'),
	commitJumpChild:    runeKey('N'),
	commitOnlyMine:     runeKey('M'),
	commitFilterUser:   runeKey('U'),
	commitDetail:       runeKey(' '),

	rebasePrev:     runeKey('h'),
	rebaseNext:     runeKey('l'),
	rebaseMoveUp:   runeKey('['),
	rebaseMoveDown: runeKey(']'),

	fileOpen:    runeKey('o'),
	fileHistory: runeKey('h'),

	changeStage:   runeKey(' '),
	changeDiscard: runeKey('d'),

	diffWhitespace:  runeKey('w'),
	diffSideBySide:  runeKey('s'),
	diffContextDown: runeKey('['),
	diffContextUp:   runeKey(']'),
	diffFullContext: runeKey('a'),
	diffChangeNext:  runeKey('n'),
	diffChangePrev:  runeKey('N'),
	diffStage:       runeKey(' '),
	diffDiscard:     runeKey('d'),

	listDown:  runeKey('j'),
	listUp:    runeKey('k'),
	listFirst: runeKey('g'),
	listLast:  runeKey('G'),

	escape:  codeKey(tcell.KeyEscape),
	enter:   codeKey(tcell.KeyEnter),
	tab:     codeKey(tcell.KeyTab),
	backtab: codeKey(tcell.KeyBacktab),
	up:      codeKey(tcell.KeyUp),
	down:    codeKey(tcell.KeyDown),
	left:    codeKey(tcell.KeyLeft),
	right:   codeKey(tcell.KeyRight),
	pgUp:    codeKey(tcell.KeyPgUp),
	pgDn:    codeKey(tcell.KeyPgDn),
	home:    codeKey(tcell.KeyHome),
	end:     codeKey(tcell.KeyEnd),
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
		{keymap.reset.label(), "Reset current branch to selected branch or tag"},
		{keymap.rebase.label(), "Rebase current branch onto selected branch or tag"},
		{keymap.interactiveRebase.label(), "Start interactive rebase from selected branch or tag"},
		{keymap.merge.label(), "Merge selected branch or tag into current branch"},
		{keymap.revert.label(), "Revert selected branch or tag"},
		{keymap.cherryPick.label(), "Cherry-pick selected branch or tag onto current branch"},
		{keymap.copy.label(), "Copy full name of selected branch, tag or stash"},
	}},
	{"Worktrees", []keyBinding{
		{keymap.worktreeSwitch.label(), "Switch to selected worktree"},
		{keymap.worktreeDelete.label(), "Delete selected worktree"},
		{keymap.worktreeLock.label(), "Lock or unlock selected worktree"},
		{keymap.copy.label(), "Copy selected worktree path"},
	}},
	{"All Commits", []keyBinding{
		{keymap.commitCreateBranch.label(), "Create and checkout branch from selected commit"},
		{keymap.commitCreateTag.label(), "Create tag from selected commit"},
		{keymap.commitJumpParent.label(), "Jump to first parent of selected commit"},
		{keymap.commitJumpChild.label(), "Jump to first child of selected commit"},
		{keymap.commitOnlyMine.label(), "Show only my commits"},
		{keymap.commitFilterUser.label(), "Show only commits by user"},
		{keymap.reset.label(), "Reset current branch to selected commit"},
		{keymap.rebase.label(), "Rebase current branch onto selected commit"},
		{keymap.interactiveRebase.label(), "Start interactive rebase from selected commit"},
		{keymap.reword.label(), "Reword selected commit"},
		{keymap.merge.label(), "Merge selected commit into current branch"},
		{keymap.revert.label(), "Revert selected commit"},
		{keymap.cherryPick.label(), "Cherry-pick selected commit onto current branch"},
		{keymap.copy.label(), "Copy selected commit's short hash and subject"},
	}},
	{"Interactive Rebase", []keyBinding{
		{keymap.left.label() + " / " + keymap.rebasePrev.label(), "Previous rebase action"},
		{keymap.right.label() + " / " + keymap.rebaseNext.label(), "Next rebase action"},
		{keymap.rebaseMoveUp.label() + " / " + keymap.rebaseMoveDown.label(), "Move selected commit up or down"},
	}},
	{"Commit Detail", []keyBinding{
		{keymap.commitDetail.label(), "Show or close full detail of selected commit"},
	}},
	{"Commit Files", []keyBinding{
		{keymap.fileOpen.label(), "Open selected file in default app"},
		{keymap.fileHistory.label(), "Show history of selected file"},
		{keymap.copy.label(), "Copy selected file or folder path"},
	}},
	{"Local Changes", []keyBinding{
		{keymap.changeStage.label(), "Stage or unstage selected file or folder"},
		{keymap.changeDiscard.label(), "Discard changes to selected file"},
		{keymap.fileOpen.label(), "Open selected file in default app"},
		{keymap.fileHistory.label(), "Show history of selected file"},
		{keymap.copy.label(), "Copy selected file or folder path"},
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
		{keymap.up.label() + " / " + keymap.down.label() + " or " + keymap.listDown.label() + " / " + keymap.listUp.label(), "Move cursor"},
		{keymap.pgUp.label() + " / " + keymap.pgDn.label(), "Page up or down"},
		{keymap.home.label() + " / " + keymap.end.label() + " or " + keymap.listFirst.label() + " / " + keymap.listLast.label(), "First or last item"},
		{keymap.tab.label() + " / " + keymap.backtab.label(), "Switch focus"},
		{keymap.enter.label(), "Confirm or expand folder"},
		{keymap.escape.label(), "Close popup, leave input or clear filter"},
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
