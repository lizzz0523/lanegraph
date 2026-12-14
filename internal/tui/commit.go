package tui

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

// MARK: commit

var (
	colorHash  = colorSecondary
	colorDate  = colorMuted
	colorRefs  = colorAccent
	colorStash = colorInfo
)

var laneColors = []themeColor{
	colorSuccess,
	colorSecondary,
	colorInfo,
	colorSpecial,
	colorAccent,
	colorDanger,
}

func laneColor(lane int) themeColor {
	return laneColors[lane%len(laneColors)]
}

// 作者色板与 lane 色板分开，避免作者的字母颜色和左侧 graph 线条混淆。
var authorColors = []themeColor{
	hexColor(0xd99b66),
	hexColor(0x78bed4),
	hexColor(0xb590d4),
	hexColor(0x7ac28e),
	hexColor(0xd48cb4),
	hexColor(0xd4b172),
	hexColor(0x7b9fd8),
	hexColor(0xc4a484),
}

// authorColorMap 按 commit 列表中作者首次出现的顺序分配颜色，
// 保证同一作者在整个列表里颜色一致。
func authorColorMap(commits []core.Commit) map[string]themeColor {
	colors := make(map[string]themeColor, len(commits))
	for _, commit := range commits {
		if _, ok := colors[commit.Author]; ok {
			continue
		}
		colors[commit.Author] = authorColors[len(colors)%len(authorColors)]
	}
	return colors
}

func authorInitial(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "?"
	}
	return string(unicode.ToUpper([]rune(name)[0]))
}

// commitDate 按 ls 的规则显示提交时间：半年内显示时分，否则显示年份。
func commitDate(date, now time.Time) string {
	if date.Before(now) && now.Sub(date) < 31556952*time.Second/2 {
		return date.Format("Jan _2 15:04")
	}
	return date.Format("Jan _2  2006")
}

// stashCommits 把 stash 转成提交行，保持 git stash list 的顺序（最新在前）。
// stash 的 index/untracked parent 不参与 graph，只保留基准提交，避免多出无法汇合的 lane。
func stashCommits(stashes []core.Stash) []core.Commit {
	commits := make([]core.Commit, 0, len(stashes))
	for _, stash := range stashes {
		var parents []string
		if len(stash.Parents) > 0 {
			parents = stash.Parents[:1]
		}
		commits = append(commits, core.Commit{
			Hash:    stash.Hash,
			Parents: parents,
			Refs:    []core.CommitRef{{Label: stash.Name, Stash: true}},
			Author:  stash.Author,
			Date:    stash.Date,
			Subject: stash.Subject,
		})
	}
	return commits
}

// 线从格子上/下边缘进入后的走向
type course uint8

const (
	none course = iota
	straight
	toLeft
	toRight
)

type cell struct {
	up, down         course
	left, right      bool
	vColor, hColor   themeColor
	vDotted, hDotted bool // 线条属于隔着被过滤提交的虚线边
}

// kitty、Ghostty、Rex 会自己绘制私有区（PUA）U+F5D0–U+F60D 的 branch drawing symbols，
// 其中的节点字符带有通向格子边缘的线段，能和相邻的线条连在一起
var branchDrawing = os.Getenv("TERM_PROGRAM") == "ghostty" ||
	os.Getenv("TERM_PROGRAM") == "rex" ||
	os.Getenv("KITTY_WINDOW_ID") != ""

