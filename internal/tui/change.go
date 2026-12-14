package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: change

var changeStatusColors = map[byte]themeColor{
	'A': colorSuccess,
	'M': colorSecondary,
	'D': colorDanger,
	'R': colorSpecial,
	'C': colorAccent,
	'T': colorInfo,
}

func changeColor(status string) themeColor {
	if status == "" {
		return colorMuted
	}
	if color, ok := changeStatusColors[status[0]]; ok {
		return color
	}
	return colorMuted
}

// changeLabel 只显示状态的首字母，避免 R100 这类相似度后缀占用空间。
func changeLabel(status string) string {
	if status == "" {
		return "?"
	}
	return status[:1]
}

func fileLabel(name string, status string) string {
	return fmt.Sprintf("%s %s", changeColor(status).markup(changeLabel(status)), tview.Escape(name))
}

// buildFileTree 按路径构建文件树；group 是目录 key 的前缀，用来区分不同分组下的同名目录，没有分组时传空串。
func buildFileTree(changes []core.FileChange, group string, selectedStyle tcell.Style) *tview.TreeNode {
	rootNode := tview.NewTreeNode("")

	folders := map[string]*tview.TreeNode{"": rootNode}
	for _, change := range changes {
		parts := strings.Split(change.Path, "/")
		parent := rootNode
		prefix := ""

		for _, name := range parts[:len(parts)-1] {
			if prefix == "" {
				prefix = name
			} else {
				prefix += "/" + name
			}

			folderNode, ok := folders[prefix]
			if !ok {
				key := prefix
				if group != "" {
					key = group + "/" + key
				}
				folder := folder{key: key, name: name}
				folderNode = tview.NewTreeNode(folderLabel(folder, true)).
					SetReference(folder).
					SetExpanded(true).
					SetSelectedTextStyle(selectedStyle)
				parent.AddChild(folderNode)

				folders[prefix] = folderNode
			}
			parent = folderNode
		}

		fileNode := tview.NewTreeNode(fileLabel(parts[len(parts)-1], change.Status)).
			SetReference(change).
			SetSelectedTextStyle(selectedStyle)
		parent.AddChild(fileNode)
	}

	compactFolders(rootNode)
	sortFoldersFirst(rootNode)

	return rootNode
}

var localChangeGroups = []struct {
	scopes []core.ChangeScope
	name   string
}{
	// 未暂存和未跟踪都属于“工作区里还没 add 的改动”，放在同一组。
	{[]core.ChangeScope{core.ScopeUnstaged, core.ScopeUntracked}, "Unstaged Changes"},
	{[]core.ChangeScope{core.ScopeStaged}, "Staged Changes"},
}

// buildLocalTree 把本地变更分成暂存区和工作区两组，每组内部复用 buildFileTree 的目录树。
// 分组标题只作为 header 展示：不可选中，因此无法被折叠；即使该组没有文件也会显示，计数为 0。
// folderExpanded 记录用户手动切换过的目录，重建时按分组名和完整路径恢复。
func buildLocalTree(changes []core.FileChange, folderExpanded map[string]bool, selectedStyle, headerStyle tcell.Style) *tview.TreeNode {
	rootNode := tview.NewTreeNode("")

	for _, group := range localChangeGroups {
		var files []core.FileChange
		for _, change := range changes {
			if slices.Contains(group.scopes, change.Scope) {
				files = append(files, change)
			}
		}

		title := fmt.Sprintf("%s (%d)", group.name, len(files))
		groupNode := tview.NewTreeNode(tview.Escape(title)).
			SetReference(group.name).
			SetTextStyle(headerStyle).
			SetSelectedTextStyle(headerStyle).
			SetExpanded(true).
			SetSelectable(false)
		for _, child := range buildFileTree(files, group.name, selectedStyle).GetChildren() {
			groupNode.AddChild(child)
		}
		rootNode.AddChild(groupNode)
	}

	rootNode.Walk(func(node, _ *tview.TreeNode) bool {
		folder, ok := node.GetReference().(folder)
		if !ok {
			return true
		}
		if expanded, ok := folderExpanded[folder.key]; ok {
			setFolderExpanded(node, expanded)
		}
		return true
	})

	return rootNode
}

func firstFileNode(root *tview.TreeNode) *tview.TreeNode {
	var first *tview.TreeNode
	root.Walk(func(node, _ *tview.TreeNode) bool {
		// Walk 的返回 false 只跳过子节点，不会终止遍历，所以命中后不要再覆盖。
		if first != nil {
			return false
		}
		if _, ok := node.GetReference().(core.FileChange); ok {
			first = node
		}
		return true
	})
	return first
}

