package tui

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

// MARK: anim

// marqueeInterval 是跑马灯每滚动一格的间隔。
const marqueeInterval = 100 * time.Millisecond

// marqueeGap 是两份滚动文本之间隔开的空格数。
const marqueeGap = 3

// marqueeLabel 描述一行可滚动文本的固定前缀（可以带 markup，如图标）、纯文本内容和加粗样式。
type marqueeLabel struct {
	prefix string
	text   string
	bold   bool
}

// marquee 是一行文本的横向滚动状态。
type marquee struct {
	marqueeLabel
	offset int
}

// fits 表示内容在 width 列内放不下，需要滚动。
func (m *marquee) fits(width int) bool {
	avail := width - tview.TaggedStringWidth(m.prefix)
	return avail > 0 && runewidth.StringWidth(m.text) > avail
}

// base 返回未滚动的完整文本。
func (m *marquee) base() string {
	text := tview.Escape(m.text)
	if m.bold {
		text = colorText.markup(text, true)
	}
	return m.prefix + text
}

// reset 替换滚动内容并回到起点。
func (m *marquee) reset(label marqueeLabel) {
	m.marqueeLabel = label
	m.offset = 0
}

// advance 前进一格并返回是否还有下一格；
// 走完一份 text 和间隔后回到起点，此时视觉上和初始画面一致。
func (m *marquee) advance() bool {
	if cycle := runewidth.StringWidth(m.text) + marqueeGap; m.offset+1 < cycle {
		m.offset++
		return true
	}
	m.offset = 0
	return false
}

// frame 返回 width 列宽的当前帧文本。
func (m *marquee) frame(width int) string {
	avail := width - tview.TaggedStringWidth(m.prefix)
	if avail <= 0 || m.text == "" {
		return m.base()
	}
	source := m.text + strings.Repeat(" ", marqueeGap)

	text := tview.Escape(marqueeWindow(source+source, m.offset, avail))
	if m.bold {
		text = colorText.markup(text, true)
	}
	return m.prefix + text
}

// marqueeWindow 从 text 的第 offset 格开始取 width 格；
// 宽字符在窗口边缘被切开时用空格补位。
func marqueeWindow(text string, offset, width int) string {
	var out strings.Builder
	col, written := 0, 0
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		start, end := col, col+w
		col = end
		if end <= offset {
			continue
		}
		if start < offset {
			// offset 落在宽字符中间，左边补空格。
			pad := min(end-offset, width-written)
			out.WriteString(strings.Repeat(" ", pad))
			written += pad
		} else {
			if written+w > width {
				break
			}
			out.WriteRune(r)
			written += w
		}
		if written >= width {
			break
		}
	}
	if written < width {
		out.WriteString(strings.Repeat(" ", width-written))
	}
	return out.String()
}

// spinInterval 是点阵动画每切换一帧的间隔。
const spinInterval = 100 * time.Millisecond

// spinFrames 是点阵动画循环显示的帧序列。
var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// spin 是一组点阵字符循环切换的动画状态。
type spin struct {
	index int
}

// reset 回到第一帧。
func (s *spin) reset() {
	s.index = 0
}

// advance 前进一帧。
func (s *spin) advance() {
	s.index = (s.index + 1) % len(spinFrames)
}

// frame 返回当前帧字符。
func (s *spin) frame() string {
	return spinFrames[s.index]
}

// anim 驱动一段逐帧动画：自己持有时钟，按 interval 调用 next 推进状态，
// 用 render / restore 分别画出当前帧和静止状态。每次 start 新建时钟，
// stop 可重复调用；一律以指针方式使用。
type anim struct {
	app      *tview.Application
	interval time.Duration
	next     func() bool
	render   func()
	restore  func()

	stopCh chan struct{}
}

