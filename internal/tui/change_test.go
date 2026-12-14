package tui

import (
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestChangeLabelsAndFileTree(t *testing.T) {
	if got := changeLabel("R100"); got != "R" {
		t.Errorf("changeLabel('R100') = %q, want R", got)
	}
	if got := changeLabel(""); got != "?" {
		t.Errorf("changeLabel('') = %q, want ?", got)
	}
	if changeColor("M") != colorSecondary || changeColor("?") != colorMuted {
		t.Error("unexpected changeColor mapping")
	}
	if got := fileLabel("dir/[v1].go", "A"); !strings.Contains(got, tview.Escape("dir/[v1].go")) || !strings.Contains(got, "A") {
		t.Errorf("fileLabel = %q", got)
	}

	// buildFileTree 应合并单子目录链（a/b -> a/b）、目录排在文件前，并在 group 非空时加前缀。
	changes := []core.FileChange{
		{Path: "z.go", Status: "M"},
		{Path: "a/b/file.go", Status: "A"},
	}
	root := buildFileTree(changes, "grp", tcell.StyleDefault)
	children := root.GetChildren()
	if len(children) != 2 {
		t.Fatalf("root children = %d, want 2", len(children))
	}
	dir, ok := children[0].GetReference().(folder)
	if !ok || dir.key != "grp/a/b" || dir.name != "a/b" {
		t.Fatalf("first child = %+v, want compacted folder grp/a/b", children[0].GetReference())
	}
	if leaf, ok := children[1].GetReference().(core.FileChange); !ok || leaf.Path != "z.go" {
		t.Errorf("second child = %+v, want z.go", children[1].GetReference())
	}
}

func TestBuildLocalTreeGroupsAndExpand(t *testing.T) {
	changes := []core.FileChange{
		{Path: "pkg/a.go", Scope: core.ScopeUnstaged, Status: "M"},
		{Path: "new.go", Scope: core.ScopeUntracked, Status: "?"},
		{Path: "pkg/b.go", Scope: core.ScopeStaged, Status: "A"},
	}
	// 同名目录 pkg 在未暂存组折叠，不应影响暂存组的同名目录展开状态。
	expanded := map[string]bool{
		"Unstaged Changes/pkg": false,
	}

	root := buildLocalTree(changes, expanded, tcell.StyleDefault, tcell.StyleDefault)
	groups := root.GetChildren()
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if groups[0].GetText() != "Unstaged Changes (2)" || groups[1].GetText() != "Staged Changes (1)" {
		t.Errorf("group titles = (%q, %q)", groups[0].GetText(), groups[1].GetText())
	}
	if unstagedPkg := findFolderByKey(groups[0], "Unstaged Changes/pkg"); unstagedPkg == nil || unstagedPkg.IsExpanded() {
		t.Errorf("unstaged pkg should be collapsed: %v", unstagedPkg)
	}
	if stagedPkg := findFolderByKey(groups[1], "Staged Changes/pkg"); stagedPkg == nil || !stagedPkg.IsExpanded() {
		t.Errorf("staged pkg should stay expanded: %v", stagedPkg)
	}

	// 空切片也必须保留两个不可选中分组标题（计数为 0）。
	empty := buildLocalTree(nil, nil, tcell.StyleDefault, tcell.StyleDefault)
	if len(empty.GetChildren()) != 2 || empty.GetChildren()[0].GetText() != "Unstaged Changes (0)" {
		t.Errorf("empty local tree groups unexpected: %v", empty.GetChildren())
	}
}

func TestLocalTreeLookupAndCounts(t *testing.T) {
	changes := []core.FileChange{
		{Path: "a/b/one.go", Scope: core.ScopeUnstaged, Status: "M"},
		{Path: "a/b/one.go", Scope: core.ScopeStaged, Status: "M"},
		{Path: "u.go", Scope: core.ScopeUntracked, Status: "?"},
	}
	root := buildLocalTree(changes, nil, tcell.StyleDefault, tcell.StyleDefault)

	// firstFileNode 跳过标题和目录返回第一个文件且不被后续节点覆盖。
	first := firstFileNode(root)
	if first == nil {
		t.Fatal("firstFileNode returned nil")
	}
	if c, ok := first.GetReference().(core.FileChange); !ok || c.Path != "a/b/one.go" || c.Scope != core.ScopeUnstaged {
		t.Errorf("firstFileNode = %+v, want Unstaged a/b/one.go", first.GetReference())
	}

	// findLocalNode：先精确匹配 (Path, Scope)，找不到再按 Path 跨组回退。
	stagedOne := findLocalNode(root, core.FileChange{Path: "a/b/one.go", Scope: core.ScopeStaged})
	if stagedOne == nil {
		t.Fatal("findLocalNode exact staged returned nil")
	}
	if ref := stagedOne.GetReference().(core.FileChange); ref.Scope != core.ScopeStaged {
		t.Errorf("findLocalNode matched wrong scope: %+v", ref)
	}
	fallback := findLocalNode(root, core.FileChange{Path: "u.go", Scope: core.ScopeStaged})
	if fallback == nil || fallback.GetReference().(core.FileChange).Path != "u.go" {
		t.Errorf("findLocalNode cross-scope fallback = %v", fallback)
	}
	if findLocalNode(root, core.FileChange{}) != nil || findLocalNode(root, core.FileChange{Path: "missing"}) != nil {
		t.Error("findLocalNode should return nil for empty or missing path")
	}

	// findLocalFolder 支持合并目录路径查找，folderChanges 收集全部叶子。
	dir := findLocalFolder(root, "a/b")
	if dir == nil {
		t.Fatal("findLocalFolder('a/b') = nil")
	}
	if got := folderChanges(dir); len(got) != 1 || got[0].Path != "a/b/one.go" {
		t.Errorf("folderChanges(a/b) = %+v", got)
	}
	if findLocalFolder(root, "") != nil || findLocalFolder(root, "no/such") != nil {
		t.Error("findLocalFolder should return nil for empty or missing target")
	}

	// countLocalFiles 对同时存在于 Staged/Unstaged 的路径去重，并尊重 includeUntracked。
	if got := countLocalFiles(changes, true); got != 2 {
		t.Errorf("countLocalFiles(includeUntracked=true) = %d, want 2", got)
	}
	if got := countLocalFiles(changes, false); got != 1 {
		t.Errorf("countLocalFiles(includeUntracked=false) = %d, want 1", got)
	}
}
