package tui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

func TestMarqueeScrollAndWideWindow(t *testing.T) {
	// 带 tview 颜色标记的前缀只占 2 列显示宽度（"* "）。
	m := &marquee{}
	m.reset(marqueeLabel{prefix: colorAccent.markup("* "), text: "feature/[wip]-long", bold: true})

	if !m.fits(16) {
		t.Error("expected overflowing text to need marquee at width 16")
	}
	if m.fits(20) {
		t.Error("expected text to fit at width 20")
	}
	if m.fits(2) {
		t.Error("fits should be false when prefix leaves no available width")
	}
	if got := m.base(); got != colorAccent.markup("* ")+colorText.markup(tview.Escape("feature/[wip]-long"), true) {
		t.Errorf("base() = %q", got)
	}

	// 推进完一整轮（文本宽度 + marqueeGap）后回到起点 0 并返回 false。
	m.reset(marqueeLabel{text: "abcd"})
	steps := 0
	for m.advance() {
		steps++
		if steps > 20 {
			t.Fatal("advance did not wrap within expected cycle")
		}
	}
	if steps != runewidth.StringWidth("abcd")+marqueeGap-1 || m.offset != 0 {
		t.Errorf("advance cycle = (steps=%d, offset=%d), want (%d, 0)", steps, m.offset, runewidth.StringWidth("abcd")+marqueeGap-1)
	}

	// 宽字符在窗口左右边缘被切开时用空格补位，保证每帧视觉宽度严格一致。
	cases := []struct {
		offset int
		width  int
		want   string
	}{
		{0, 3, "中 "},
		{1, 3, " 文"},
		{2, 4, "文AB"},
		{3, 3, " AB"},
	}
	for _, tc := range cases {
		got := marqueeWindow("中文AB", tc.offset, tc.width)
		if got != tc.want || runewidth.StringWidth(got) != tc.width {
			t.Errorf("marqueeWindow(offset=%d, width=%d) = %q (w=%d), want %q", tc.offset, tc.width, got, runewidth.StringWidth(got), tc.want)
		}
	}

	// frame() 当可用宽度不足或文本为空时直接退回完整原文。
	m.reset(marqueeLabel{prefix: colorAccent.markup("* "), text: "abcdef"})
	if got := m.frame(2); got != m.base() {
		t.Errorf("frame(2) = %q, want base %q", got, m.base())
	}
	m.reset(marqueeLabel{prefix: colorAccent.markup("* ")})
	if got := m.frame(10); got != m.base() {
		t.Errorf("empty frame(10) = %q, want base %q", got, m.base())
	}

	// frame() 正常滚动分支：保留固定前缀与粗体样式、转义窗口内的方括号，并无缝跨越 marqueeGap 回绕。
	m.reset(marqueeLabel{prefix: colorAccent.markup("* "), text: "[red]xy", bold: true})
	if got, want := m.frame(7), colorAccent.markup("* ")+colorText.markup(tview.Escape("[red]"), true); got != want {
		t.Errorf("frame(7) at offset 0 = %q, want %q", got, want)
	}
	m.offset = 5
	if got, want := m.frame(7), colorAccent.markup("* ")+colorText.markup("xy   ", true); got != want {
		t.Errorf("frame(7) at offset 5 = %q, want %q", got, want)
	}
	m.offset = 6
	if got, want := m.frame(7), colorAccent.markup("* ")+colorText.markup("y   [", true); got != want {
		t.Errorf("frame(7) at offset 6 = %q, want %q", got, want)
	}
}

func TestAnimLifecycle(t *testing.T) {
	// app 为 nil 时启动和重复停止都应安全无副作用。
	var nilApp anim
	nilApp.restore = func() {}
	nilApp.start()
	nilApp.stop()

	app := startTestApp(t)
	var ticks atomic.Int32
	var renders atomic.Int32
	var restores atomic.Int32
	stoppedCh := make(chan struct{}, 1)

	a := &anim{
		app:      app,
		interval: 10 * time.Millisecond,
		next: func() bool {
			return ticks.Add(1) < 3
		},
		render: func() {
			renders.Add(1)
		},
		restore: func() {
			restores.Add(1)
			select {
			case stoppedCh <- struct{}{}:
			default:
			}
		},
	}
	t.Cleanup(func() {
		app.QueueUpdate(func() { a.stop() })
	})

	// start() 立即画第一帧；重复 start() 不应重启时钟。
	var playing bool
	app.QueueUpdate(func() {
		a.start()
		a.start()
		playing = a.playing()
	})
	if !playing || renders.Load() != 1 {
		t.Fatalf("after start: playing=%v renders=%d, want true, 1", playing, renders.Load())
	}

	// next() 返回 false 后自动停止动画并触发 restore()。
	select {
	case <-stoppedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for anim auto-stop")
	}

	app.QueueUpdate(func() {
		playing = a.playing()
		a.stop() // 重复 stop 安全
	})
	if playing {
		t.Error("anim should not be playing after next() returned false")
	}
	if renders.Load() < 3 || restores.Load() < 1 {
		t.Errorf("counts = (renders=%d, restores=%d), want renders>=3, restores>=1", renders.Load(), restores.Load())
	}
}

