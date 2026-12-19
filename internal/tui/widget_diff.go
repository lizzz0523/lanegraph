package tui

import (
	"math"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

// MARK: diff view

// diffView 组合 textDiffView 和 imageDiffView，按当前 diff 是否有可预览图片切换子视图，
// 对外保持单个 tview.Primitive，避免文本与图片渲染逻辑混杂。
type diffView struct {
	*textDiffView

	image *imageDiffView
}

func newDiffView() *diffView {
	return &diffView{
		textDiffView: newTextDiffView(),
		image:        newImageDiffView(),
	}
}

// Draw 先走 DrawForSubclass 触发外部 DrawFunc（同步宽度），再把内容绘制委托给当前激活的子视图。
func (v *diffView) Draw(screen tcell.Screen) {
	v.TextView.DrawForSubclass(screen, v.TextView)

	if v.image.Active() {
		x, y, width, height := v.GetInnerRect()
		v.image.SetRect(x, y, width, height)
		v.image.SetBackgroundColor(v.GetBackgroundColor())
		if v.image.drawContent(screen) {
			return
		}
	}
	v.textDiffView.drawContent(screen)
}

// MouseHandler 将鼠标事件分发给当前激活的子视图，并把焦点与拖拽捕获统一归到 diffView 本身。
func (v *diffView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	textHandler := v.textDiffView.MouseHandler()
	imageHandler := v.image.MouseHandler()
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		redirectFocus := func(p tview.Primitive) {
			setFocus(v)
		}
		if v.showingImage() {
			consumed, _ = imageHandler(action, event, redirectFocus)
			return consumed, nil
		}
		consumed, capture = textHandler(action, event, redirectFocus)
		if capture == v.textDiffView {
			capture = v
		}
		return consumed, capture
	}
}

// SetImageStore 绑定图片存储供图片对比子视图使用。
func (v *diffView) SetImageStore(store *imageStore) *diffView {
	v.image.SetImageStore(store)
	return v
}

// SetText 更新纯文本内容并清空图片对比状态。
func (v *diffView) SetText(text string) *diffView {
	v.textDiffView.SetText(text)
	v.image.SetPanes(nil)
	return v
}

// SetDiff 更新结构化 diff；文本侧与图片侧各自决定是否保留缓存和交互状态。
func (v *diffView) SetDiff(diff core.Diff) *diffView {
	v.textDiffView.SetDiff(diff)
	v.image.SetPanes(buildImagePanes(diff.Image))
	return v
}

// SelectedText 在图片预览模式下返回空串，其余转发给文本子视图。
func (v *diffView) SelectedText() string {
	if v.showingImage() {
		return ""
	}
	return v.textDiffView.SelectedText()
}

// SelectedLines 在图片预览模式下返回 nil，其余转发给文本子视图。
func (v *diffView) SelectedLines() []core.LineRef {
	if v.showingImage() {
		return nil
	}
	return v.textDiffView.SelectedLines()
}

// jumpChange 在图片预览模式下忽略，其余转发给文本子视图。
func (v *diffView) jumpChange(delta int) {
	if v.showingImage() {
		return
	}
	v.textDiffView.jumpChange(delta)
}

// showingImage 表示当前实际渲染的是图片视图而非文本回退。
func (v *diffView) showingImage() bool {
	if !v.image.Active() {
		return false
	}
	_, _, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return true
	}
	return v.image.fits(width, height)
}

// MARK: text diff view

// textDiffView 在 TextView 之上增加鼠标悬停、拖拽选择和 hunk 跳转。
// hover 是逻辑行号，-1 表示当前没有高亮；anchor 为 -1 表示没有选择。
type textDiffView struct {
	*textView

	hover        int
	hoverEnabled bool

	anchor   int  // 选择起点
	cursor   int  // 选择终点
	dragging bool // 是否正在按住左键拖拽

	diff   core.Diff
	hunkAt []int // 行号 -> diff.Blocks 下标，-1 表示不属于任何 hunk

	reference any // 调用方挂载的任意数据，控件本身不解释含义

	cache cellCache[diffCacheKey] // 内容区缓存，SetText 时清空
}

