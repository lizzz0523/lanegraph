package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

func TestCellGlyphsAndNodeGlyph(t *testing.T) {
	prev := branchDrawing
	t.Cleanup(func() { branchDrawing = prev })

	// 1. 标准 Unicode 字符模式。
	branchDrawing = false
	cases := []struct {
		name string
		c    cell
		line string
		conn string
	}{
		{"vertical_solid", cell{up: straight, down: straight}, "│", " "},
		{"vertical_dotted", cell{up: straight, down: straight, vDotted: true}, "╎", " "},
		{"horizontal_dotted", cell{left: true, right: true, hDotted: true}, "╌", "╌"},
		{"join_left", cell{up: straight, down: toLeft, left: true}, "┤", " "},
		{"join_right", cell{up: straight, down: toRight, right: true}, "├", "─"},
		{"cross_join", cell{up: straight, down: toRight, left: true, right: true}, "┼", "─"},
		{"corner_down_right", cell{down: toRight, right: true}, "╭", "─"},
		{"corner_up_left", cell{up: toLeft, left: true}, "╯", " "},
	}
	for _, tc := range cases {
		line, conn := tc.c.glyphs()
		if line != tc.line || conn != tc.conn {
			t.Errorf("%s glyphs() = (%q, %q), want (%q, %q)", tc.name, line, conn, tc.line, tc.conn)
		}
	}
	if g := (cell{}).nodeGlyph(false); g != "◯" {
		t.Errorf("regular nodeGlyph = %q, want ◯", g)
	}
	if g := (cell{}).nodeGlyph(true); g != "◎" {
		t.Errorf("merge nodeGlyph = %q, want ◎", g)
	}

	// 2. PUA branchDrawing 模式：弧线与节点码点配对（普通节点 = merge + 1）。
	branchDrawing = true
	if line, conn := (cell{up: toLeft, down: toLeft, right: true}).glyphs(); line != "\uf5e8" || conn != "─" {
		t.Errorf("PUA arc+right = (%q, %q), want (\\uf5e8, ─)", line, conn)
	}
	mergeRune := []rune((cell{up: straight, down: straight}).nodeGlyph(true))[0]
	regularRune := []rune((cell{up: straight, down: straight}).nodeGlyph(false))[0]
	if regularRune != mergeRune+1 {
		t.Errorf("PUA node runes = (merge=%U, regular=%U), want regular = merge+1", mergeRune, regularRune)
	}
}

func TestRenderGraphInvariants(t *testing.T) {
	prev := branchDrawing
	t.Cleanup(func() { branchDrawing = prev })
	branchDrawing = false

	// 构造含 stash、merge 提交、虚线链接与越界 NodeCol 钳制的场景。
	commits := []core.Commit{
		{
			Hash:    "stash00",
			Parents: []string{"c222222"},
			Refs:    []core.CommitRef{{Label: "stash@{0}", Stash: true}},
			Author:  "Alice",
			Date:    time.Now(),
			Subject: "wip",
		},
		{
			Hash:    "c222222",
			Parents: []string{"c111111", "side111"},
			Refs:    []core.CommitRef{{Label: "main", Local: "main", Head: true}},
			Author:  "Alice",
			Date:    time.Now(),
			Subject: "merge [feat]",
		},
		{
			Hash:    "c111111",
			Links:   []core.CommitLink{{Parent: "c000000", Dotted: true}},
			Author:  "Bob",
			Date:    time.Now(),
			Subject: "filtered jump",
		},
		{
			Hash:    "c000000",
			Author:  "Alice",
			Date:    time.Now(),
			Subject: "root",
		},
	}

	graph := core.Graph{
		LaneCount: 2,
		Rows: []core.GraphRow{
			{NodeCol: 0, Bottom: [][2]int{{0, 0}}, BottomDotted: []bool{false}},
			{NodeCol: 0, Top: [][2]int{{0, 0}}, TopDotted: []bool{false}, Bottom: [][2]int{{0, 0}, {0, 1}}, BottomDotted: []bool{false, false}},
			// NodeCol=3 >= LaneCount=2 验证越界钳位到最后一列且不 panic，同时验证虚线边。
			{NodeCol: 3, Top: [][2]int{{0, 0}, {1, 1}}, TopDotted: []bool{false, true}, Bottom: [][2]int{{0, 0}}, BottomDotted: []bool{true}},
			{NodeCol: 0, Top: [][2]int{{0, 0}}, TopDotted: []bool{true}},
		},
	}

	withRefs := renderGraph(commits, graph, true)
	withoutRefs := renderGraph(commits, graph, false)
	if len(withRefs) != len(commits) || len(withoutRefs) != len(commits) {
		t.Fatalf("rendered len = (%d, %d), want %d", len(withRefs), len(withoutRefs), len(commits))
	}

	// stash 行节点用 muted 色，且 showRefs=true 时展示 refs、false 时隐藏 refs。
	if !strings.Contains(withRefs[0], colorMuted.tag+"◯") {
		t.Errorf("stash row should use muted node color: %q", withRefs[0])
	}
	if !strings.Contains(withRefs[1], "main") || strings.Contains(withoutRefs[1], "main") {
		t.Errorf("showRefs toggle mismatch: with=%q without=%q", withRefs[1], withoutRefs[1])
	}
	if !strings.Contains(withRefs[1], tview.Escape("merge [feat]")) {
		t.Errorf("subject brackets not escaped: %q", withRefs[1])
	}
	// c000000 顶部入线为虚线：第 0 列是节点，左侧第 2 行 c111111 的第 1 列应画虚线字符 ╎。
	if !strings.Contains(withRefs[2], "╎") {
		t.Errorf("dotted edge missing ╎ glyph: %q", withRefs[2])
	}

	// renderCommitGraph 在每行左侧补 1 格缩进。
	commitLines := renderCommitGraph(commits[:1])
	if len(commitLines) != 1 || !strings.HasPrefix(commitLines[0], " ") {
		t.Errorf("renderCommitGraph line = %q, want leading space", commitLines)
	}
}