// findLocalNode 在重建后的树里按来源和路径找回之前选中的文件。
// 文件在暂存区和未暂存区之间移动后来源会变化，因此再退一步只按路径匹配。
func findLocalNode(root *tview.TreeNode, target core.FileChange) *tview.TreeNode {
	if target.Path == "" {
		return nil
	}
	if found := findLocalNodeBy(root, target, true); found != nil {
		return found
	}
	return findLocalNodeBy(root, target, false)
}

func findLocalNodeBy(node *tview.TreeNode, target core.FileChange, matchScope bool) *tview.TreeNode {
	for _, child := range node.GetChildren() {
		if change, ok := child.GetReference().(core.FileChange); ok {
			if change.Path == target.Path && (!matchScope || change.Scope == target.Scope) {
				return child
			}
			continue
		}
		if found := findLocalNodeBy(child, target, matchScope); found != nil {
			return found
		}
	}
	return nil
}

// findLocalFolder 在重建后的树里按完整路径找回目录节点。
func findLocalFolder(root *tview.TreeNode, target string) *tview.TreeNode {
	if target == "" {
		return nil
	}
	for _, group := range root.GetChildren() {
		if found := findLocalFolderBy(group, "", target); found != nil {
			return found
		}
	}
	return nil
}

func findLocalFolderBy(node *tview.TreeNode, prefix, target string) *tview.TreeNode {
	for _, child := range node.GetChildren() {
		folder, ok := child.GetReference().(folder)
		if !ok {
			continue
		}
		full := folder.name
		if prefix != "" {
			full = prefix + "/" + folder.name
		}
		if full == target {
			return child
		}
		if found := findLocalFolderBy(child, full, target); found != nil {
			return found
		}
	}
	return nil
}

// folderChanges 收集目录节点下的全部文件变更。
func folderChanges(node *tview.TreeNode) []core.FileChange {
	var changes []core.FileChange
	for _, child := range node.GetChildren() {
		if change, ok := child.GetReference().(core.FileChange); ok {
			changes = append(changes, change)
			continue
		}
		changes = append(changes, folderChanges(child)...)
	}
	return changes
}

// countLocalFiles 统计本地变更涉及的唯一文件数；includeUntracked 为 false 时忽略未跟踪文件。
func countLocalFiles(changes []core.FileChange, includeUntracked bool) int {
	seen := make(map[string]struct{}, len(changes))
	for _, change := range changes {
		if change.Scope == core.ScopeUntracked && !includeUntracked {
			continue
		}
		seen[change.Path] = struct{}{}
	}
	return len(seen)
}

// MARK: diff

// renderDiff 把 diff 的 ANSI 文本转成 tview 文本，保留行级结构。
// 转换放在后台任务里执行，避免大 diff 阻塞 UI 线程。
func renderDiff(diff core.Diff, err error) (core.Diff, error) {
	if err != nil {
		return core.Diff{}, err
	}
	diff.Text = renderANSIDiff(diff.Text)
	return diff, nil
}

func renderANSIDiff(output string) string {
	output = strings.ReplaceAll(output, "\r", "")
	// 着色输出首尾可能带空行；末尾空行会在 TextView 中多出一行
	output = strings.Trim(output, "\n")

	var out strings.Builder
	out.Grow(len(output))

	var style ansiStyle
	pending := true
	for i := 0; i < len(output); {
		switch output[i] {
		case '\x1b':
			n := ansiEscapeLen(output[i:], &style)
			if n <= 0 {
				n = 1
			}
			i += n
			pending = true
		case '\n':
			out.WriteByte('\n')
			i++
			// 每行重新输出一次当前样式，避免 tview 跨行保留的状态和这里不一致
			pending = true
		default:
			end := i
			for end < len(output) && output[end] != '\x1b' && output[end] != '\n' {
				end++
			}
			if pending {
				out.WriteString(style.colorTag())
				pending = false
			}
			out.WriteString(tview.Escape(output[i:end]))
			i = end
		}
	}
	return out.String()
}

// MARK: ansi

// ansiEscapeLen 返回 s 开头 ANSI 转义序列消耗的字节数；SGR 会就地更新 style。
func ansiEscapeLen(s string, style *ansiStyle) int {
	if len(s) < 2 {
		return len(s)
	}

	switch s[1] {
	case '[':
		end := 2
		for end < len(s) && (s[end] < 0x40 || s[end] > 0x7e) {
			end++
		}
		if end >= len(s) {
			return len(s)
		}
		if s[end] == 'm' {
			style.applySGR(s[2:end])
		}
		return end + 1
	case ']':
		// OSC（例如超链接）：以 BEL 或 ST 结尾
		for end := 2; end < len(s); end++ {
			if s[end] == '\a' {
				return end + 1
			}
			if s[end] == '\x1b' && end+1 < len(s) && s[end+1] == '\\' {
				return end + 2
			}
		}
		return len(s)
	default:
		return 2
	}
}