// diffCacheKey 标识一次内容区绘制；背景随面板聚焦切换，因此也纳入 key。
type diffCacheKey struct {
	top, left           int
	x, y, width, height int
	backgroundColor     tcell.Color
}

// hunkJumpPadding 是跳转后第一个改动行距离视口顶部的行数。
// 默认 3 行上下文时，改动行上方正好是 3 行 hunk 标题（上下分隔线和 @@ 行）
// 加 3 行上下文，hunk 标题的上分隔线因此停在视口第一行。
const hunkJumpPadding = 6

func newTextDiffView() *textDiffView {
	text := newTextView()
	text.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false)
	return &textDiffView{
		textView:     text,
		hover:        -1,
		hoverEnabled: true,
		anchor:       -1,
		cursor:       -1,
	}
}

// Draw 在 TextView 画完文本后叠加悬停和选中行的背景，保留每行原有的前景色和属性。
func (v *textDiffView) Draw(screen tcell.Screen) {
	v.TextView.DrawForSubclass(screen, v.TextView)
	v.drawContent(screen)
}

// MouseHandler 处理悬停、按下选中、拖拽扩展和抬起结束。
// 只有行号或选择范围变化时消费事件，让 tview 重绘一次。
func (v *textDiffView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	next := v.textView.MouseHandler()
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		switch action {
		case tview.MouseLeftDown:
			posX, posY := event.Position()
			if v.InInnerRect(posX, posY) {
				setFocus(v)
				if v.selectAt(posX, posY) {
					return true, v
				}
				return true, nil
			}
		case tview.MouseMove:
			posX, posY := event.Position()
			if v.dragging {
				if event.Buttons()&tcell.ButtonPrimary == 0 {
					v.dragging = false
				} else {
					changed := false
					if line := v.dragLineAt(posY); line >= 0 && line != v.cursor {
						v.cursor = line
						changed = true
					}
					if v.hoverEnabled && v.hoverAt(posX, posY) {
						changed = true
					}
					// 拖拽期间持续捕获鼠标，指针移出面板后仍能扩展选择和收到抬起事件。
					return changed, v
				}
			}
			if v.hoverEnabled && v.hoverAt(posX, posY) {
				return true, nil
			}
		case tview.MouseLeftUp:
			if v.dragging {
				v.dragging = false
				_, posY := event.Position()
				if line := v.dragLineAt(posY); line >= 0 && line != v.cursor {
					v.cursor = line
					return true, nil
				}
			}
		case tview.MouseScrollUp, tview.MouseScrollDown, tview.MouseScrollLeft, tview.MouseScrollRight:
			v.hover = -1
		}
		return next(action, event, setFocus)
	}
}

// SetHoverEnabled 控制鼠标悬停是否高亮整行。
func (v *textDiffView) SetHoverEnabled(enabled bool) {
	v.hoverEnabled = enabled
	if !enabled {
		v.hover = -1
	}
}

// SetText 更新纯文本内容；错误提示、占位文案等非 diff 文本使用它。
// 旧的结构、高亮和选择不能沿用到新内容。
func (v *textDiffView) SetText(text string) *textDiffView {
	v.TextView.SetText(text)
	v.diff = core.Diff{}
	v.hunkAt = nil
	v.cache.reset()
	v.resetInteraction()
	return v
}

// SetDiff 更新结构化 diff；diff.Text 必须是已经转成 tview 文本的内容。
// 文本没有变化时保留滚动、悬停和选区：notify 定时刷新会重复请求同一个文件，
// 内容没变时不应把用户跳转或拖选的位置清掉。
func (v *textDiffView) SetDiff(diff core.Diff) *textDiffView {
	if v.diff.Text != "" && v.diff.Text == diff.Text {
		// 内容一致，只需刷新结构；缓存、悬停和选区都仍然有效。
		v.diff = diff
		v.buildHunks()
		return v
	}
	v.TextView.SetText(diff.Text)
	v.diff = diff
	v.cache.reset()
	v.resetInteraction()
	v.buildHunks()
	return v
}

// SetReference 挂载调用方的数据；用法与 tview.TreeNode.SetReference 一致。
func (v *textDiffView) SetReference(reference any) {
	v.reference = reference
}