func TestSyncSpinnerState(t *testing.T) {
	app := startTestApp(t)
	session := core.NewSession(false)
	tu := &TUI{
		State:   &core.State{},
		Session: &session,
		app:     app,
	}

	var sp syncSpinner
	sp.init(tu)
	sp.interval = 10 * time.Millisecond
	t.Cleanup(func() {
		app.QueueUpdate(func() { sp.stop() })
	})

	var before, during, after string
	app.QueueUpdate(func() {
		before = sp.frame()
		sp.start()
		sp.advance()
		sp.start() // 播放中重复 start 不得重置帧进度
		during = sp.frame()
		sp.stop()
		after = sp.frame()
	})

	if before != "" {
		t.Errorf("frame before start = %q, want empty", before)
	}
	if during != spinFrames[1] {
		t.Errorf("frame while playing after duplicate start = %q, want %q", during, spinFrames[1])
	}
	if after != "" {
		t.Errorf("frame after stop = %q, want empty", after)
	}
}

func TestHoverMarqueeAndTreeHitTest(t *testing.T) {
	screen := newTestScreen(t, 24, 6)
	app := startTestApp(t)
	session := core.NewSession(false)
	tu := &TUI{
		State:   &core.State{},
		Session: &session,
		app:     app,
	}

	root := tview.NewTreeNode("")
	dirExpanded := tview.NewTreeNode("dir-open").SetExpanded(true)
	childNode := tview.NewTreeNode("very-long-child-branch-name")
	dirExpanded.AddChild(childNode)

	dirCollapsed := tview.NewTreeNode("dir-closed").SetExpanded(false)
	dirCollapsed.AddChild(tview.NewTreeNode("hidden-child"))

	shortLeaf := tview.NewTreeNode("main")
	root.AddChild(dirExpanded).AddChild(dirCollapsed).AddChild(shortLeaf)

	tree := newTreeView()
	tree.SetRoot(root)
	tree.SetMarqueeFunc(func(node *tview.TreeNode) (marqueeLabel, bool) {
		return marqueeLabel{text: node.GetText()}, true
	})
	tree.SetRect(2, 1, 16, 4)
	tree.Draw(screen)
	tu.refList = tree

	// root 不显示：行 0=dirExpanded(level 1), 行 1=childNode(level 2), 行 2=dirCollapsed(level 1), 行 3=shortLeaf(level 1)。
	n, lvl := visibleNode(root, 1)
	if n != childNode || lvl != 2 {
		t.Fatalf("visibleNode(1) = (%v, %d), want (childNode, 2)", n, lvl)
	}
	n, lvl = visibleNode(root, 3)
	if n != shortLeaf || lvl != 1 {
		t.Fatalf("visibleNode(3) = (%v, %d), want (shortLeaf, 1)", n, lvl)
	}
	if over, _ := visibleNode(root, 4); over != nil {
		t.Errorf("visibleNode(4) = %v, want nil", over)
	}

	if got, gotLvl := marqueeNodeAt(tree, 3, 2); got != childNode || gotLvl != 2 {
		t.Errorf("marqueeNodeAt(3,2) = (%v, %d), want (childNode, 2)", got, gotLvl)
	}
	if out, _ := marqueeNodeAt(tree, 0, 0); out != nil {
		t.Errorf("marqueeNodeAt outside rect = %v, want nil", out)
	}
	if w := marqueeWidth(tree, 2); w != 14 {
		t.Errorf("marqueeWidth(level=2) = %d, want 14", w)
	}

	// 短文本在 level 1 放得下时 begin 返回 false。
	mShort := &hoverMarquee{target: treeTarget{tree: tree, node: shortLeaf}, x: 3, y: 4}
	if mShort.begin(tu, marqueeWidth(tree, 1)) {
		t.Error("begin should return false when text fits")
	}

	// 溢出文本播放完一轮后 step 返回 false，但保留 tu.hoverMarquee 标记防止同处重播。
	m := &hoverMarquee{target: treeTarget{tree: tree, node: childNode}, x: 3, y: 2}
	t.Cleanup(func() {
		app.QueueUpdate(func() { m.stop() })
	})
	var started bool
	app.QueueUpdate(func() {
		started = m.begin(tu, marqueeWidth(tree, 2))
		m.stop()
	})
	if !started {
		t.Fatal("begin should return true for overflowing child node")
	}

	tu.hoverMarquee = m
	m.offset = runewidth.StringWidth("very-long-child-branch-name") + marqueeGap - 1
	if m.step(tu) {
		t.Error("final step of cycle should return false")
	}
	if tu.hoverMarquee != m {
		t.Error("completed cycle should keep tu.hoverMarquee as already-played marker")
	}

	// 当弹窗弹出或目标行失效时，step 应调用 drop 清除 tu.hoverMarquee。
	tu.helpVisible = true
	if m.step(tu) {
		t.Error("step with popup visible should return false")
	}
	if tu.hoverMarquee != nil {
		t.Error("step with popup visible should drop tu.hoverMarquee")
	}
}