// glyphs 返回 cell 的线条字符和其右侧的连接字符，规则参考 lazygit：横线穿过竖线时竖线优先；
// 边汇入一条已存在的 lane 时用 ┤/├ 表示汇合点，汇合点同时被横线穿过时用 ┼。
// 终端支持 branch drawing symbols 时，弧线的组合改用能画出两段弧线、弧线叠横线的字符；
// 虚线边只有直的竖线和横线有对应字符，弧线和交叉仍用实线字符
func (c cell) glyphs() (line, conn string) {
	conn = " "
	if c.right {
		conn = "─"
		if c.hDotted {
			conn = "╌"
		}
	}
	if branchDrawing {
		switch {
		case c.up == toLeft && c.down == toLeft && c.right:
			return "\uf5e8", conn
		case c.up == toLeft && c.down == toLeft:
			return "\uf5df", conn
		case c.up == toRight && c.down == toRight && c.left:
			return "\uf5e9", conn
		case c.up == toRight && c.down == toRight:
			return "\uf5dc", conn
		case c.up == straight && c.down == toLeft && !c.right:
			return "\uf5de", conn
		case c.up == straight && c.down == toRight && !c.left:
			return "\uf5db", conn
		case c.up == toLeft && c.down == none && c.right:
			return "\uf5e3", conn
		case c.up == toRight && c.down == none && c.left:
			return "\uf5e4", conn
		case c.up == none && c.down == toLeft && c.right:
			return "\uf5e0", conn
		case c.up == none && c.down == toRight && c.left:
			return "\uf5e1", conn
		}
	}
	up, down := c.up != none, c.down != none
	joined := c.up > straight || c.down > straight
	switch {
	case up && down && c.left && c.right && joined:
		return "┼", conn
	case up && down && c.left && !c.right:
		return "┤", conn
	case up && down && c.right && !c.left:
		return "├", conn
	case up && down && c.vDotted:
		return "╎", conn
	case up && down:
		return "│", conn
	case up && c.left && c.right:
		return "┴", conn
	case up && c.left:
		return "╯", conn
	case up && c.right:
		return "╰", conn
	case up:
		return "╵", conn
	case down && c.left && c.right:
		return "┬", conn
	case down && c.left:
		return "╮", conn
	case down && c.right:
		return "╭", conn
	case down:
		return "╷", conn
	case c.left && c.hDotted:
		return "╌", conn
	case c.left:
		return "─", conn
	case c.right:
		return "╶", conn
	default:
		return " ", conn
	}
}

// nodeGlyph 返回节点字符；终端支持 branch drawing symbols 时节点会和 cell 中的线条相连，
// case 顺序与 glyphs 一致，码点参考 lazygit
func (c cell) nodeGlyph(merge bool) string {
	if !branchDrawing {
		if merge {
			return "◎"
		}
		return "◯"
	}
	up, down := c.up != none, c.down != none
	var r rune
	switch {
	case up && down && c.left && c.right:
		r = 0xf60c
	case up && down && c.left:
		r = 0xf606
	case up && down && c.right:
		r = 0xf604
	case up && down:
		r = 0xf5fa
	case up && c.left && c.right:
		r = 0xf60a
	case up && c.left:
		r = 0xf602
	case up && c.right:
		r = 0xf600
	case up:
		r = 0xf5f8
	case down && c.left && c.right:
		r = 0xf608
	case down && c.left:
		r = 0xf5fe
	case down && c.right:
		r = 0xf5fc
	case down:
		r = 0xf5f6
	case c.left && c.right:
		r = 0xf5f4
	case c.left:
		r = 0xf5f2
	case c.right:
		r = 0xf5f0
	default:
		r = 0xf5ee
	}
	// 上面是实心的 merge 节点，紧随其后的码点是同样连线的空心普通节点
	if !merge {
		r++
	}
	return string(r)
}

