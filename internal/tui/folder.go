package tui

import (
	"sort"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// folder 是树中的可折叠目录节点；key 是目录标识，name 是显示名。
type folder struct {
	key  string
	name string
}

// folderLabel 返回目录节点的显示文本。
func folderLabel(folder folder, expanded bool) string {
	if expanded {
		return "▼ " + tview.Escape(folder.name)
	}
	return "▶ " + tview.Escape(folder.name)
}

// folderPath 把目录层级拼成完整路径。
// compactFolders 合并后的目录节点 name 已经是 a/b/c，未合并时只是单段名，两种都能拼对。
func folderPath(path []*tview.TreeNode) string {
	parts := make([]string, 0, len(path))
	for _, node := range path {
		if folder, ok := node.GetReference().(folder); ok {
			parts = append(parts, folder.name)
		}
	}
	return strings.Join(parts, "/")
}

// compactFolders 把只有一个子目录的连续目录链合并成一个节点，
// 例如 a > b > c 显示为 a/b/c，类似 IDE 的紧凑中间目录。
func compactFolders(node *tview.TreeNode) {
	for _, child := range node.GetChildren() {
		current, ok := child.GetReference().(folder)
		if !ok {
			continue
		}

		for {
			children := child.GetChildren()
			if len(children) != 1 {
				break
			}
			sub, ok := children[0].GetReference().(folder)
			if !ok {
				break
			}

			current = folder{
				key:  current.key + "/" + sub.key,
				name: current.name + "/" + sub.name,
			}
			child.SetReference(current).
				SetText(folderLabel(current, child.IsExpanded())).
				SetChildren(children[0].GetChildren())
		}

		compactFolders(child)
	}
}

// sortFoldersFirst 使用稳定排序：目录在前，同层再忽略大小写按名字字母排序；
// 忽略大小写后同名时保持原有相对顺序。
func sortFoldersFirst(node *tview.TreeNode) {
	children := node.GetChildren()
	// 文件和引用只按树中显示的最后一段名字排序，并统一转成小写忽略大小写。
	name := func(node *tview.TreeNode) string {
		var name string
		switch value := node.GetReference().(type) {
		case folder:
			return strings.ToLower(value.name)
		case core.FileChange:
			name = value.Path
		case core.Branch:
			name = value.LocalName()
		case core.Tag:
			name = value.Name
		default:
			return ""
		}
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		return strings.ToLower(name)
	}
	sort.SliceStable(children, func(i, j int) bool {
		iFolder := len(children[i].GetChildren()) > 0
		jFolder := len(children[j].GetChildren()) > 0
		if iFolder != jFolder {
			return iFolder
		}
		return name(children[i]) < name(children[j])
	})
	node.SetChildren(children)

	for _, child := range children {
		sortFoldersFirst(child)
	}
}

// setFolderExpanded 同步目录节点的展开状态和箭头图标。
func setFolderExpanded(node *tview.TreeNode, expanded bool) {
	node.SetExpanded(expanded)
	if folder, ok := node.GetReference().(folder); ok {
		node.SetText(folderLabel(folder, expanded))
	}
}
