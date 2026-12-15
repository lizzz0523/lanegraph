package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func findChildByText(parent *tview.TreeNode, text string) *tview.TreeNode {
	for _, child := range parent.GetChildren() {
		if child.GetText() == text {
			return child
		}
	}
	return nil
}

func TestRefTargetAndWorktreeFromNode(t *testing.T) {
	if _, ok := refTargetFromNode(nil); ok {
		t.Error("nil node produced a ref target")
	}
	folderNode := tview.NewTreeNode("").SetReference(folder{key: "local/feat", name: "feat"})
	if _, ok := refTargetFromNode(folderNode); ok {
		t.Error("folder node produced a ref target")
	}
	headerNode := tview.NewTreeNode("Local")
	if _, ok := refTargetFromNode(headerNode); ok {
		t.Error("group header node produced a ref target")
	}

	branch := core.Branch{Name: "feat", Hash: "abc"}
	target, ok := refTargetFromNode(tview.NewTreeNode("").SetReference(branch))
	if !ok || target.branch == nil || *target.branch != branch || target.name() != "feat" || target.hash() != "abc" {
		t.Errorf("branch ref target = (%+v, %v), want %+v", target, ok, branch)
	}
	tag := core.Tag{Name: "v1", Hash: "def"}
	target, ok = refTargetFromNode(tview.NewTreeNode("").SetReference(tag))
	if !ok || target.tag == nil || *target.tag != tag || target.name() != "v1" || target.hash() != "def" {
		t.Errorf("tag ref target = (%+v, %v), want %+v", target, ok, tag)
	}
	stash := core.Stash{Name: "stash@{0}", Hash: "ghi", Subject: "wip"}
	target, ok = refTargetFromNode(tview.NewTreeNode("").SetReference(stash))
	if !ok || target.stash == nil || target.stash.Name != stash.Name || target.stash.Subject != stash.Subject ||
		target.name() != "stash@{0}" || target.hash() != "ghi" {
		t.Errorf("stash ref target = (%+v, %v), want %+v", target, ok, stash)
	}

	if _, ok := worktreeFromNode(nil); ok {
		t.Error("nil node produced a worktree")
	}
	rootNode := tview.NewTreeNode("")
	if _, ok := worktreeFromNode(rootNode); ok {
		t.Error("root node produced a worktree")
	}
	if _, ok := worktreeFromNode(folderNode); ok {
		t.Error("folder node produced a worktree")
	}
	worktree := core.Worktree{Path: "/tmp/wt"}
	got, ok := worktreeFromNode(tview.NewTreeNode("").SetReference(worktree))
	if !ok || got != worktree {
		t.Errorf("worktreeFromNode = (%+v, %v), want %+v", got, ok, worktree)
	}
}

func findFolderByKey(root *tview.TreeNode, key string) *tview.TreeNode {
	var found *tview.TreeNode
	root.Walk(func(node, _ *tview.TreeNode) bool {
		if found != nil {
			return false
		}
		if f, ok := node.GetReference().(folder); ok && f.key == key {
			found = node
		}
		return true
	})
	return found
}

func collectRefNames(root *tview.TreeNode) []string {
	var names []string
	root.Walk(func(node, _ *tview.TreeNode) bool {
		if name := refName(node); name != "" {
			names = append(names, name)
		}
		return true
	})
	return names
}

