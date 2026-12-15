package tui

import "strings"

// MARK: palette

// paletteItem 是命令面板中的一个条目；children 非 nil 时表示下一级条目。
type paletteItem struct {
	label      string
	labelStyle func(label string) string // 可选，把纯文本 label 转成带 tview 标记的展示文本
	shortcut   string
	available  func() bool
	children   func() []paletteItem
	execute    func()
}

// paletteEntry 是当前层过滤后的可见条目及其可用状态。
// 可用性在生成快照时求值，视图只负责渲染。
type paletteEntry struct {
	item    paletteItem
	enabled bool
}

type paletteFrame struct {
	items    []paletteItem
	filtered []int
	query    string
	current  int // 当前层 filtered 的下标；没有匹配项时为 -1
}

// paletteActivation 是激活当前条目的结果。
type paletteActivation int

const (
	paletteActivateNone paletteActivation = iota
	paletteActivatePush
	paletteActivateRun
)

// paletteState 是命令面板的业务状态，视图由 TUI 持有的 paletteView 负责。
type paletteState struct {
	stack []paletteFrame
}

func (s *paletteState) top() *paletteFrame {
	return &s.stack[len(s.stack)-1]
}

func (s *paletteState) filterTop() {
	top := s.top()
	query := strings.ToLower(strings.TrimSpace(top.query))
	top.filtered = top.filtered[:0]
	for i, item := range top.items {
		if query == "" || strings.Contains(strings.ToLower(item.label), query) {
			top.filtered = append(top.filtered, i)
		}
	}
}

// setQuery 按当前层级的条目标签过滤，并让选中项回到第一项。
func (s *paletteState) setQuery(query string) {
	top := s.top()
	top.query = query
	s.filterTop()
	top.current = 0
	if len(top.filtered) == 0 {
		top.current = -1
	}
}

func (s *paletteState) query() string {
	return s.top().query
}

// setCurrent 把当前层选中项设为 index；越界时收拢到有效范围。
func (s *paletteState) setCurrent(index int) {
	top := s.top()
	if len(top.filtered) == 0 {
		top.current = -1
		return
	}
	top.current = min(max(index, 0), len(top.filtered)-1)
}

func (s *paletteState) current() int {
	return s.top().current
}

// move 单步移动当前层选中项，首尾循环。
func (s *paletteState) move(delta int) {
	top := s.top()
	if len(top.filtered) == 0 {
		top.current = -1
		return
	}
	index := top.current + delta
	if delta > 0 && index >= len(top.filtered) {
		index = 0
	} else if delta < 0 && index < 0 {
		index = len(top.filtered) - 1
	}
	s.setCurrent(index)
}

// page 按页偏移移动当前层选中项，到达首尾时停在边界不循环。
func (s *paletteState) page(delta int) {
	s.setCurrent(s.top().current + delta)
}

func (s *paletteState) count() int {
	return len(s.top().filtered)
}

func (s *paletteState) depth() int {
	return len(s.stack)
}

// entries 返回当前层过滤后的条目及可用状态快照。
func (s *paletteState) entries() []paletteEntry {
	top := s.top()
	entries := make([]paletteEntry, 0, len(top.filtered))
	for _, index := range top.filtered {
		item := top.items[index]
		entries = append(entries, paletteEntry{
			item:    item,
			enabled: item.available == nil || item.available(),
		})
	}
	return entries
}

// activate 执行当前选中项：不可用或越界时忽略；有下一级则压栈，否则返回待执行回调。
func (s *paletteState) activate() (paletteActivation, func()) {
	top := s.top()
	if top.current < 0 || top.current >= len(top.filtered) {
		return paletteActivateNone, nil
	}
	item := top.items[top.filtered[top.current]]
	if item.available != nil && !item.available() {
		return paletteActivateNone, nil
	}
	if item.children != nil {
		s.push(item.children())
		return paletteActivatePush, nil
	}
	if item.execute == nil {
		return paletteActivateNone, nil
	}
	return paletteActivateRun, item.execute
}

func (s *paletteState) push(items []paletteItem) {
	s.stack = append(s.stack, paletteFrame{items: items})
	s.filterTop()
	s.top().current = 0
	if len(s.top().filtered) == 0 {
		s.top().current = -1
	}
}

// pop 返回上一级并恢复该层搜索文本和选中项；已在第一级时返回 false。
func (s *paletteState) pop() bool {
	if len(s.stack) <= 1 {
		return false
	}
	s.stack = s.stack[:len(s.stack)-1]
	top := s.top()
	if len(top.filtered) == 0 {
		top.current = -1
	} else {
		top.current = min(max(top.current, 0), len(top.filtered)-1)
	}
	return true
}