// start 启动动画；已在运行时直接返回。
func (a *anim) start() {
	if a.stopCh != nil || a.app == nil {
		return
	}

	stopCh := make(chan struct{})
	a.stopCh = stopCh
	a.render()

	go func() {
		ticker := time.NewTicker(a.interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				a.app.QueueUpdateDraw(func() {
					select {
					case <-stopCh:
					default:
						if !a.next() {
							a.stop()
							return
						}
						a.render()
					}
				})
			}
		}
	}()
}

// stop 停止动画并恢复静止状态，可重复调用。
func (a *anim) stop() {
	if a.stopCh != nil {
		close(a.stopCh)
		a.stopCh = nil
	}
	a.restore()
}

// playing 表示动画是否正在运行。
func (a *anim) playing() bool {
	return a.stopCh != nil
}

// MARK: sync spinner

// syncSpinner 把点阵动画绑定到正在同步的分支前的标记。
type syncSpinner struct {
	spin
	anim
}

func (s *syncSpinner) init(t *TUI) {
	s.anim = anim{
		app:      t.app,
		interval: spinInterval,
		next: func() bool {
			s.advance()
			return true
		},
		render:  t.renderSyncIndicator,
		restore: t.renderSyncIndicator,
	}
}

// frame 返回当前应显示的动画帧；未播放时返回空串。
// 这里遮蔽了内嵌 spin 的 frame，取原始帧要显式走 s.spin.frame()。
func (s *syncSpinner) frame() string {
	if !s.playing() {
		return ""
	}
	return s.spin.frame()
}

// start 从头开始播放点阵动画。
func (s *syncSpinner) start() {
	if s.playing() {
		return
	}
	s.reset()
	s.anim.start()
}

// MARK: hover marquee

// hoverDelay 是鼠标停在列表行上多久后才开始跑马灯；移动经过的行不会触发。
const hoverDelay = 300 * time.Millisecond

// marqueeTarget 标识一个可播放悬停跑马灯的具体行（如树节点或列表行）。
// 具体实现须为可比较的值类型，以便直接用 == 判断是否指向同一目标。
type marqueeTarget interface {
	label() (marqueeLabel, bool)
	setText(text string)
}

// marqueeView 是支持悬停跑马灯与行尾渐隐的列表控件。
type marqueeView interface {
	InRect(x, y int) bool
	drawFading(screen tcell.Screen, active marqueeTarget)
	marqueeTargetAt(x, y int) (marqueeTarget, int)
}

// treeTarget 是树列表中单个节点的悬停跑马灯目标。
type treeTarget struct {
	tree *treeView
	node *tview.TreeNode
}

func (t treeTarget) label() (marqueeLabel, bool) {
	if t.tree == nil || t.node == nil || t.tree.marquee == nil {
		return marqueeLabel{}, false
	}
	return t.tree.marquee(t.node)
}

func (t treeTarget) setText(text string) {
	if t.node != nil {
		t.node.SetText(text)
	}
}

// drawFading 给树列表中超出宽度的可见行（含正在滚动的行）右边缘叠加渐隐压暗。
func (v *treeView) drawFading(screen tcell.Screen, active marqueeTarget) {
	root := v.GetRoot()
	if root == nil {
		return
	}
	x, y, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	offset := v.GetScrollOffset()
	row := 0
	var walk func(node *tview.TreeNode, depth int) bool
	walk = func(node *tview.TreeNode, depth int) bool {
		if row >= offset+height {
			return false
		}
		if row >= offset {
			textWidth := (depth-1)*2 + tview.TaggedStringWidth(node.GetText())
			if textWidth > width || active == (treeTarget{tree: v, node: node}) {
				fading(screen, x, y+row-offset, width, v.GetBackgroundColor())
			}
		}
		row++
		if !node.IsExpanded() {
			return true
		}
		for _, child := range node.GetChildren() {
			if !walk(child, depth+1) {
				return false
			}
		}
		return true
	}
	for _, node := range root.GetChildren() {
		if !walk(node, 1) {
			break
		}
	}
}