func TestBranchHeadAndRefLabels(t *testing.T) {
	head := core.Branch{Name: "main"}
	other := core.Branch{Name: "feat/x[1]"}
	remoteMain := core.Branch{Name: "origin/main", Remote: true, RemoteName: "origin"}

	// isBranchHead 仅匹配非远端且非空 headBranch 的分支。
	if !isBranchHead(head, "main") {
		t.Error("isBranchHead(main, main) = false, want true")
	}
	if isBranchHead(head, "") {
		t.Error("detached HEAD should not match any branch")
	}
	if isBranchHead(core.Branch{Name: "main", Remote: true}, "main") {
		t.Error("remote branch should never be HEAD")
	}

	// 远端无过滤时无前缀，本地与 HEAD 前缀不同，同步动画只作用于 spinRef。
	if got := branchPrefix(remoteMain, core.RefSelectNone, "main", "", ""); got != "" {
		t.Errorf("unfiltered remote branchPrefix = %q, want empty", got)
	}
	headPrefix := branchPrefix(head, core.RefSelectNone, "main", "", "")
	localPrefix := branchPrefix(other, core.RefSelectNone, "main", "", "")
	if headPrefix == "" || localPrefix == "" || headPrefix == localPrefix {
		t.Errorf("headPrefix=%q localPrefix=%q should be non-empty and distinct", headPrefix, localPrefix)
	}

	spinHead := branchPrefix(head, core.RefSelectNone, "main", "main", "⠋")
	spinOther := branchPrefix(other, core.RefSelectNone, "main", "main", "⠋")
	if !strings.Contains(spinHead, "⠋") || strings.Contains(spinOther, "⠋") {
		t.Errorf("spinner leaked or missing: spinHead=%q spinOther=%q", spinHead, spinOther)
	}

	// include / exclude 过滤标记互不相同且非空。
	inc := branchPrefix(remoteMain, core.RefSelectInclude, "main", "", "")
	exc := branchPrefix(remoteMain, core.RefSelectExclude, "main", "", "")
	if inc == "" || exc == "" || inc == exc {
		t.Errorf("filter prefixes should be non-empty and distinct: inc=%q exc=%q", inc, exc)
	}

	// refLabel 取末段，各标签方法转义方括号。
	if got := refLabel("feat/sub/topic"); got != "topic" {
		t.Errorf("refLabel = %q, want topic", got)
	}
	if got := refLabel("main"); got != "main" {
		t.Errorf("refLabel flat = %q, want main", got)
	}
	if got := branchLabel(other, core.RefSelectNone, "main", "", ""); !strings.Contains(got, tview.Escape("x[1]")) {
		t.Errorf("branchLabel did not escape brackets or strip prefix: %q", got)
	}
	if got := tagLabel(core.Tag{Name: "rel/v1[rc]"}); got != tview.Escape("v1[rc]") {
		t.Errorf("tagLabel = %q", got)
	}
	if got := stashLabel(core.Stash{Subject: "WIP [debug]"}); got != tview.Escape("WIP [debug]") {
		t.Errorf("stashLabel = %q", got)
	}
}

func TestBuildPrefixTree(t *testing.T) {
	leaves := []refLeaf{
		{group: "local", name: "main", label: "main", reference: core.Branch{Name: "main"}},
		{group: "local", name: "feat/ui/dialog", label: "dialog", reference: core.Branch{Name: "feat/ui/dialog"}},
		{group: "local", name: "feat/api", label: "api", reference: core.Branch{Name: "feat/api"}},
	}

	root := buildPrefixTree(leaves, tcell.StyleDefault)

	// 目录应排在同级叶子之前：feat 在 main 之前；feat 内部 ui 子目录在 api 之前。
	children := root.GetChildren()
	if len(children) != 2 {
		t.Fatalf("root children = %d, want 2", len(children))
	}
	featFolder, ok := children[0].GetReference().(folder)
	if !ok || featFolder.key != "local/feat" || featFolder.name != "feat" {
		t.Fatalf("first child = %+v, want folder local/feat", children[0].GetReference())
	}
	if br, ok := children[1].GetReference().(core.Branch); !ok || br.Name != "main" {
		t.Errorf("second child = %+v, want Branch main", children[1].GetReference())
	}

	uiNode := findFolderByKey(root, "local/feat/ui")
	if uiNode == nil || len(uiNode.GetChildren()) != 1 {
		t.Fatalf("nested ui folder = %v, want 1 child", uiNode)
	}
	if br, ok := children[0].GetChildren()[1].GetReference().(core.Branch); !ok || br.Name != "feat/api" {
		t.Errorf("expected feat/api after ui subfolder, got %+v", children[0].GetChildren()[1].GetReference())
	}
}