func renderGraph(commits []core.Commit, graph core.Graph, showRefs bool) []string {
	colorOf := authorColorMap(commits)
	now := time.Now()

	lines := make([]string, 0, len(graph.Rows))
	// stashLanes 记录正在汇入基准提交的 stash 连线，统一用 muted 色和普通分支区分。
	var stashLanes map[int]bool
	for r, row := range graph.Rows {
		commit := commits[r]
		isStash := commit.IsStash()
		if isStash {
			if stashLanes == nil {
				stashLanes = make(map[int]bool)
			}
			stashLanes[row.NodeCol] = true
		}

		var out strings.Builder
		cells := make([]cell, graph.LaneCount)

		inRange := func(i int) bool {
			return i >= 0 && i < len(cells)
		}
		// 在节点 node 与 lane end 之间画一条边；isTop 表示边从上方进入，否则向下方离开，dotted 表示画虚线
		drawEdge := func(end, node int, isTop, dotted bool) {
			color := laneColor(end)
			if stashLanes[end] {
				color = colorMuted
			}
			if inRange(end) {
				// 竖线在 lane end 处拐向节点所在的一侧
				line := straight
				if node < end {
					line = toLeft
				} else if node > end {
					line = toRight
				}
				if isTop {
					cells[end].up = line
				} else {
					cells[end].down = line
				}
				cells[end].vColor = color
				cells[end].vDotted = dotted
			}
			if end == node {
				return
			}
			lo, hi := min(end, node), max(end, node)
			for k := lo; k <= hi; k++ {
				if !inRange(k) {
					continue
				}
				if k > lo {
					cells[k].left = true
				}
				if k < hi {
					cells[k].right = true
				}
				cells[k].hColor = color
				cells[k].hDotted = dotted
			}
		}

		for i, e := range row.Top {
			drawEdge(e[0], e[1], true, row.TopDotted[i])
		}
		// 基准提交行画完来自 stash 的入线后，后续边恢复普通 lane 颜色。
		if !isStash {
			stashLanes = nil
		}
		for i, e := range row.Bottom {
			drawEdge(e[1], e[0], false, row.BottomDotted[i])
		}

		// 只在颜色变化时输出标签，空格沿用当前颜色：
		// lane 多的仓库每格都包一层标签，tview 每帧要解析的标签会成倍增加。
		var current themeColor
		write := func(color themeColor, text string) {
			if text != " " && color.tag != current.tag {
				if color.tag == "" {
					out.WriteString(colorReset)
				} else {
					out.WriteString(color.tag)
				}
				current = color
			}
			out.WriteString(text)
		}

		// lane 数超过 maxLanes 时节点可能落在可视范围外，钳到最后一列保证每行都有节点
		nodeCol := min(row.NodeCol, len(cells)-1)
		for i, c := range cells {
			var char, conn string
			charColor := c.vColor
			if i == nodeCol {
				char = c.nodeGlyph(len(commit.Parents) > 1)
				charColor = laneColor(i)
				if isStash {
					charColor = colorMuted
				}
				conn = " "
				if c.right {
					conn = "─"
					if c.hDotted {
						conn = "╌"
					}
				}
			} else {
				char, conn = c.glyphs()
				if c.up == none && c.down == none {
					charColor = c.hColor
				}
			}
			write(charColor, char)
			write(c.hColor, conn)
		}
		if current.tag != "" {
			out.WriteString(colorReset)
		}

		fmt.Fprintf(&out, " %s", colorHash.markup(commit.ShortHash()))
		fmt.Fprintf(&out, " %s", colorOf[commit.Author].markup(tview.Escape(authorInitial(commit.Author)), true))
		fmt.Fprintf(&out, " %s", colorDate.markup(tview.Escape(commitDate(commit.Date, now))))
		if showRefs && len(commit.Refs) > 0 {
			fmt.Fprintf(&out, " %s", renderCommitRefs(commit.Refs))
		}
		fmt.Fprintf(&out, " %s", tview.Escape(commit.Subject))

		lines = append(lines, out.String())
	}

	return lines
}

// renderCommitGraph 渲染 commit 列表的行；左侧多留一格，避免 graph 线贴住面板边缘。
func renderCommitGraph(commits []core.Commit) []string {
	lines := renderGraph(commits, core.ComputeGraph(commits), true)
	for i, line := range lines {
		lines[i] = " " + line
	}
	return lines
}