// marqueeTargetAt 返回树列表内坐标对应的可滚动节点目标和可用列宽；不在有效行内或节点不可滚动时返回 nil。
func (v *treeView) marqueeTargetAt(x, y int) (marqueeTarget, int) {
	node, level := marqueeNodeAt(v, x, y)
	if node == nil {
		return nil, 0
	}
	target := treeTarget{tree: v, node: node}
	if _, ok := target.label(); !ok {
		return nil, 0
	}
	return target, marqueeWidth(v, level)
}

// listTarget 是列表控件中单个 item 内指定行的悬停跑马灯目标。
type listTarget struct {
	list *listView
	item int
	line int
}

func (t listTarget) label() (marqueeLabel, bool) {
	if t.list == nil || t.list.marquee == nil {
		return marqueeLabel{}, false
	}
	return t.list.marquee(t.item, t.line)
}

func (t listTarget) setText(text string) {
	if t.list != nil {
		t.list.SetItemLine(t.item, t.line, text)
	}
}

// drawFading 给列表中超出宽度的可见行（含正在滚动的行）右边缘叠加渐隐压暗。
func (v *listView) drawFading(screen tcell.Screen, active marqueeTarget) {
	x, y, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	first := sort.Search(len(v.items), func(i int) bool {
		return v.starts[i]+len(v.items[i]) > v.offset
	})
	defaultBg := v.GetBackgroundColor()
	for i := first; i < len(v.items); i++ {
		for j, line := range v.items[i] {
			row := v.starts[i] + j - v.offset
			if row < 0 {
				continue
			}
			if row >= height {
				return
			}
			if tview.TaggedStringWidth(line) > width || active == (listTarget{list: v, item: i, line: j}) {
				fading(screen, x, y+row, width, defaultBg)
			}
		}
	}
}

// marqueeTargetAt 返回列表内坐标对应的可滚动行目标和可用列宽；不在有效行内或该行不可滚动时返回 nil。
func (v *listView) marqueeTargetAt(x, y int) (marqueeTarget, int) {
	item, line := v.lineAt(x, y)
	if item < 0 {
		return nil, 0
	}
	target := listTarget{list: v, item: item, line: line}
	if _, ok := target.label(); !ok {
		return nil, 0
	}
	_, _, width, _ := v.GetInnerRect()
	return target, width
}

// hover 是鼠标停在列表行上、等待触发跑马灯的待定状态。
type hover struct {
	target marqueeTarget
	x, y   int
	timer  *time.Timer
}

// hoverMarquee 是当前正在播放（或刚播完）的跑马灯状态。
type hoverMarquee struct {
	marquee
	anim

	target marqueeTarget
	x, y   int
	width  int
}

// begin 绑定目标并开始滚动；目标不可滚动或内容在 width 列内放得下时返回 false。
func (m *hoverMarquee) begin(t *TUI, width int) bool {
	if m.target == nil {
		return false
	}
	label, ok := m.target.label()
	if !ok {
		return false
	}
	m.reset(label)
	if !m.fits(width) {
		return false
	}
	m.width = width
	m.anim = anim{
		app:      t.app,
		interval: marqueeInterval,
		next:     func() bool { return m.step(t) },
		render:   func() { m.target.setText(m.frame(m.width)) },
		restore:  func() { m.target.setText(m.base()) },
	}
	m.start()
	return true
}

// step 重新确认鼠标仍在同一目标后前进一帧；目标失效或一轮播完时结束。
func (m *hoverMarquee) step(t *TUI) bool {
	target, width := t.marqueeTargetAt(m.x, m.y)
	if target != m.target || !m.fits(width) {
		return m.drop(t)
	}
	m.width = width
	// 一轮播完只停在原文，不解除会话：t.hoverMarquee 留作“这一行已经播过”的标记，
	// 这样指针在同一行内移动不会重播，离开该行时再由 stopMarquee 清除。
	return m.advance()
}