func TestBuildRefTreeStructureAndExpand(t *testing.T) {
	branches := []core.Branch{
		{Name: "main", Hash: "h1"},
		{Name: "feat/a", Hash: "h2"},
		{Name: "origin/dev", Hash: "h3", Remote: true, RemoteName: "origin"},
		{Name: "upstream/release/v1", Hash: "h4", Remote: true, RemoteName: "upstream"},
		{Name: "orphan-remote", Hash: "h5", Remote: true},
	}
	tags := []core.Tag{
		{Name: "v1.0", Hash: "t1"},
		{Name: "rel/v2", Hash: "t2"},
	}
	stashes := []core.Stash{
		{Name: "stash@{0}", Hash: "s0", Subject: "z-latest"},
		{Name: "stash@{1}", Hash: "s1", Subject: "a-older"},
	}

	root := buildRefTree(branches, tags, stashes, nil, "", "main", "", "", nil, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)

	// 顶层依次存在 Local / Remote / Others。
	local := findChildByText(root, "Local")
	remote := findChildByText(root, "Remote")
	others := findChildByText(root, "Others")
	if local == nil || remote == nil || others == nil {
		t.Fatalf("missing top-level groups: local=%v remote=%v others=%v", local, remote, others)
	}

	// remote 下按分支首次出现顺序建目录，orphan-remote 直接挂在 Remote 下；默认均折叠。
	originFolder := findFolderByKey(remote, "remote/origin")
	upstreamFolder := findFolderByKey(remote, "remote/upstream")
	if originFolder == nil || upstreamFolder == nil {
		t.Fatalf("missing remote folders: origin=%v upstream=%v", originFolder, upstreamFolder)
	}
	if originFolder.IsExpanded() || upstreamFolder.IsExpanded() {
		t.Error("remote folders should default to collapsed when filter is empty")
	}
	if findRefNode(remote, "orphan-remote") == nil {
		t.Error("remote branch without RemoteName missing under Remote")
	}

	// tags / stashes 默认折叠，且 stash 保持 git stash list 顺序（不按 subject 字母重排）。
	tagsFolder := findFolderByKey(others, "refs/tags")
	stashesFolder := findFolderByKey(others, "refs/stashes")
	if tagsFolder == nil || stashesFolder == nil || tagsFolder.IsExpanded() || stashesFolder.IsExpanded() {
		t.Fatalf("tags/stashes defaults invalid: tags=%v stashes=%v", tagsFolder, stashesFolder)
	}
	if got := collectRefNames(stashesFolder); !slices.Equal(got, []string{"stash@{0}", "stash@{1}"}) {
		t.Errorf("stash order = %v, want [stash@{0} stash@{1}]", got)
	}

	// 空分组应自动省略。
	onlyLocal := buildRefTree([]core.Branch{{Name: "main"}}, nil, nil, nil, "", "main", "", "", nil, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)
	if findChildByText(onlyLocal, "Remote") != nil || findChildByText(onlyLocal, "Others") != nil {
		t.Error("empty Remote/Others groups should be omitted")
	}

	// 传入 folderExpanded 记忆后，应恢复用户手动切换过的目录状态。
	expanded := map[string]bool{
		"local/feat":    false,
		"remote/origin": true,
		"refs/tags":     true,
	}
	restored := buildRefTree(branches, tags, stashes, nil, "", "main", "", "", expanded, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)
	if n := findFolderByKey(restored, "local/feat"); n == nil || n.IsExpanded() {
		t.Errorf("local/feat should be restored collapsed, got %v", n)
	}
	if n := findFolderByKey(restored, "remote/origin"); n == nil || !n.IsExpanded() {
		t.Errorf("remote/origin should be restored expanded, got %v", n)
	}
	if n := findFolderByKey(restored, "refs/tags"); n == nil || !n.IsExpanded() {
		t.Errorf("refs/tags should be restored expanded, got %v", n)
	}
}