type ansiStyle struct {
	fg, bg             string
	bold, dim, italic  bool
	underline, reverse bool
}

// colorTag 输出完整样式；未开启的属性用大写字母显式清除，避免样式延续到后续文本。
func (s *ansiStyle) colorTag() string {
	fg, bg := s.fg, s.bg
	if fg == "" {
		fg = "-"
	}
	if bg == "" {
		bg = "-"
	}

	var attrs [5]byte
	n := 0
	if s.bold {
		attrs[n] = 'b'
	} else {
		attrs[n] = 'B'
	}
	n++
	if s.dim {
		attrs[n] = 'd'
	} else {
		attrs[n] = 'D'
	}
	n++
	if s.italic {
		attrs[n] = 'i'
	} else {
		attrs[n] = 'I'
	}
	n++
	if s.underline {
		attrs[n] = 'u'
	} else {
		attrs[n] = 'U'
	}
	n++
	if s.reverse {
		attrs[n] = 'r'
	} else {
		attrs[n] = 'R'
	}
	n++

	return "[" + fg + ":" + bg + ":" + string(attrs[:n]) + "]"
}

// applySGR 解析 SGR 参数（ESC [ ... m 的中间部分）并就地更新样式。
func (s *ansiStyle) applySGR(params string) {
	if params == "" {
		*s = ansiStyle{}
		return
	}

	fields := strings.Split(params, ";")
	nums := make([]int, len(fields))
	for i, field := range fields {
		if field != "" {
			nums[i], _ = strconv.Atoi(field)
		}
	}

	for i := 0; i < len(nums); i++ {
		switch n := nums[i]; {
		case n == 0:
			*s = ansiStyle{}
		case n == 1:
			s.bold = true
		case n == 2:
			s.dim = true
		case n == 3:
			s.italic = true
		case n == 4:
			s.underline = true
		case n == 7:
			s.reverse = true
		case n == 21 || n == 22:
			s.bold = false
			s.dim = false
		case n == 23:
			s.italic = false
		case n == 24:
			s.underline = false
		case n == 27:
			s.reverse = false
		case n >= 30 && n <= 37:
			s.fg = ansi256ToHex(n - 30)
		case n == 38:
			if i+2 < len(nums) && nums[i+1] == 5 {
				s.fg = ansi256ToHex(nums[i+2])
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == 2 {
				s.fg = rgbToHex(nums[i+2], nums[i+3], nums[i+4])
				i += 4
			}
		case n == 39:
			s.fg = ""
		case n >= 40 && n <= 47:
			s.bg = ansi256ToHex(n - 40)
		case n == 48:
			if i+2 < len(nums) && nums[i+1] == 5 {
				s.bg = ansi256ToHex(nums[i+2])
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == 2 {
				s.bg = rgbToHex(nums[i+2], nums[i+3], nums[i+4])
				i += 4
			}
		case n == 49:
			s.bg = ""
		case n >= 90 && n <= 97:
			s.fg = ansi256ToHex(n - 90 + 8)
		case n >= 100 && n <= 107:
			s.bg = ansi256ToHex(n - 100 + 8)
		}
	}
}

var ansiPalette = [16]string{
	"#000000", "#800000", "#008000", "#808000",
	"#000080", "#800080", "#008080", "#c0c0c0",
	"#808080", "#ff0000", "#00ff00", "#ffff00",
	"#0000ff", "#ff00ff", "#00ffff", "#ffffff",
}

var colorCube = [6]int{0, 95, 135, 175, 215, 255}

func ansi256ToHex(index int) string {
	switch {
	case index < 16:
		return ansiPalette[index]
	case index < 232:
		index -= 16
		return rgbToHex(colorCube[index/36], colorCube[(index/6)%6], colorCube[index%6])
	default:
		v := min(8+(index-232)*10, 255)
		return rgbToHex(v, v, v)
	}
}

func rgbToHex(r, g, b int) string {
	return fmt.Sprintf("#%02x%02x%02x", clampByte(r), clampByte(g), clampByte(b))
}

func clampByte(v int) int {
	return min(max(v, 0), 255)
}

// MARK: history

// historyState 是文件历史弹窗的业务状态，视图由 TUI 持有的 historyView 负责。
type historyState struct {
	change  core.FileChange
	commits []core.Commit
}

// setCommits 替换当前展示的历史提交。
func (p *historyState) setCommits(commits []core.Commit) {
	p.commits = commits
}

// commitAt 返回 index 对应的提交；越界时 ok 为 false。
func (p *historyState) commitAt(index int) (core.Commit, bool) {
	if index < 0 || index >= len(p.commits) {
		return core.Commit{}, false
	}
	return p.commits[index], true
}
