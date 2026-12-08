package tui

import (
	"path/filepath"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// worktreePrefix 返回 worktree 名字前固定不动的图标 markup：当前工作区用绿色对勾，
// 其他用灰色箭头；锁定的工作区在名字前加红色感叹号。
func worktreePrefix(worktree core.Worktree) string {
	prefix := ""
	if worktree.Locked {
		prefix = colorDanger.markup("!", true) + " "
	}
	if worktree.Current {
		return colorSuccess.markup("✓", true) + " " + prefix
	}
	return colorMuted.markup("⇄") + " " + prefix
}

// worktreeLabel 返回 worktree 的显示文本。
func worktreeLabel(worktree core.Worktree) string {
	name := tview.Escape(filepath.Base(worktree.Path))
	if worktree.Current {
		name = colorText.markup(name, true)
	}
	return worktreePrefix(worktree) + name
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

// findWorktreeNode 按路径查找 worktree 节点；路径为空或不存在时返回 nil。
func findWorktreeNode(root *tview.TreeNode, path string) *tview.TreeNode {
	if path == "" {
		return nil
	}

	var found *tview.TreeNode
	root.Walk(func(node, _ *tview.TreeNode) bool {
		// Walk 的返回 false 只跳过子节点，不会终止遍历，所以命中后不要再覆盖。
		if found != nil {
			return false
		}
		if worktree, ok := node.GetReference().(core.Worktree); ok && worktree.Path == path {
			found = node
		}
		return true
	})
	return found
}