// drop 在目标失效时解除会话；anim 随后会把原文画回旧节点。
func (m *hoverMarquee) drop(t *TUI) bool {
	if t.hoverMarquee == m {
		t.hoverMarquee = nil
	}
	return false
}

// marqueeWidth 返回树列表里层级为 level 的节点可用的文本宽度。
// 树关闭了 graphics，节点按 tview 默认缩进，每深一层少 2 列。
func marqueeWidth(tree *treeView, level int) int {
	if tree == nil {
		return 0
	}
	_, _, width, _ := tree.GetInnerRect()
	return width - (level-1)*2
}

// marqueeNodeAt 返回树列表内坐标对应的节点和层级；不在列表内或行越界时返回 nil。
func marqueeNodeAt(tree *treeView, x, y int) (*tview.TreeNode, int) {
	if tree == nil {
		return nil, 0
	}
	innerX, innerY, width, height := tree.GetInnerRect()
	if x < innerX || x >= innerX+width || y < innerY || y >= innerY+height {
		return nil, 0
	}
	root := tree.GetRoot()
	if root == nil {
		return nil, 0
	}
	row := tree.GetScrollOffset() + y - innerY
	if row < 0 {
		return nil, 0
	}
	return visibleNode(root, row)
}

// visibleNode 返回树中第 row 个可见节点及其层级。
// root 本身不显示（SetTopLevel(1)），所以从它的子节点开始按层级 1 计数；
// 行越界时返回 nil。
func visibleNode(root *tview.TreeNode, row int) (*tview.TreeNode, int) {
	var found *tview.TreeNode
	var level int

	var walk func(node *tview.TreeNode, depth int) bool
	walk = func(node *tview.TreeNode, depth int) bool {
		if row == 0 {
			found, level = node, depth
			return false
		}
		row--
		if !node.IsExpanded() {
			return true
		}
		for _, child := range node.GetChildren() {
			if !walk(child, depth+1) {
				return false
			}
		}
		return true
	}

	for _, node := range root.GetChildren() {
		if !walk(node, 1) {
			break
		}
	}
	return found, level
}

// MARK: fading

// fadingAlpha 是行尾渐隐的不透明度阶梯（由亮到暗）。
var fadingAlpha = []float64{0.80, 0.58, 0.38, 0.20}

// fading 给屏幕 (x, y) 起宽 width 列的单行文本右边缘叠加渐隐压暗；
// 颜色按每个格子的实际前景向实际背景混合，在普通底色、聚焦底色和选中底色上都自然过渡。
func fading(screen tcell.Screen, x, y, width int, defaultBg tcell.Color) {
	fadeCols := min(len(fadingAlpha), width/2)
	if fadeCols == 0 {
		return
	}
	fade := fadingAlpha[len(fadingAlpha)-fadeCols:]
	fadeStart := x + width - fadeCols

	for col := x; col < x+width; {
		mainc, combc, style, cellWidth := screen.GetContent(col, y)
		step := max(cellWidth, 1)
		if right := col + step - 1; right >= fadeStart && mainc != 0 && mainc != ' ' {
			fg, bg, _ := style.Decompose()
			if fg == tcell.ColorDefault || fg == tcell.ColorNone {
				fg = colorText.cell
			}
			if bg == tcell.ColorDefault || bg == tcell.ColorNone {
				bg = defaultBg
			}
			idx := min(right-fadeStart, len(fade)-1)
			fr, fgC, fb := fg.RGB()
			br, bgC, bb := bg.RGB()
			if fr >= 0 && br >= 0 {
				alpha := fade[idx]
				r := int32(math.Round(float64(br) + (float64(fr)-float64(br))*alpha))
				g := int32(math.Round(float64(bgC) + (float64(fgC)-float64(bgC))*alpha))
				b := int32(math.Round(float64(bb) + (float64(fb)-float64(bb))*alpha))
				fg = tcell.NewRGBColor(r, g, b)
			}
			screen.SetContent(col, y, mainc, combc, style.Foreground(fg))
		}
		col += step
	}
}
