package tui

import (
	"path/filepath"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// worktreeLabel 返回 worktree 的显示文本：当前工作区用绿色对勾，其他用灰色箭头。
func worktreeLabel(worktree core.Worktree) string {
	name := tview.Escape(filepath.Base(worktree.Path))
	if worktree.Current {
		return colorSuccess.markup("✓", true) + " " + colorText.markup(name, true)
	}
	return colorMuted.markup("⇄") + " " + name
}

// buildWorktreeTree 按 git worktree list 的顺序建树：
// 第一条是主工作区，作为父节点；其余 linked worktree 是它的子节点。
func buildWorktreeTree(worktrees []core.Worktree, selectedStyle tcell.Style) *tview.TreeNode {
	root := tview.NewTreeNode("")
	if len(worktrees) == 0 {
		return root
	}

	main := tview.NewTreeNode(worktreeLabel(worktrees[0])).
		SetReference(worktrees[0]).
		SetSelectedTextStyle(selectedStyle)
	root.AddChild(main)

	for _, worktree := range worktrees[1:] {
		main.AddChild(tview.NewTreeNode(worktreeLabel(worktree)).
			SetReference(worktree).
			SetSelectedTextStyle(selectedStyle))
	}
	return root
}