// renderCommitRefs 生成 commit 列表中的 refs 文本：远端分支前加灰色 ↗，和同一提交上的同名本地分支
// 合并成 "↗ | local"；HEAD 指向的分支用绿色对勾。引用名默认用 accent 色，stash 引用用 yellow，
// 只有 stash 引用时括号和分隔符也跟随 yellow。
func renderCommitRefs(entries []core.CommitRef) string {
	locals := make(map[string]bool, len(entries))
	remotes := make(map[string]bool, len(entries))
	allStash := len(entries) > 0
	for _, entry := range entries {
		if entry.Local != "" {
			locals[entry.Local] = true
		}
		if entry.Remote != "" {
			remotes[entry.Remote] = true
		}
		if !entry.Stash {
			allStash = false
		}
	}

	var parts []string
	for _, entry := range entries {
		var symbol string
		switch {
		case entry.Remote != "":
			// 同一提交上已有同名本地分支时，远端信息合并到本地分支的标记里。
			if locals[entry.Remote] {
				continue
			}
			symbol = colorMuted.markup("↗") + " "
		case entry.Local != "":
			if remotes[entry.Local] {
				symbol = colorMuted.markup("↗") + " " + colorRefs.markup("❘") + " "
			}
			if entry.Head {
				symbol += colorSuccess.markup("✓", true) + " "
			}
		}
		labelColor := colorRefs
		if entry.Stash {
			labelColor = colorStash
		}
		parts = append(parts, symbol+labelColor.markup(tview.Escape(entry.Label), true))
	}

	edgeColor := colorRefs
	if allStash {
		edgeColor = colorStash
	}
	return edgeColor.markup("(", true) +
		strings.Join(parts, edgeColor.markup(", ", true)) +
		edgeColor.markup(")", true)
}

// renderCommitInfo 生成 commit 信息面板的文本；width 用于截断正文首行。
func renderCommitInfo(commit core.Commit, width int) string {
	if commit.Hash == "" {
		return ""
	}

	text := fmt.Sprintf("%s %s  %s",
		colorAccent.markup(tview.Escape(commit.Author)),
		colorMuted.markup(commit.Date.Format("Jan _2, 2006 15:04:05 -0700")),
		colorText.markup(tview.Escape(commit.Subject), true))
	if body := strings.TrimLeft(commit.Body, "\r\n"); body != "" {
		first, _, more := strings.Cut(body, "\n")
		if width > 4 {
			if truncate := runewidth.Truncate(first, width-4, ""); truncate != first {
				first, more = truncate, true
			}
		}
		text += "\n" + tview.Escape(first)
		if more {
			text += " " + colorMuted.markup("...")
		}
	}
	return text
}

// renderCommitFull 生成弹窗中的完整 commit 信息；作者/时间、subject 和 body 分段显示。
func renderCommitFull(commit core.Commit) string {
	if commit.Hash == "" {
		return ""
	}

	// 正文每行左右各加一个空格，和顶部信息行错开。
	indent := func(text string) string {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			lines[i] = " " + line + " "
		}
		return strings.Join(lines, "\n")
	}

	text := fmt.Sprintf("%s %s  %s",
		colorAccent.markup(tview.Escape(commit.Author)),
		colorMuted.markup(commit.Date.Format("Jan _2, 2006 15:04:05 -0700")),
		colorHash.markup(commit.Hash))
	text += "\n\n" + colorText.markup(indent(tview.Escape(commit.Subject)), true)
	if body := strings.Trim(commit.Body, "\r\n"); body != "" {
		text += "\n\n" + indent(tview.Escape(body))
	}
	return text
}

// MARK: rebase

// rebaseActionOrder 是 ←/→ 切换时的动作循环顺序。
var rebaseActionOrder = []core.RebaseAction{
	core.RebasePick,
	core.RebaseSquash,
	core.RebaseFixup,
	core.RebaseDrop,
}

// rebaseState 是 interactive rebase 的业务状态，视图由 TUI 持有的 rebaseForm 负责。
// 列表与 commit list 一样按新到旧显示，squash / fixup 会合入下方（更旧）的提交。
type rebaseState struct {
	base    core.Commit
	commits []core.Commit
	actions []core.RebaseAction
}

// cycleAction 按 delta 在动作之间循环，只修改 row 对应的动作。
func (p *rebaseState) cycleAction(row, delta int) {
	if row < 0 || row >= len(p.actions) {
		return
	}
	index := 0
	for i, action := range rebaseActionOrder {
		if action == p.actions[row] {
			index = i
			break
		}
	}
	index = (index + delta + len(rebaseActionOrder)) % len(rebaseActionOrder)
	p.actions[row] = rebaseActionOrder[index]
}