func TestBuildRefTreeFilter(t *testing.T) {
	branches := []core.Branch{
		{Name: "main", Hash: "h1"},
		{Name: "origin/Feature-X", Hash: "h2", Remote: true, RemoteName: "origin"},
	}
	tags := []core.Tag{
		{Name: "v1.0-alpha", Hash: "t1"},
	}
	stashes := []core.Stash{
		{Name: "stash@{0}", Hash: "s0", Subject: "Fix Alpha Bug"},
	}
	// 即使记忆里全部折叠，过滤激活时也应临时展开匹配项所在目录，且不改原 map。
	collapsed := map[string]bool{
		"remote/origin": false,
		"refs/tags":     false,
		"refs/stashes":  false,
	}

	// 1. 按 remote 前缀过滤：应命中 origin/Feature-X，并省略无匹配的 Local/Others。
	byRemote := buildRefTree(branches, tags, stashes, nil, "origin/", "main", "", "", collapsed, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)
	if got := collectRefNames(byRemote); !slices.Equal(got, []string{"origin/Feature-X"}) {
		t.Errorf("filter 'origin/' = %v, want [origin/Feature-X]", got)
	}
	if findChildByText(byRemote, "Local") != nil || findChildByText(byRemote, "Others") != nil {
		t.Error("unmatched Local/Others groups should be omitted")
	}
	if n := findFolderByKey(byRemote, "remote/origin"); n == nil || !n.IsExpanded() {
		t.Error("matched remote folder should temporarily expand under filter")
	}

	// 2. 大小写不敏感匹配 tag 名与 stash subject，同时自动展开 tags 与 stashes。
	byAlpha := buildRefTree(branches, tags, stashes, nil, "alpha", "main", "", "", collapsed, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)
	if got := collectRefNames(byAlpha); !slices.Equal(got, []string{"v1.0-alpha", "stash@{0}"}) {
		t.Errorf("filter 'alpha' = %v, want [v1.0-alpha stash@{0}]", got)
	}
	if n := findFolderByKey(byAlpha, "refs/tags"); n == nil || !n.IsExpanded() {
		t.Error("matched tags folder should temporarily expand under filter")
	}
	if n := findFolderByKey(byAlpha, "refs/stashes"); n == nil || !n.IsExpanded() {
		t.Error("matched stashes folder should temporarily expand under filter")
	}
	if len(collapsed) != 3 || collapsed["remote/origin"] || collapsed["refs/tags"] || collapsed["refs/stashes"] {
		t.Errorf("buildRefTree mutated collapsed map: %+v", collapsed)
	}
}

func TestRefNodeLookup(t *testing.T) {
	branches := []core.Branch{
		{Name: "feat/a", Hash: "ha"},
		{Name: "origin/dev", Hash: "hd", Remote: true, RemoteName: "origin"},
	}
	tags := []core.Tag{{Name: "v1.0", Hash: "ht"}}
	stashes := []core.Stash{{Name: "stash@{0}", Hash: "hs", Subject: "wip"}}

	root := buildRefTree(branches, tags, stashes, nil, "", "", "", "", nil, tcell.StyleDefault, tcell.StyleDefault, tcell.StyleDefault)

	// 分组标题与目录节点的 refName / refHash 必须返回空串。
	localHeader := findChildByText(root, "Local")
	featDir := findFolderByKey(root, "local/feat")
	if refName(localHeader) != "" || refHash(localHeader) != "" || refName(featDir) != "" || refHash(featDir) != "" {
		t.Error("header/folder nodes should return empty refName and refHash")
	}

	// firstRefNode 应跳过分组标题和目录，返回第一个叶子且不被后续遍历覆盖。
	if first := firstRefNode(root); first == nil || refName(first) != "feat/a" {
		t.Errorf("firstRefNode = %q, want feat/a", refName(first))
	}
	if empty := firstRefNode(tview.NewTreeNode("")); empty != nil {
		t.Errorf("firstRefNode on empty tree = %v, want nil", empty)
	}

	// findRefNode 支持本地分支、远端分支、tag 和 stash，空树/空名/不存在返回 nil。
	for _, want := range []struct {
		name string
		hash string
	}{
		{"feat/a", "ha"},
		{"origin/dev", "hd"},
		{"v1.0", "ht"},
		{"stash@{0}", "hs"},
	} {
		n := findRefNode(root, want.name)
		if n == nil || refHash(n) != want.hash {
			t.Errorf("findRefNode(%q) = (%v, hash=%q), want hash %q", want.name, n, refHash(n), want.hash)
		}
	}
	if findRefNode(nil, "feat/a") != nil || findRefNode(root, "") != nil || findRefNode(root, "missing") != nil {
		t.Error("findRefNode should return nil for nil root, empty name, or missing ref")
	}
}