// GetReference 返回 SetReference 挂载的数据。
func (v *textDiffView) GetReference() any {
	return v.reference
}

// SelectedText 返回选中行整理后的新旧两段文本；没有选择或选区里没有 diff 内容时为空串。
func (v *textDiffView) SelectedText() string {
	start, end := v.selectionRange()
	if start < 0 {
		return ""
	}
	return v.diff.TextForRows(start, end)
}

// SelectedLines 返回选中范围内的改动行；没有选择或只选中上下文时为空。
func (v *textDiffView) SelectedLines() []core.LineRef {
	start, end := v.selectionRange()
	if start < 0 {
		return nil
	}
	return v.diff.LinesForRows(start, end)
}

// drawContent 使用 cellCache 绘制 TextView 内容区，并在其上叠加悬停和选区背景。
// 高亮必须在 cache.draw 之后叠加：缓存只存 TextView 的原始输出，key 里因此不含 hover 和 selection。
func (v *textDiffView) drawContent(screen tcell.Screen) {
	v.cache.next()

	top, left := v.GetScrollOffset()
	x, y, width, height := v.GetInnerRect()
	key := diffCacheKey{top: top, left: left, x: x, y: y, width: width, height: height, backgroundColor: v.GetBackgroundColor()}
	v.cache.draw(screen, key, x, y, width, height, func() diffCacheKey {
		v.TextView.Draw(screen)
		key.top, key.left = v.GetScrollOffset()
		return key
	})

	selectionStart, selectionEnd := v.selectionRange()
	if selectionStart < 0 && v.hover < 0 {
		return
	}
	for row := y; row < y+height; row++ {
		line := key.top + row - y
		selected := selectionStart >= 0 && line >= selectionStart && line <= selectionEnd && !v.isHunkHeader(line)
		if !selected && line != v.hover {
			continue
		}
		for column := x; column < x+width; column++ {
			mainc, combc, style, _ := screen.GetContent(column, row)
			screen.SetContent(column, row, mainc, combc, style.Background(colorSelection.cell))
		}
	}
}

// resetInteraction 清除悬停和选区。
func (v *textDiffView) resetInteraction() {
	v.hover = -1
	v.clearSelection()
}

// buildHunks 根据 diff.Blocks 标记每一行所属的 hunk。
func (v *textDiffView) buildHunks() {
	v.hunkAt = make([]int, len(v.diff.Rows))
	for line := range v.hunkAt {
		v.hunkAt[line] = -1
	}
	for index, block := range v.diff.Blocks {
		start := max(block.HeaderStart, 0)
		end := min(block.ContentEnd, len(v.hunkAt))
		for line := start; line < end; line++ {
			v.hunkAt[line] = index
		}
	}
}

// selectAt 处理左键按下：内容行开始拖拽，标题块切换整块选中，其它区域清除选择。
// 返回 true 表示开始拖拽，需要捕获后续鼠标事件。
func (v *textDiffView) selectAt(posX, posY int) bool {
	line := v.lineAt(posX, posY)
	if line < 0 {
		v.clearSelection()
		return false
	}
	hunk := v.hunkAtLine(line)
	switch {
	case hunk == nil:
		v.clearSelection()
		return false
	case line >= hunk.HeaderStart && line < hunk.HeaderEnd:
		v.toggleHunk(hunk)
		return false
	case line >= hunk.ContentStart && line < hunk.ContentEnd:
		v.anchor = line
		v.cursor = line
		v.dragging = true
		v.hover = line
		return true
	default:
		v.clearSelection()
		return false
	}
}

// hoverAt 按鼠标位置更新悬停行；hunk 标题块和分隔线不参与悬停。返回是否发生变化。
func (v *textDiffView) hoverAt(posX, posY int) bool {
	line := v.lineAt(posX, posY)
	if v.isHunkHeader(line) {
		line = -1
	}
	if line == v.hover {
		return false
	}
	v.hover = line
	return true
}

