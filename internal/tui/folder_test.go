package tui

import (
	"slices"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

func newFolderNode(key, name string, expanded bool) *tview.TreeNode {
	f := folder{key: key, name: name}
	return tview.NewTreeNode(folderLabel(f, expanded)).
		SetReference(f).
		SetExpanded(expanded)
}

func newLeafNode(text string, ref any) *tview.TreeNode {
	return tview.NewTreeNode(text).SetReference(ref)
}

func childTexts(node *tview.TreeNode) []string {
	children := node.GetChildren()
	out := make([]string, len(children))
	for i, child := range children {
		out[i] = child.GetText()
	}
	return out
}

func TestFolderLabel(t *testing.T) {
	f := folder{key: "src/[v1]", name: "[v1]"}
	if got := folderLabel(f, true); got != "▼ [v1[]" {
		t.Errorf("expanded folderLabel = %q, want %q", got, "▼ [v1[]")
	}
	if got := folderLabel(f, false); got != "▶ [v1[]" {
		t.Errorf("collapsed folderLabel = %q, want %q", got, "▶ [v1[]")
	}
}

func TestFolderPath(t *testing.T) {
	root := tview.NewTreeNode("")
	group := newLeafNode("Local", nil)
	compacted := newFolderNode("internal/tui", "internal/tui", true)
	sub := newFolderNode("internal/tui/widgets", "widgets", true)
	leaf := newLeafNode("widget.go", core.FileChange{Path: "internal/tui/widgets/widget.go"})

	// 混合路径中包含根节点、分组标题、合并目录、普通目录和叶子文件，只应拼接 folder 节点。
	path := []*tview.TreeNode{root, group, compacted, sub, leaf}
	if got := folderPath(path); got != "internal/tui/widgets" {
		t.Errorf("folderPath = %q, want %q", got, "internal/tui/widgets")
	}
	if got := folderPath([]*tview.TreeNode{root, group, leaf}); got != "" {
		t.Errorf("folderPath without folders = %q, want empty", got)
	}
}

func TestCompactFolders(t *testing.T) {
	// 1. 单子目录链 a > b > c > main.go 合并为 a/b/c，继承最深 key 并保留起始展开/折叠状态。
	root := tview.NewTreeNode("")
	a := newFolderNode("a", "a", false)
	b := newFolderNode("a/b", "b", true)
	c := newFolderNode("a/b/c", "c", true)
	mainFile := newLeafNode("main.go", core.FileChange{Path: "a/b/c/main.go"})
	c.AddChild(mainFile)
	b.AddChild(c)
	a.AddChild(b)

	// 2. 分叉处（既有子目录又有同级文件）停止合并，各自子链继续向下合并。
	x := newFolderNode("x", "x", true)
	y := newFolderNode("x/y", "y", true)
	z := newFolderNode("x/y/z", "z", true)
	zFile := newLeafNode("z.go", core.FileChange{Path: "x/y/z/z.go"})
	xSibling := newLeafNode("x.go", core.FileChange{Path: "x/x.go"})
	z.AddChild(zFile)
	y.AddChild(z)
	x.AddChild(y).AddChild(xSibling)

	// 3. 只有单个叶子文件且无子目录时，不应合并或改变节点。
	solo := newFolderNode("solo", "solo", true)
	soloFile := newLeafNode("one.go", core.FileChange{Path: "solo/one.go"})
	solo.AddChild(soloFile)

	root.AddChild(a).AddChild(x).AddChild(solo)
	compactFolders(root)

	gotA, ok := a.GetReference().(folder)
	if !ok || gotA != (folder{key: "a/b/c", name: "a/b/c"}) {
		t.Fatalf("compacted a ref = %+v, want {key:a/b/c name:a/b/c}", gotA)
	}
	if a.IsExpanded() || a.GetText() != "▶ a/b/c" {
		t.Errorf("compacted collapsed folder = (expanded=%v text=%q), want (false, %q)", a.IsExpanded(), a.GetText(), "▶ a/b/c")
	}
	if got := childTexts(a); !slices.Equal(got, []string{"main.go"}) {
		t.Errorf("compacted a children = %v, want [main.go]", got)
	}

	gotX, _ := x.GetReference().(folder)
	if gotX != (folder{key: "x", name: "x"}) {
		t.Errorf("branching folder x should not merge, got %+v", gotX)
	}
	gotY, _ := y.GetReference().(folder)
	if gotY != (folder{key: "x/y/z", name: "y/z"}) {
		t.Errorf("sub-chain under branch y = %+v, want {key:x/y/z name:y/z}", gotY)
	}
	if got := childTexts(y); !slices.Equal(got, []string{"z.go"}) {
		t.Errorf("y children = %v, want [z.go]", got)
	}

	gotSolo, _ := solo.GetReference().(folder)
	if gotSolo != (folder{key: "solo", name: "solo"}) || !slices.Equal(childTexts(solo), []string{"one.go"}) {
		t.Errorf("solo folder unexpectedly altered: ref=%+v children=%v", gotSolo, childTexts(solo))
	}
}

func TestSortFoldersFirst(t *testing.T) {
	// 混合文件夹与各类型叶子节点（FileChange / Branch / Tag / 未知引用）测试稳定与忽略大小写排序。
	root := tview.NewTreeNode("")

	dirZ := newFolderNode("z", "zeta", true)
	dirZ.AddChild(newLeafNode("b.go", core.FileChange{Path: "z/b.go"}))
	dirZ.AddChild(newLeafNode("A.go", core.FileChange{Path: "z/A.go"}))

	dirA := newFolderNode("a", "Alpha", true)
	dirA.AddChild(newLeafNode("sub.go", core.FileChange{Path: "a/sub.go"}))

	// 同名（忽略大小写）节点测试稳定排序：Readme.md 必须在 readme.md 之前。
	fileUpper := newLeafNode("Readme.md", core.FileChange{Path: "docs/Readme.md"})
	fileLower := newLeafNode("readme.md", core.FileChange{Path: "docs/readme.md"})
	// 远端分支 LocalName() 剥离 origin/ 与目录前缀，按末段 beta 排序。
	branch := newLeafNode("origin/feat/beta", core.Branch{Name: "origin/feat/beta", Remote: true})
	tag := newLeafNode("v1.0", core.Tag{Name: "v1.0"})
	// 未知引用返回 ""，排在最前叶子位。
	unknown := newLeafNode("0-misc", struct{}{})

	root.AddChild(fileUpper).
		AddChild(tag).
		AddChild(dirZ).
		AddChild(branch).
		AddChild(fileLower).
		AddChild(unknown).
		AddChild(dirA)

	sortFoldersFirst(root)

	wantRoot := []string{
		"▼ Alpha",
		"▼ zeta",
		"0-misc",
		"origin/feat/beta",
		"Readme.md",
		"readme.md",
		"v1.0",
	}
	if got := childTexts(root); !slices.Equal(got, wantRoot) {
		t.Errorf("sorted root = %v, want %v", got, wantRoot)
	}
	if got := childTexts(dirZ); !slices.Equal(got, []string{"A.go", "b.go"}) {
		t.Errorf("sorted nested dirZ = %v, want [A.go b.go]", got)
	}
}

func TestSetFolderExpanded(t *testing.T) {
	dir := newFolderNode("pkg", "pkg", true)
	setFolderExpanded(dir, false)
	if dir.IsExpanded() || dir.GetText() != "▶ pkg" {
		t.Errorf("collapsed dir = (expanded=%v, text=%q), want (false, %q)", dir.IsExpanded(), dir.GetText(), "▶ pkg")
	}
	setFolderExpanded(dir, true)
	if !dir.IsExpanded() || dir.GetText() != "▼ pkg" {
		t.Errorf("expanded dir = (expanded=%v, text=%q), want (true, %q)", dir.IsExpanded(), dir.GetText(), "▼ pkg")
	}

	leaf := newLeafNode("main.go", core.FileChange{Path: "main.go"})
	setFolderExpanded(leaf, false)
	if leaf.IsExpanded() || leaf.GetText() != "main.go" {
		t.Errorf("non-folder node = (expanded=%v, text=%q), want (false, main.go)", leaf.IsExpanded(), leaf.GetText())
	}
}