func TestSameStashes(t *testing.T) {
	stashes := []core.Stash{
		{Name: "stash@{0}", Hash: "s0", Parents: []string{"base0", "index0", "untracked0"}, Author: "Alice", Subject: "wip 0"},
		{Name: "stash@{1}", Hash: "s1", Parents: nil, Author: "Bob", Subject: "wip 1"},
	}

	if !sameStashes(stashes, slices.Clone(stashes)) {
		t.Error("sameStashes returned false for identical slices")
	}
	reordered := []core.Stash{stashes[1], stashes[0]}
	if sameStashes(stashes, reordered) {
		t.Error("sameStashes should detect order changes")
	}
	edited := slices.Clone(stashes)
	edited[0].Subject = "changed"
	if sameStashes(stashes, edited) {
		t.Error("sameStashes should detect subject changes")
	}
}

func TestWorktreeTreeAndLookup(t *testing.T) {
	empty := buildWorktreeTree(nil, tcell.StyleDefault)
	if len(empty.GetChildren()) != 0 {
		t.Errorf("empty worktree tree children = %d, want 0", len(empty.GetChildren()))
	}

	worktrees := []core.Worktree{
		{Path: "/tmp/repo-main", Current: true},
		{Path: "/tmp/wt-[hotfix]", Locked: true},
		{Path: "/tmp/wt-feature"},
	}
	root := buildWorktreeTree(worktrees, tcell.StyleDefault)

	// 第一条作为主节点挂在 root 下，其余按输入顺序挂在主节点下。
	if len(root.GetChildren()) != 1 {
		t.Fatalf("root children = %d, want 1 main worktree", len(root.GetChildren()))
	}
	mainNode := root.GetChildren()[0]
	linked := mainNode.GetChildren()
	if len(linked) != 2 {
		t.Fatalf("linked worktrees = %d, want 2", len(linked))
	}
	if !strings.Contains(mainNode.GetText(), "repo-main") {
		t.Errorf("main worktree label = %q, want repo-main", mainNode.GetText())
	}
	if !strings.Contains(linked[0].GetText(), tview.Escape("wt-[hotfix]")) {
		t.Errorf("locked worktree label did not escape base name: %q", linked[0].GetText())
	}
	if worktreePrefix(worktrees[1]) == worktreePrefix(worktrees[2]) {
		t.Error("locked and unlocked worktree prefixes should differ")
	}
	if worktreePrefix(worktrees[0]) == worktreePrefix(worktrees[2]) {
		t.Error("current and non-current worktree prefixes should differ")
	}

	// 按完整路径查找主工作区和 linked worktree；空/不存在返回 nil。
	for _, wt := range worktrees {
		found := findWorktreeNode(root, wt.Path)
		if found == nil {
			t.Fatalf("findWorktreeNode(%q) = nil", wt.Path)
		}
		if got, ok := found.GetReference().(core.Worktree); !ok || got.Path != wt.Path {
			t.Errorf("findWorktreeNode(%q) ref = %+v", wt.Path, found.GetReference())
		}
	}
	if findWorktreeNode(root, "") != nil || findWorktreeNode(root, "/tmp/missing") != nil {
		t.Error("findWorktreeNode should return nil for empty or missing path")
	}
}
