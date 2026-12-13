package tui

import (
	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: diff view

// diffView 在 TextView 之上增加鼠标悬停和拖拽选择时的整行高亮。
// hover 是逻辑行号，-1 表示当前没有高亮；anchor 为 -1 表示没有选择。
type diffView struct {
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

func newDiffView() *diffView {
	text := newTextView()
	text.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false)
	return &diffView{
		textView:     text,
		hover:        -1,
		hoverEnabled: true,
		anchor:       -1,
		cursor:       -1,
	}
}

// Draw 在 TextView 画完文本后叠加悬停和选中行的背景，保留每行原有的前景色和属性。
// 命中缓存时先走 DrawForSubclass 触发外部 DrawFunc（同步宽度），内容区直接从缓存画回。
// 高亮必须在 cache.draw 之后叠加：缓存只存 TextView 的原始输出，key 里因此不含 hover 和 selection。
func (v *diffView) Draw(screen tcell.Screen) {
	v.TextView.DrawForSubclass(screen, v.TextView)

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

// MouseHandler 处理悬停、按下选中、拖拽扩展和抬起结束。
// 只有行号或选择范围变化时消费事件，让 tview 重绘一次。
func (v *diffView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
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
func (v *diffView) SetHoverEnabled(enabled bool) {
	v.hoverEnabled = enabled
	if !enabled {
		v.hover = -1
	}
}

// SetText 更新纯文本内容；错误提示、占位文案等非 diff 文本使用它。
// 旧的结构、高亮和选择不能沿用到新内容。
func (v *diffView) SetText(text string) *diffView {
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
func (v *diffView) SetDiff(diff core.Diff) *diffView {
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
func (v *diffView) SetReference(reference any) {
	v.reference = reference
}

// GetReference 返回 SetReference 挂载的数据。
func (v *diffView) GetReference() any {
	return v.reference
}

// SelectedText 返回选中行整理后的新旧两段文本；没有选择或选区里没有 diff 内容时为空串。
func (v *diffView) SelectedText() string {
	start, end := v.selectionRange()
	if start < 0 {
		return ""
	}
	return v.diff.TextForRows(start, end)
}

// SelectedLines 返回选中范围内的改动行；没有选择或只选中上下文时为空。
func (v *diffView) SelectedLines() []core.LineRef {
	start, end := v.selectionRange()
	if start < 0 {
		return nil
	}
	return v.diff.LinesForRows(start, end)
}

// resetInteraction 清除悬停和选区。
func (v *diffView) resetInteraction() {
	v.hover = -1
	v.clearSelection()
}

// buildHunks 根据 diff.Blocks 标记每一行所属的 hunk。
func (v *diffView) buildHunks() {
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
func (v *diffView) selectAt(posX, posY int) bool {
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
func (v *diffView) hoverAt(posX, posY int) bool {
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
func (v *diffView) lineAt(posX, posY int) int {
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
func (v *diffView) dragLineAt(posY int) int {
	if len(v.hunkAt) == 0 {
		return -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	offset, _ := v.GetScrollOffset()
	line := offset + posY - innerY
	return min(max(line, 0), len(v.hunkAt)-1)
}

// hunkIndexAtLine 返回行号所属 hunk 的下标；越界或不属于任何 hunk 时返回 -1。
func (v *diffView) hunkIndexAtLine(line int) int {
	if line < 0 || line >= len(v.hunkAt) {
		return -1
	}
	return v.hunkAt[line]
}

// hunkAtLine 返回行号所属的 hunk；不属于任何 hunk 时返回 nil。
func (v *diffView) hunkAtLine(line int) *core.Block {
	index := v.hunkIndexAtLine(line)
	if index < 0 {
		return nil
	}
	return &v.diff.Blocks[index]
}

// isHunkHeader 判断行号是否落在 hunk 标题块（上下分隔线和 @@ 标题）内。
func (v *diffView) isHunkHeader(line int) bool {
	hunk := v.hunkAtLine(line)
	return hunk != nil && line >= hunk.HeaderStart && line < hunk.HeaderEnd
}

// jumpChange 跳到相对当前行所在改动块的下（delta=1）或上（delta=-1）一个改动块，
// 选中它的首个改动行并放在视口顶部下方 hunkJumpPadding 行处；没有可跳的改动时不动。
func (v *diffView) jumpChange(delta int) {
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
func (v *diffView) currentLine() int {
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
func (v *diffView) changeStartLines() []int {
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
func (v *diffView) toggleHunk(hunk *core.Block) {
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
func (v *diffView) clearSelection() {
	v.anchor = -1
	v.cursor = -1
	v.dragging = false
}

// selectionRange 返回当前选择的逻辑行范围，两端都包含；没有选择时返回 -1, -1。
func (v *diffView) selectionRange() (int, int) {
	if v.anchor < 0 || v.cursor < 0 {
		return -1, -1
	}
	if v.anchor <= v.cursor {
		return v.anchor, v.cursor
	}
	return v.cursor, v.anchor
}
