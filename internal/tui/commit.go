package tui

import (
	"fmt"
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

// stashCommit 把单条 stash 转成提交行。
// stash 的 index/untracked parent 不参与 graph，只保留基准提交，避免多出无法汇合的 lane。
func stashCommit(stash core.Stash) core.Commit {
	var parents []string
	if len(stash.Parents) > 0 {
		parents = stash.Parents[:1]
	}
	return core.Commit{
		Hash:    stash.Hash,
		Parents: parents,
		Refs:    []core.CommitRef{{Label: stash.Name, Stash: true}},
		Author:  stash.Author,
		Date:    stash.Date,
		Subject: stash.Subject,
	}
}

// stashCommits 把 stash 转成提交行，保持 git stash list 的顺序（最新在前）。
func stashCommits(stashes []core.Stash) []core.Commit {
	commits := make([]core.Commit, 0, len(stashes))
	for _, stash := range stashes {
		commits = append(commits, stashCommit(stash))
	}
	return commits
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