// lineAt 返回鼠标位置对应的逻辑行号；不在内容区或行号越界时返回 -1。
func (v *textDiffView) lineAt(posX, posY int) int {
	if !v.InInnerRect(posX, posY) {
		return -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	offset, _ := v.GetScrollOffset()
	line := offset + posY - innerY
	if line < 0 || line >= len(v.hunkAt) {
		return -1
	}
	return line
}

// dragLineAt 返回拖拽时鼠标位置对应的逻辑行号，拖出内容区时截断到首行或末行。
func (v *textDiffView) dragLineAt(posY int) int {
	if len(v.hunkAt) == 0 {
		return -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	offset, _ := v.GetScrollOffset()
	line := offset + posY - innerY
	return min(max(line, 0), len(v.hunkAt)-1)
}

// hunkIndexAtLine 返回行号所属 hunk 的下标；越界或不属于任何 hunk 时返回 -1。
func (v *textDiffView) hunkIndexAtLine(line int) int {
	if line < 0 || line >= len(v.hunkAt) {
		return -1
	}
	return v.hunkAt[line]
}

// hunkAtLine 返回行号所属的 hunk；不属于任何 hunk 时返回 nil。
func (v *textDiffView) hunkAtLine(line int) *core.Block {
	index := v.hunkIndexAtLine(line)
	if index < 0 {
		return nil
	}
	return &v.diff.Blocks[index]
}

// isHunkHeader 判断行号是否落在 hunk 标题块（上下分隔线和 @@ 标题）内。
func (v *textDiffView) isHunkHeader(line int) bool {
	hunk := v.hunkAtLine(line)
	return hunk != nil && line >= hunk.HeaderStart && line < hunk.HeaderEnd
}

// jumpChange 跳到相对当前行所在改动块的下（delta=1）或上（delta=-1）一个改动块，
// 选中它的首个改动行并放在视口顶部下方 hunkJumpPadding 行处；没有可跳的改动时不动。
func (v *textDiffView) jumpChange(delta int) {
	starts := v.changeStartLines()
	if len(starts) == 0 {
		return
	}
	line := v.currentLine()
	index := -1
	for i, start := range starts {
		if start > line {
			break
		}
		index = i
	}
	target := index + delta
	if target < 0 || target >= len(starts) {
		return
	}
	targetLine := starts[target]
	// 跳转后旧位置不再可见，清掉悬停并把目标改动块的首行设为单行选区：
	// 下一次跳转从这一行继续，空格 / d / y 也直接作用在它上面。
	v.hover = -1
	v.anchor = targetLine
	v.cursor = targetLine
	v.dragging = false
	v.ScrollTo(max(targetLine-hunkJumpPadding, 0), 0)
}

// currentLine 返回跳转定位用的当前行：优先鼠标悬停行，其次选区终点，
// 最后回退到视口顶部行。
func (v *textDiffView) currentLine() int {
	if v.hover >= 0 {
		return v.hover
	}
	if start, end := v.selectionRange(); start >= 0 {
		return end
	}
	line, _ := v.GetScrollOffset()
	// TextView 首次绘制前 lineOffset 是 -1，这里按顶部处理。
	return max(line, 0)
}

// changeStartLines 返回每个改动块首个改动行的行号。
// 改动块是连续的改动行，被上下文行隔开就算新的一块。
func (v *textDiffView) changeStartLines() []int {
	var starts []int
	previous := false
	for line, row := range v.diff.Rows {
		if row.WrapOf != -1 {
			continue
		}
		change := (row.HasOld || row.HasNew) && !(row.HasOld && row.HasNew && row.Old == row.New)
		if change && !previous {
			starts = append(starts, line)
		}
		previous = change
	}
	return starts
}

// toggleHunk 点击标题块时整块选中 hunk：已经正好选中该 hunk 时清除，否则改为选中全部内容行。
func (v *textDiffView) toggleHunk(hunk *core.Block) {
	if hunk.ContentStart >= hunk.ContentEnd {
		v.clearSelection()
		return
	}
	selectionStart, selectionEnd := v.selectionRange()
	if selectionStart == hunk.ContentStart && selectionEnd == hunk.ContentEnd-1 {
		v.clearSelection()
		return
	}
	v.anchor = hunk.ContentStart
	v.cursor = hunk.ContentEnd - 1
	v.dragging = false
}

// clearSelection 清除当前选择。
func (v *textDiffView) clearSelection() {
	v.anchor = -1
	v.cursor = -1
	v.dragging = false
}

// selectionRange 返回当前选择的逻辑行范围，两端都包含；没有选择时返回 -1, -1。
func (v *textDiffView) selectionRange() (int, int) {
	if v.anchor < 0 || v.cursor < 0 {
		return -1, -1
	}
	if v.anchor <= v.cursor {
		return v.anchor, v.cursor
	}
	return v.cursor, v.anchor
}

// MARK: image diff view

const (
	// imagePlaceholder 是 Kitty Graphics Protocol 的 Unicode 占位符字符（U+10EEEE）。
	imagePlaceholder rune = '\U0010EEEE'

	imageSideBySideMinWidth = 60 // 双图左右并排的最小宽度
	imageStackedMinHeight   = 12 // 窄屏时允许上下堆叠的最小高度
	imageMinCols            = 4  // 单图槽位最小宽度
	imageMinRows            = 2  // 单图最小可见行数
)

// imageDiacritics 是 Kitty Graphics Protocol rowcolumn-diacritics 前 129 项（0x0305..0x082D）。
// 第 0 列显式写入 [row, col=0]，后续列省略组合符以按规范继承行号并递增列号。
var imageDiacritics = [...]rune{
	0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F, 0x0346, 0x034A,
	0x034B, 0x034C, 0x0350, 0x0351, 0x0352, 0x0357, 0x035B, 0x0363, 0x0364, 0x0365,
	0x0366, 0x0367, 0x0368, 0x0369, 0x036A, 0x036B, 0x036C, 0x036D, 0x036E, 0x036F,
	0x0483, 0x0484, 0x0485, 0x0486, 0x0487, 0x0592, 0x0593, 0x0594, 0x0595, 0x0597,
	0x0598, 0x0599, 0x059C, 0x059D, 0x059E, 0x059F, 0x05A0, 0x05A1, 0x05A8, 0x05A9,
	0x05AB, 0x05AC, 0x05AF, 0x05C4, 0x0610, 0x0611, 0x0612, 0x0613, 0x0614, 0x0615,
	0x0616, 0x0617, 0x0657, 0x0658, 0x0659, 0x065A, 0x065B, 0x065D, 0x065E, 0x06D6,
	0x06D7, 0x06D8, 0x06D9, 0x06DA, 0x06DB, 0x06DC, 0x06DF, 0x06E0, 0x06E1, 0x06E2,
	0x06E4, 0x06E7, 0x06E8, 0x06EB, 0x06EC, 0x0730, 0x0732, 0x0733, 0x0735, 0x0736,
	0x073A, 0x073D, 0x073F, 0x0740, 0x0741, 0x0743, 0x0745, 0x0747, 0x0749, 0x074A,
	0x07EB, 0x07EC, 0x07ED, 0x07EE, 0x07EF, 0x07F0, 0x07F1, 0x07F3, 0x0816, 0x0817,
	0x0818, 0x0819, 0x081B, 0x081C, 0x081D, 0x081E, 0x081F, 0x0820, 0x0821, 0x0822,
	0x0823, 0x0825, 0x0826, 0x0827, 0x0829, 0x082A, 0x082B, 0x082C, 0x082D,
}

type imageSlot struct {
	x, y, width, height int
	pane                imagePane
}

type imageSeparator struct {
	vertical bool
	pos      int // vertical 为 true 时为列 x，否则为行 y
	start    int
	length   int
}

// imageDiffView 是独立的图片对比视图，负责 1/2 槽位布局、标题栏以及 KGP Unicode 占位符绘制。
type imageDiffView struct {
	*tview.Box
	store *imageStore
	panes []imagePane
}

func newImageDiffView() *imageDiffView {
	return &imageDiffView{
		Box: tview.NewBox(),
	}
}

// Draw 绘制背景后委托 drawContent 渲染图片槽位，保证 imageDiffView 作为独立 tview.Primitive 自洽。
func (v *imageDiffView) Draw(screen tcell.Screen) {
	v.Box.DrawForSubclass(screen, v)
	v.drawContent(screen)
}

// MouseHandler 仅在左键点击内框时请求聚焦，不参与行悬停或拖拽选区。
func (v *imageDiffView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		if action == tview.MouseLeftDown {
			posX, posY := event.Position()
			if v.InInnerRect(posX, posY) {
				setFocus(v)
				return true, nil
			}
		}
		return false, nil
	}
}

// SetImageStore 绑定提供终端单元格尺寸与图片显存管理的 imageStore。
func (v *imageDiffView) SetImageStore(store *imageStore) *imageDiffView {
	v.store = store
	return v
}

// SetPanes 更新待展示的纯展示图片条目。
func (v *imageDiffView) SetPanes(panes []imagePane) *imageDiffView {
	v.panes = panes
	return v
}

// Active 判断当前是否具备图片预览条件（全部槽位图片均已准备就绪）。
func (v *imageDiffView) Active() bool {
	if v.store == nil || !v.store.Enabled() || len(v.panes) == 0 {
		return false
	}
	for _, pane := range v.panes {
		if !v.store.Has(pane.key) {
			return false
		}
	}
	return true
}

// fits 判断给定视口尺寸是否足以容纳全部图片槽位。
func (v *imageDiffView) fits(width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	slots, _ := layoutImageSlots(0, 0, width, height, v.panes)
	if len(slots) == 0 {
		return false
	}
	for _, slot := range slots {
		if slot.width < imageMinCols || slot.height-2 < imageMinRows {
			return false
		}
	}
	return true
}

// drawContent 在当前内框内绘制槽位标题、分隔线和占位符；尺寸不足或放置未就绪时返回 false。
// 必须先校验全部槽位再调用 EnsurePlacement，避免部分失败时向终端泄漏未展示的图片上传。
func (v *imageDiffView) drawContent(screen tcell.Screen) bool {
	x, y, width, height := v.GetInnerRect()
	if !v.Active() || width <= 0 || height <= 0 {
		return false
	}
	slots, sep := layoutImageSlots(x, y, width, height, v.panes)
	if len(slots) == 0 {
		return false
	}

	type placedSlot struct {
		slot imageSlot
		id   uint32
		cols int
		rows int
	}

	cellW, cellH := v.store.CellSize()
	placed := make([]placedSlot, 0, len(slots))
	for _, slot := range slots {
		availRows := slot.height - 2
		if slot.width < imageMinCols || availRows < imageMinRows {
			return false
		}
		cols, rows := fitImageCells(slot.pane.width, slot.pane.height, slot.width, availRows, cellW, cellH)
		if cols <= 0 || rows <= 0 || !v.store.Has(slot.pane.key) {
			return false
		}
		placed = append(placed, placedSlot{slot: slot, cols: cols, rows: rows})
	}
	for i := range placed {
		id, ok := v.store.EnsurePlacement(placed[i].slot.pane.key, placed[i].cols, placed[i].rows)
		if !ok {
			return false
		}
		placed[i].id = id
	}

	bg := v.GetBackgroundColor()
	clearStyle := tcell.StyleDefault.Background(bg)
	for row := y; row < y+height; row++ {
		for col := x; col < x+width; col++ {
			screen.SetContent(col, row, ' ', nil, clearStyle)
		}
	}

	if sep != nil {
		sepStyle := tcell.StyleDefault.Foreground(colorSubtle.cell).Background(bg)
		if sep.vertical {
			for row := sep.start; row < sep.start+sep.length; row++ {
				screen.SetContent(sep.pos, row, '│', nil, sepStyle)
			}
		} else {
			for col := sep.start; col < sep.start+sep.length; col++ {
				screen.SetContent(col, sep.pos, '─', nil, sepStyle)
			}
		}
	}

	for _, p := range placed {
		drawImageHeader(screen, p.slot, bg)
		imgX := p.slot.x + (p.slot.width-p.cols)/2
		imgY := p.slot.y + 2
		drawImagePlaceholder(screen, imgX, imgY, p.cols, p.rows, p.id, bg)
	}
	return true
}

// layoutImageSlots 计算 1 或 2 个图片槽位与分隔线；双图默认左右并排，
// 仅在窄屏且高度足够时切换为上下堆叠。
func layoutImageSlots(x, y, width, height int, panes []imagePane) ([]imageSlot, *imageSeparator) {
	if width <= 0 || height <= 0 {
		return nil, nil
	}
	switch len(panes) {
	case 1:
		return []imageSlot{{x: x, y: y, width: width, height: height, pane: panes[0]}}, nil
	case 2:
		if width >= imageSideBySideMinWidth || height < imageStackedMinHeight {
			leftW := (width - 3) / 2
			rightW := width - 3 - leftW
			return []imageSlot{
				{x: x, y: y, width: leftW, height: height, pane: panes[0]},
				{x: x + leftW + 3, y: y, width: rightW, height: height, pane: panes[1]},
			}, &imageSeparator{vertical: true, pos: x + leftW + 1, start: y, length: height}
		}
		topH := (height - 1) / 2
		botH := height - 1 - topH
		return []imageSlot{
			{x: x, y: y, width: width, height: topH, pane: panes[0]},
			{x: x, y: y + topH + 1, width: width, height: botH, pane: panes[1]},
		}, &imageSeparator{vertical: false, pos: y + topH, start: x, length: width}
	default:
		return nil, nil
	}
}

// fitImageCells 按单元格像素比例将 imgW×imgH 等比缩放到 maxCols×maxRows 内（不放大超过 1:1）。
func fitImageCells(imgW, imgH, maxCols, maxRows int, cellW, cellH float64) (int, int) {
	if imgW <= 0 || imgH <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	if cellW <= 0 {
		cellW = defaultCellWidth
	}
	if cellH <= 0 {
		cellH = defaultCellHeight
	}
	maxRows = min(maxRows, len(imageDiacritics))
	boxPxW := float64(maxCols) * cellW
	boxPxH := float64(maxRows) * cellH
	scale := min(boxPxW/float64(imgW), boxPxH/float64(imgH), 1.0)
	cols := min(max(int(math.Round(float64(imgW)*scale/cellW)), 1), maxCols)
	rows := min(max(int(math.Round(float64(imgH)*scale/cellH)), 1), maxRows)
	return cols, rows
}

// imageIDColor 把 24-bit imageID 编码为 tcell RGB 前景色。
func imageIDColor(id uint32) tcell.Color {
	return tcell.NewRGBColor(
		int32((id>>16)&0xff),
		int32((id>>8)&0xff),
		int32(id&0xff),
	)
}

// drawImageHeader 在槽位顶部绘制加粗标签与静音色元信息。
func drawImageHeader(screen tcell.Screen, slot imageSlot, bg tcell.Color) {
	if slot.width <= 0 || slot.height <= 0 {
		return
	}
	labelStyle := tcell.StyleDefault.Foreground(slot.pane.labelColor).Background(bg).Bold(true)
	metaStyle := tcell.StyleDefault.Foreground(colorMuted.cell).Background(bg)

	col := slot.x
	limit := slot.x + slot.width
	writeRunes := func(text string, style tcell.Style) {
		for _, r := range text {
			w := runewidth.RuneWidth(r)
			if w <= 0 {
				w = 1
			}
			if col+w > limit {
				break
			}
			screen.SetContent(col, slot.y, r, nil, style)
			col += w
		}
	}
	writeRunes(slot.pane.label, labelStyle)
	if slot.pane.meta != "" {
		writeRunes(" · "+slot.pane.meta, metaStyle)
	}
}

// drawImagePlaceholder 在 (x, y) 处写入 cols×rows 的 KGP Unicode 占位符网格。
// 每行第 0 列显式携带 [row, col=0] 组合符，其余列省略组合符以继承行号并递增列号。
func drawImagePlaceholder(screen tcell.Screen, x, y, cols, rows int, id uint32, bg tcell.Color) {
	if cols <= 0 || rows <= 0 || id == 0 {
		return
	}
	rows = min(rows, len(imageDiacritics))
	style := tcell.StyleDefault.Foreground(imageIDColor(id)).Background(bg)
	for r := 0; r < rows; r++ {
		screen.SetContent(x, y+r, imagePlaceholder, []rune{imageDiacritics[r], imageDiacritics[0]}, style)
		for c := 1; c < cols; c++ {
			screen.SetContent(x+c, y+r, imagePlaceholder, nil, style)
		}
	}
}