// move 把 row 对应的 commit 和动作一起移动到 row+delta，返回移动后的行号。
// 越界时保持原位并返回原行号。
func (p *rebaseState) move(row, delta int) int {
	target := row + delta
	if row < 0 || row >= len(p.commits) || target < 0 || target >= len(p.commits) {
		return row
	}
	p.commits[row], p.commits[target] = p.commits[target], p.commits[row]
	p.actions[row], p.actions[target] = p.actions[target], p.actions[row]
	return target
}

// order 按 git todo 的顺序（旧到新）返回 commit hash；UI 列表是新到旧。
func (p *rebaseState) order() []string {
	order := make([]string, len(p.commits))
	for i, commit := range p.commits {
		order[len(p.commits)-1-i] = commit.Hash
	}
	return order
}

// validateActions 校验动作并汇总为 full hash → action 的映射。
// 排除 drop 后最旧的提交必须可被 pick，否则它前面没有可供合并的提交。
func (p *rebaseState) validateActions() (map[string]core.RebaseAction, error) {
	for i := len(p.actions) - 1; i >= 0; i-- {
		if p.actions[i] == core.RebaseDrop {
			continue
		}
		if p.actions[i] == core.RebaseSquash || p.actions[i] == core.RebaseFixup {
			return nil, fmt.Errorf("cannot %s %s without a previous commit", p.actions[i], p.commits[i].ShortHash())
		}
		break
	}

	actions := make(map[string]core.RebaseAction, len(p.actions))
	for i, action := range p.actions {
		actions[p.commits[i].Hash] = action
	}
	return actions, nil
}

// rebaseCommits 返回 base..HEAD 中会被 interactive rebase 重放的提交，
// 顺序与 commit 列表一致（新到旧）；默认 rebase 会丢弃 merge commit，这里同样过滤。
func rebaseCommits(commits []core.Commit, headHash, baseHash string) []core.Commit {
	byHash := make(map[string]core.Commit, len(commits))
	for _, commit := range commits {
		byHash[commit.Hash] = commit
	}

	reachable := reachableCommits(byHash, headHash)
	excluded := reachableCommits(byHash, baseHash)

	result := make([]core.Commit, 0, len(commits))
	for _, commit := range commits {
		if !reachable[commit.Hash] || excluded[commit.Hash] || len(commit.Parents) > 1 {
			continue
		}
		result = append(result, commit)
	}
	return result
}

// reachableCommits 返回从 start 出发沿 parent 可达的全部提交。
func reachableCommits(byHash map[string]core.Commit, start string) map[string]bool {
	seen := make(map[string]bool)
	stack := []string{start}
	for len(stack) > 0 {
		hash := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if hash == "" || seen[hash] {
			continue
		}
		seen[hash] = true
		if commit, ok := byHash[hash]; ok {
			stack = append(stack, commit.Parents...)
		}
	}
	return seen
}

// renderRebaseGraph 按当前列表顺序渲染 rebase 预览。
// interactive rebase 的结果是线性的，因此把每个 commit 的 parent 临时改成下一个 commit，
// 避免非拓扑顺序让 ComputeGraph 把已经错过的 parent 画成旁支。
func renderRebaseGraph(commits []core.Commit) []string {
	ordered := make([]core.Commit, len(commits))
	copy(ordered, commits)
	for i := range ordered {
		if i+1 < len(ordered) {
			ordered[i].Parents = []string{ordered[i+1].Hash}
		} else {
			ordered[i].Parents = nil
		}
	}
	return renderGraph(ordered, core.ComputeGraph(ordered), false)
}

// MARK: reword

// rewordState 是单条 commit reword 的业务状态。
type rewordState struct {
	commit core.Commit
}

// rewordValidation 返回不能 reword 的原因；空字符串表示可以执行。
func rewordValidation(commits []core.Commit, headHash string, commit core.Commit) string {
	if len(commit.Parents) > 1 {
		return "cannot reword a merge commit"
	}
	byHash := make(map[string]core.Commit, len(commits))
	for _, c := range commits {
		byHash[c.Hash] = c
	}
	if !reachableCommits(byHash, headHash)[commit.Hash] {
		return "commit is not on the current branch"
	}
	return ""
}
