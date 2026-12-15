package tui

import (
	"path/filepath"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: refs (branch, tag and stash)

// isBranchHead 表示 b 是否是 HEAD 指向的本地分支；headBranch 在 detached HEAD 时为空。
func isBranchHead(b core.Branch, headBranch string) bool {
	return headBranch != "" && !b.Remote && b.Name == headBranch
}

// branchPrefix 返回分支前面的标记和分隔空格，包含提交过滤的圆点；
// 远端分支没有 HEAD/本地分支标记。spinRef 是当前播放同步动画的分支名。
func branchPrefix(b core.Branch, mode core.RefSelectMode, headBranch, spinRef, spinFrame string) string {
	spinning := b.Name == spinRef && spinFrame != ""
	var prefix string
	switch {
	case isBranchHead(b, headBranch):
		// HEAD 指向的本地分支前面加绿色对勾；同步操作期间换成点阵动画。
		mark := "✓"
		if spinning {
			mark = spinFrame
		}
		prefix = colorSuccess.markup(mark, true) + " "
	case !b.Remote:
		// 其余本地分支用分支符号占位对齐；同步操作期间换成绿色点阵动画。
		if spinning {
			prefix = colorSuccess.markup(spinFrame, true) + " "
		} else {
			prefix = colorMuted.markup("↘") + " "
		}
	}
	switch mode {
	case core.RefSelectInclude:
		prefix += colorAccent.markup("߹", true) + " "
	case core.RefSelectExclude:
		prefix += colorMuted.markup("߹", true) + " "
	}
	return prefix
}

// branchLabel 返回分支在列表中的显示文本；spinFrame 非空时用动画帧代替 spinRef 分支的标记。
func branchLabel(b core.Branch, mode core.RefSelectMode, headBranch, spinRef, spinFrame string) string {
	name := tview.Escape(refLabel(b.LocalName()))
	if isBranchHead(b, headBranch) {
		name = colorText.markup(name, true)
	}
	// remote 目录和分支前缀目录已经体现了路径，分支节点只显示最后一段。
	return branchPrefix(b, mode, headBranch, spinRef, spinFrame) + name
}

// tagLabel 返回标签在列表中的显示文本。
func tagLabel(tag core.Tag) string {
	return tview.Escape(refLabel(tag.Name))
}

// stashLabel 返回 stash 在列表中的显示文本，只显示说明信息。
func stashLabel(stash core.Stash) string {
	return tview.Escape(stash.Subject)
}

// refLabel 返回引用在树中显示的最后一段名字。
func refLabel(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

// refLeaf 是 buildPrefixTree 的输入，统一分支和标签。
// group 是目录 key 的前缀；name 是完整引用名；label 是叶子显示文本；
// reference 是叶子的 reference（core.Branch 或 core.Tag）。
type refLeaf struct {
	group     string
	name      string
	label     string
	reference any
}

// buildPrefixTree 根据引用列表构建前缀目录树。
func buildPrefixTree(refs []refLeaf, selectedStyle tcell.Style) *tview.TreeNode {
	rootNode := tview.NewTreeNode("")

	folders := map[string]*tview.TreeNode{"": rootNode}
	for _, ref := range refs {
		parts := strings.Split(ref.name, "/")
		parent := rootNode
		prefix := ""

		for _, name := range parts[:len(parts)-1] {
			if prefix == "" {
				prefix = name
			} else {
				prefix += "/" + name
			}
			key := ref.group + "/" + prefix

			folderNode, ok := folders[key]
			if !ok {
				folder := folder{key: key, name: name}
				folderNode = tview.NewTreeNode(folderLabel(folder, true)).
					SetReference(folder).
					SetExpanded(true).
					SetSelectedTextStyle(selectedStyle)
				parent.AddChild(folderNode)

				folders[key] = folderNode
			}
			parent = folderNode
		}

		refNode := tview.NewTreeNode(ref.label).
			SetReference(ref.reference).
			SetSelectedTextStyle(selectedStyle)
		parent.AddChild(refNode)
	}

	sortFoldersFirst(rootNode)

	return rootNode
}

// buildRefTree 根据分支、标签和 stash 列表构建引用树。
// selection 记录各分支参与提交过滤的方式，用来画名字前的圆点；
// spinRef 是当前播放同步动画的分支，spinFrame 是动画帧；
// 过滤激活时临时展开所有目录，让匹配的引用可见；
// folderExpanded 记录用户手动切换过的目录，remote、tags 和 stashes 目录默认折叠。
func buildRefTree(branches []core.Branch, tags []core.Tag, stashes []core.Stash, selection map[string]core.RefSelectMode, filter, headBranch, spinRef, spinFrame string, folderExpanded map[string]bool, headerStyle, headerSelectedStyle, selectedStyle tcell.Style) *tview.TreeNode {
	rootNode := tview.NewTreeNode("")

	// 隐藏 root，用 Local / Remote / Others 作为分组标题。
	localNode := tview.NewTreeNode("Local").
		SetTextStyle(headerStyle).
		SetSelectedTextStyle(headerSelectedStyle)
	remoteNode := tview.NewTreeNode("Remote").
		SetTextStyle(headerStyle).
		SetSelectedTextStyle(headerSelectedStyle)
	othersNode := tview.NewTreeNode("Others").
		SetTextStyle(headerStyle).
		SetSelectedTextStyle(headerSelectedStyle)

	// remote 名作为 Remote 下的目录节点，按分支原有顺序首次出现时创建。
	remoteFolders := make(map[string]*tview.TreeNode)
	var remoteNames []string
	remoteRefs := make(map[string][]refLeaf)
	var localRefs []refLeaf

	for _, branch := range branches {
		// 本地和远端分支都按完整分支名做大小写不敏感的 contains 过滤；
		// 远端分支的完整名带 remote 前缀（如 origin/foo）。
		if filter != "" && !strings.Contains(strings.ToLower(branch.Name), filter) {
			continue
		}

		ref := refLeaf{
			group:     "local",
			name:      branch.Name,
			label:     branchLabel(branch, selection[branch.Name], headBranch, spinRef, spinFrame),
			reference: branch,
		}
		if !branch.Remote {
			localRefs = append(localRefs, ref)
			continue
		}

		// remote 目录已经体现了 remote 名，引用按去掉前缀后的名字建树。
		ref.name = branch.LocalName()
		ref.group = "remote"
		if branch.RemoteName != "" {
			ref.group = "remote/" + branch.RemoteName
			if _, ok := remoteFolders[branch.RemoteName]; !ok {
				folder := folder{key: "remote/" + branch.RemoteName, name: branch.RemoteName}
				folderNode := tview.NewTreeNode(folderLabel(folder, filter != "")).
					SetReference(folder).
					SetExpanded(filter != "").
					SetSelectedTextStyle(selectedStyle)
				remoteNode.AddChild(folderNode)
				remoteFolders[branch.RemoteName] = folderNode
				remoteNames = append(remoteNames, branch.RemoteName)
			}
		}
		remoteRefs[branch.RemoteName] = append(remoteRefs[branch.RemoteName], ref)
	}

	for _, child := range buildPrefixTree(localRefs, selectedStyle).GetChildren() {
		localNode.AddChild(child)
	}

	for _, name := range remoteNames {
		for _, child := range buildPrefixTree(remoteRefs[name], selectedStyle).GetChildren() {
			remoteFolders[name].AddChild(child)
		}
	}
	// RemoteName 缺失时直接挂在 Remote 下。
	if refs := remoteRefs[""]; len(refs) > 0 {
		for _, child := range buildPrefixTree(refs, selectedStyle).GetChildren() {
			remoteNode.AddChild(child)
		}
	}

	// 标签放在 Others 下的 tags 目录中，默认折叠。
	tagsFolder := folder{key: "refs/tags", name: "tags"}
	tagNode := tview.NewTreeNode(folderLabel(tagsFolder, filter != "")).
		SetReference(tagsFolder).
		SetExpanded(filter != "").
		SetSelectedTextStyle(selectedStyle)

	var tagRefs []refLeaf
	for _, tag := range tags {
		if filter != "" && !strings.Contains(strings.ToLower(tag.Name), filter) {
			continue
		}

		tagRefs = append(tagRefs, refLeaf{
			group:     "refs/tags",
			name:      tag.Name,
			label:     tagLabel(tag),
			reference: tag,
		})
	}
	for _, child := range buildPrefixTree(tagRefs, selectedStyle).GetChildren() {
		tagNode.AddChild(child)
	}

	if len(tagNode.GetChildren()) != 0 {
		othersNode.AddChild(tagNode)
	}

	// stash 放在 tags 下方的 stashes 目录中，同样默认折叠；
	// 按 git stash list 的顺序展示，不参与前缀目录的字母排序。
	stashesFolder := folder{key: "refs/stashes", name: "stashes"}
	stashNode := tview.NewTreeNode(folderLabel(stashesFolder, filter != "")).
		SetReference(stashesFolder).
		SetExpanded(filter != "").
		SetSelectedTextStyle(selectedStyle)

	for _, stash := range stashes {
		if filter != "" && !strings.Contains(strings.ToLower(stash.Subject), filter) {
			continue
		}

		stashNode.AddChild(tview.NewTreeNode(stashLabel(stash)).
			SetReference(stash).
			SetSelectedTextStyle(selectedStyle))
	}

	if len(stashNode.GetChildren()) != 0 {
		othersNode.AddChild(stashNode)
	}

	for _, node := range []*tview.TreeNode{localNode, remoteNode, othersNode} {
		if len(node.GetChildren()) != 0 {
			rootNode.AddChild(node)
		}
	}

	// 目录先按默认状态展开/折叠，再恢复用户手动切换过的状态。
	if filter == "" {
		rootNode.Walk(func(node, _ *tview.TreeNode) bool {
			folder, ok := node.GetReference().(folder)
			if !ok {
				return true
			}
			if expanded, ok := folderExpanded[folder.key]; ok {
				setFolderExpanded(node, expanded)
			}
			return true
		})
	}

	return rootNode
}

// refTarget 表示引用树中的一条分支、标签或 stash，作为引用动作的统一目标。
type refTarget struct {
	branch *core.Branch
	tag    *core.Tag
	stash  *core.Stash
}

// branchTarget 返回指向分支的引用目标。
func branchTarget(branch core.Branch) refTarget {
	return refTarget{branch: &branch}
}

// tagTarget 返回指向标签的引用目标。
func tagTarget(tag core.Tag) refTarget {
	return refTarget{tag: &tag}
}

// stashTarget 返回指向 stash 的引用目标。
func stashTarget(stash core.Stash) refTarget {
	return refTarget{stash: &stash}
}

// refTargetFromNode 从树节点取引用目标；节点为空、目录或分组标题返回 false。
func refTargetFromNode(node *tview.TreeNode) (refTarget, bool) {
	if node == nil {
		return refTarget{}, false
	}
	switch ref := node.GetReference().(type) {
	case core.Branch:
		return branchTarget(ref), true
	case core.Tag:
		return tagTarget(ref), true
	case core.Stash:
		return stashTarget(ref), true
	}
	return refTarget{}, false
}

// name 返回引用目标对应的引用名；无效目标返回空。
func (r refTarget) name() string {
	switch {
	case r.branch != nil:
		return r.branch.Name
	case r.tag != nil:
		return r.tag.Name
	case r.stash != nil:
		return r.stash.Name
	}
	return ""
}

// hash 返回引用目标对应的提交 hash；无效目标返回空。
func (r refTarget) hash() string {
	switch {
	case r.branch != nil:
		return r.branch.Hash
	case r.tag != nil:
		return r.tag.Hash
	case r.stash != nil:
		return r.stash.Hash
	}
	return ""
}

// refName 返回节点对应引用的名字（本地/远端分支名、标签名或 stash 名）；
// 分组标题和目录返回空。
func refName(node *tview.TreeNode) string {
	target, _ := refTargetFromNode(node)
	return target.name()
}

// refHash 返回节点对应提交的 hash；分组标题和目录返回空。
func refHash(node *tview.TreeNode) string {
	target, _ := refTargetFromNode(node)
	return target.hash()
}

// firstRefNode 返回树中第一个引用节点，跳过分组标题和目录。
func firstRefNode(root *tview.TreeNode) *tview.TreeNode {
	var first *tview.TreeNode
	root.Walk(func(node, _ *tview.TreeNode) bool {
		// Walk 的返回 false 只跳过子节点，不会终止遍历，所以命中后不要再覆盖。
		if first != nil {
			return false
		}
		if refName(node) != "" {
			first = node
		}
		return true
	})
	return first
}

// findRefNode 返回名字对应的引用节点，本地/远端分支和标签都会匹配；
// 名字为空或不存在时返回 nil。
func findRefNode(root *tview.TreeNode, name string) *tview.TreeNode {
	if root == nil || name == "" {
		return nil
	}
	var found *tview.TreeNode
	root.Walk(func(node, _ *tview.TreeNode) bool {
		if found != nil {
			return false
		}
		if refName(node) == name {
			found = node
		}
		return true
	})
	return found
}

// sameStashes 判断两个 stash 列表是否相同；顺序变化也算变化，因为列表里的行顺序依赖它。
func sameStashes(a, b []core.Stash) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Hash != b[i].Hash || a[i].Subject != b[i].Subject {
			return false
		}
	}
	return true
}

// MARK: worktree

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

// worktreeFromNode 从树节点取 worktree；节点为空或不是 worktree 返回 false。
func worktreeFromNode(node *tview.TreeNode) (core.Worktree, bool) {
	if node == nil {
		return core.Worktree{}, false
	}
	worktree, ok := node.GetReference().(core.Worktree)
	return worktree, ok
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
		if worktree, ok := worktreeFromNode(node); ok && worktree.Path == path {
			found = node
		}
		return true
	})
	return found
}