func TestHoverMarqueeListTarget(t *testing.T) {
	screen := newTestScreen(t, 100, 20)
	app := startTestApp(t)
	session := core.NewSession(false)

	hv := newHistoryView(
		"a.go",
		tcell.StyleDefault.Background(colorSelection.cell),
		func() string { return "Unified" },
		func() {}, func() {}, func() {}, func() {}, func() {}, func(int) {}, func() {},
	)
	commits := []core.Commit{
		{Hash: "aaa", Author: "Alice", Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Subject: "short"},
		{Hash: "bbb", Author: "Bob", Date: time.Date(2026, 1, 1, 3, 4, 5, 0, time.UTC), Subject: "feat: very long commit subject that overflows history list"},
	}
	hv.SetCommits(commits)
	hv.view.SetRect(0, 0, 100, 20)
	hv.view.Draw(screen)

	tu := &TUI{
		State:          &core.State{},
		Session:        &session,
		app:            app,
		root:           tview.NewPages(),
		historyView:    hv,
		historyPopup:   &historyPopup{commits: commits},
		historyVisible: true,
		popupMarquee:   []marqueeView{hv.list},
	}

	lx, ly, lw, _ := hv.list.GetInnerRect()

	// 短 subject 放得下时 begin 返回 false。
	mShort := &hoverMarquee{target: listTarget{list: hv.list, item: 0, line: 1}, x: lx + 1, y: ly + 1}
	if mShort.begin(tu, lw) {
		t.Error("begin should return false for short history subject")
	}

	// 第 1 项（起始行 3，subject 在 ly+4）溢出时启动并在 stop 后恢复原文。
	subjectY := ly + 4
	m := &hoverMarquee{target: listTarget{list: hv.list, item: 1, line: 1}, x: lx + 1, y: subjectY}
	t.Cleanup(func() {
		app.QueueUpdate(func() { m.stop() })
	})
	var started bool
	app.QueueUpdate(func() {
		started = m.begin(tu, lw)
		m.stop()
	})
	if !started {
		t.Fatal("begin should return true for overflowing history subject")
	}
	wantBase := " " + colorText.markup(tview.Escape(commits[1].Subject), true)
	if got := hv.list.items[1][1]; got != wantBase {
		t.Errorf("restored subject = %q, want %q", got, wantBase)
	}

	// 指针仍在 subject 行时 step 正常推进并保持 session；移到 header 行或弹窗切换时 drop。
	tu.hoverMarquee = m
	if !m.step(tu) {
		t.Error("step on same history subject line should advance")
	}
	m.y = ly + 3 // header 行
	if m.step(tu) || tu.hoverMarquee != nil {
		t.Error("step on header line should drop marquee")
	}

	m.y = subjectY
	tu.hoverMarquee = m
	tu.popupMarquee = nil
	if m.step(tu) || tu.hoverMarquee != nil {
		t.Error("step when popup marquee views cleared should drop marquee")
	}
}

func TestFadingEdgeBlending(t *testing.T) {
	screen := newTestScreen(t, 16, 2)
	normalStyle := tcell.StyleDefault.Foreground(colorText.cell).Background(colorPanel.cell)

	for col := 0; col < 9; col++ {
		screen.SetContent(col, 0, 'a', nil, normalStyle)
	}
	// 双宽汉字落在 9..10 列（右半格进入 fadeStart=10），11 为空格（跳过），12 为普通字符，13 用 ColorDefault 触发回退。
	screen.SetContent(9, 0, '中', nil, normalStyle)
	screen.SetContent(10, 0, ' ', nil, normalStyle)
	screen.SetContent(11, 0, ' ', nil, normalStyle)
	screen.SetContent(12, 0, 'x', nil, normalStyle)
	screen.SetContent(13, 0, 'y', nil, tcell.StyleDefault)

	fading(screen, 0, 0, 14, colorPanel.cell)

	// 未进入渐隐区的左侧字符保持原样。
	if fg := cellFG(screen, 5, 0); fg != colorText.cell {
		t.Errorf("non-fade cell fg = %v, want colorText", fg)
	}
	// 空格格不受影响。
	if fg := cellFG(screen, 11, 0); fg != colorText.cell {
		t.Errorf("space cell fg = %v, want untouched colorText", fg)
	}

	// 渐隐区从左到右逐渐接近背景色：R 通道严格递减（colorText 0xdd -> colorPanel 0x1d）。
	rWide, _, _ := cellFG(screen, 9, 0).RGB()
	rX, _, _ := cellFG(screen, 12, 0).RGB()
	rY, _, _ := cellFG(screen, 13, 0).RGB()
	rText, _, _ := colorText.cell.RGB()
	rPanel, _, _ := colorPanel.cell.RGB()
	if !(rText > rWide && rWide > rX && rX > rY && rY > rPanel) {
		t.Errorf("fade R channels not monotonically dimmed toward panel bg: text=%d wide=%d x=%d y=%d panel=%d",
			rText, rWide, rX, rY, rPanel)
	}
}
