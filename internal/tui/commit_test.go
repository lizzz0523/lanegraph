package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

func newTestCommit(hash, subject string, parents ...string) core.Commit {
	return core.Commit{
		Hash:    hash,
		Subject: subject,
		Author:  "Alice",
		Date:    time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC),
		Parents: parents,
	}
}

func TestAuthorAndDateFormatting(t *testing.T) {
	// authorColorMap 按作者首次出现顺序分配颜色，同名作者复用同一颜色。
	colors := authorColorMap([]core.Commit{
		{Author: "Alice"},
		{Author: "Bob"},
		{Author: "Alice"},
	})
	if colors["Alice"] != authorColors[0] || colors["Bob"] != authorColors[1] {
		t.Errorf("authorColorMap = %+v, want Alice=%+v Bob=%+v", colors, authorColors[0], authorColors[1])
	}

	// authorInitial 去除前导空白并大写首字符；空串回退 "?"。
	if got := authorInitial("  alice"); got != "A" {
		t.Errorf("authorInitial('  alice') = %q, want A", got)
	}
	if got := authorInitial("   "); got != "?" {
		t.Errorf("authorInitial('   ') = %q, want '?'", got)
	}
	if got := authorInitial("张"); got != "张" {
		t.Errorf("authorInitial('张') = %q, want 张", got)
	}

	// commitDate：半年内显示月日时分，超过半年或未来时间显示年份。
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-30 * 24 * time.Hour)
	old := now.Add(-200 * 24 * time.Hour)
	future := now.Add(24 * time.Hour)

	if got := commitDate(recent, now); !strings.Contains(got, ":") || strings.Contains(got, "2026") {
		t.Errorf("recent commitDate = %q, want time without year", got)
	}
	if got := commitDate(old, now); !strings.Contains(got, "2025") {
		t.Errorf("old commitDate = %q, want year 2025", got)
	}
	if got := commitDate(future, now); !strings.Contains(got, "2026") {
		t.Errorf("future commitDate = %q, want year 2026", got)
	}
}

func TestStashCommits(t *testing.T) {
	stashes := []core.Stash{
		{Name: "stash@{0}", Hash: "s0", Parents: []string{"base0", "index0", "untracked0"}, Author: "Alice", Subject: "wip 0"},
		{Name: "stash@{1}", Hash: "s1", Parents: nil, Author: "Bob", Subject: "wip 1"},
	}

	commits := stashCommits(stashes)
	if len(commits) != 2 {
		t.Fatalf("stashCommits len = %d, want 2", len(commits))
	}
	// 只保留基准 parent，丢弃 index/untracked parent 以免图里多出无法汇合的 lane。
	if !slices.Equal(commits[0].Parents, []string{"base0"}) || !commits[0].IsStash() {
		t.Errorf("commits[0] = %+v, want Parents=[base0] and IsStash=true", commits[0])
	}
	if len(commits[1].Parents) != 0 || !commits[1].IsStash() {
		t.Errorf("commits[1] = %+v, want empty Parents and IsStash=true", commits[1])
	}
}

func TestRenderCommitRefs(t *testing.T) {
	// 同提交上的同名远端与本地分支合并去重；HEAD 标记与未配对远端分支保留；方括号转义。
	mixed := renderCommitRefs([]core.CommitRef{
		{Label: "origin/main", Remote: "main"},
		{Label: "main", Local: "main", Head: true},
		{Label: "upstream/dev[1]", Remote: "dev[1]"},
	})
	if strings.Contains(mixed, "origin/main") {
		t.Errorf("merged remote branch 'origin/main' should not appear separately in %q", mixed)
	}
	if strings.Count(mixed, "main") != 1 {
		t.Errorf("same-name local+remote branch duplicated in %q", mixed)
	}
	if !strings.Contains(mixed, "↗") || !strings.Contains(mixed, "❘") || !strings.Contains(mixed, "✓") {
		t.Errorf("expected merged remote icon '↗', separator '❘', and HEAD check '✓' in %q", mixed)
	}
	if !strings.Contains(mixed, tview.Escape("upstream/dev[1]")) || !strings.Contains(mixed, colorRefs.markup("(", true)) {
		t.Errorf("mixed commit refs unexpected: %q", mixed)
	}

	// 纯 stash 引用时括号也使用 colorStash。
	onlyStash := renderCommitRefs([]core.CommitRef{{Label: "stash@{0}", Stash: true}})
	if !strings.Contains(onlyStash, colorStash.markup("(", true)) {
		t.Errorf("stash-only refs should use colorStash parens: %q", onlyStash)
	}
}

func TestRenderCommitInfoAndFull(t *testing.T) {
	if got := renderCommitInfo(core.Commit{}, 40); got != "" {
		t.Errorf("empty commit info = %q, want empty", got)
	}
	if got := renderCommitFull(core.Commit{}); got != "" {
		t.Errorf("empty commit full = %q, want empty", got)
	}

	date := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

	// 单行短正文不追加省略号；超宽或含多行正文时截断并补 "..."。
	short := core.Commit{Hash: "abc123456789", Author: "Alice", Date: date, Subject: "sub[1]", Body: "\r\nshort"}
	if got := renderCommitInfo(short, 40); strings.Contains(got, "...") || !strings.Contains(got, tview.Escape("sub[1]")) {
		t.Errorf("short body commitInfo = %q", got)
	}

	wide := core.Commit{Hash: "abc123456789", Author: "Alice", Date: date, Subject: "s", Body: "你好世界"}
	if got := renderCommitInfo(wide, 8); !strings.Contains(got, "你好") || strings.Contains(got, "世界") || !strings.Contains(got, "...") {
		t.Errorf("truncated CJK commitInfo = %q", got)
	}

	multi := core.Commit{Hash: "abc123456789", Author: "Alice", Date: date, Subject: "s", Body: "line1\nline2"}
	if got := renderCommitInfo(multi, 80); !strings.Contains(got, "line1") || strings.Contains(got, "line2") || !strings.Contains(got, "...") {
		t.Errorf("multiline commitInfo = %q", got)
	}

	// renderCommitFull 保留完整 hash、换行正文并转义方括号。
	full := renderCommitFull(core.Commit{
		Hash:    "abc123456789",
		Author:  "Alice",
		Date:    date,
		Subject: "feat: [core]",
		Body:    "\r\nfirst line\nsecond [line]\r\n",
	})
	if !strings.Contains(full, "abc123456789") || !strings.Contains(full, tview.Escape("feat: [core]")) || !strings.Contains(full, tview.Escape("second [line]")) {
		t.Errorf("renderCommitFull missing expected fields:\n%s", full)
	}
}

func TestRebasePopupCycleAndMove(t *testing.T) {
	c3 := newTestCommit("3333333333", "third", "2222222222")
	c2 := newTestCommit("2222222222", "second", "1111111111")
	c1 := newTestCommit("1111111111", "first")

	p := &rebaseState{
		commits: []core.Commit{c3, c2, c1},
		actions: []core.RebaseAction{core.RebasePick, core.RebasePick, core.RebasePick},
	}

	// 正向与反向循环动作均能首尾环绕，越界行号安全忽略。
	p.cycleAction(0, 1)
	if p.actions[0] != core.RebaseSquash {
		t.Errorf("cycleAction(+1) = %q, want squash", p.actions[0])
	}
	p.cycleAction(0, -2)
	if p.actions[0] != core.RebaseDrop {
		t.Errorf("cycleAction(-2) = %q, want drop", p.actions[0])
	}
	p.cycleAction(0, 1)
	if p.actions[0] != core.RebasePick {
		t.Errorf("cycleAction wrap = %q, want pick", p.actions[0])
	}
	p.cycleAction(-1, 1)
	p.cycleAction(9, 1)

	// 上下移动提交时 commit 与 action 一起交换；越界保持原位。
	p.actions[1] = core.RebaseFixup
	if got := p.move(1, -1); got != 0 {
		t.Fatalf("move(1, -1) = %d, want 0", got)
	}
	if p.commits[0].Hash != c2.Hash || p.actions[0] != core.RebaseFixup || p.commits[1].Hash != c3.Hash {
		t.Errorf("after move(1,-1): commits=(%s,%s) actions=(%s,%s)", p.commits[0].Hash, p.commits[1].Hash, p.actions[0], p.actions[1])
	}
	if got := p.move(0, -1); got != 0 {
		t.Errorf("move past top = %d, want 0", got)
	}
	if got := p.move(2, 1); got != 2 {
		t.Errorf("move past bottom = %d, want 2", got)
	}

	// order() 按 git todo 的旧到新顺序返回 hash。
	if got, want := p.order(), []string{c1.Hash, c3.Hash, c2.Hash}; !slices.Equal(got, want) {
		t.Errorf("order() = %v, want %v", got, want)
	}
}

func TestRebasePopupValidateActions(t *testing.T) {
	c3 := newTestCommit("3333333333", "c3")
	c2 := newTestCommit("2222222222", "c2")
	c1 := newTestCommit("1111111111", "c1")

	t.Run("valid_with_squash_and_drop", func(t *testing.T) {
		p := &rebaseState{
			commits: []core.Commit{c3, c2, c1},
			actions: []core.RebaseAction{core.RebaseFixup, core.RebasePick, core.RebaseDrop},
		}
		got, err := p.validateActions()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got[c3.Hash] != core.RebaseFixup || got[c2.Hash] != core.RebasePick || got[c1.Hash] != core.RebaseDrop {
			t.Errorf("validated actions = %+v", got)
		}
	})

	t.Run("all_drop_allowed", func(t *testing.T) {
		p := &rebaseState{
			commits: []core.Commit{c2, c1},
			actions: []core.RebaseAction{core.RebaseDrop, core.RebaseDrop},
		}
		if _, err := p.validateActions(); err != nil {
			t.Errorf("all drop should be valid, got %v", err)
		}
	})

	t.Run("oldest_kept_cannot_squash_or_fixup", func(t *testing.T) {
		for _, bad := range []core.RebaseAction{core.RebaseSquash, core.RebaseFixup} {
			p := &rebaseState{
				commits: []core.Commit{c3, c2, c1},
				actions: []core.RebaseAction{core.RebasePick, bad, core.RebaseDrop},
			}
			_, err := p.validateActions()
			if err == nil {
				t.Fatalf("%s on oldest kept commit should fail", bad)
			}
			if !strings.Contains(err.Error(), string(bad)) || !strings.Contains(err.Error(), c2.ShortHash()) {
				t.Errorf("error %q should mention action %q and hash %q", err.Error(), bad, c2.ShortHash())
			}
		}
	})
}

func TestRebaseCommits(t *testing.T) {
	// DAG 结构：
	// root -> base -> c1 -> merge(c1, side) -> head
	//                 \-> side -------------/
	// root -> other (旁支，不可达)
	head := newTestCommit("head", "head", "merge")
	merge := newTestCommit("merge", "merge side", "c1", "side")
	side := newTestCommit("side", "side commit", "c1")
	c1 := newTestCommit("c1", "on main", "base")
	other := newTestCommit("other", "unrelated", "root")
	base := newTestCommit("base", "base commit", "root")
	root := newTestCommit("root", "root")

	commits := []core.Commit{head, merge, side, c1, other, base, root}

	// 只保留 base..HEAD 之间的非 merge 提交，且维持原新到旧顺序。
	got := rebaseCommits(commits, "head", "base")
	var hashes []string
	for _, c := range got {
		hashes = append(hashes, c.Hash)
	}
	if want := []string{"head", "side", "c1"}; !slices.Equal(hashes, want) {
		t.Errorf("rebaseCommits = %v, want %v", hashes, want)
	}

	if empty := rebaseCommits(commits, "base", "base"); len(empty) != 0 {
		t.Errorf("rebaseCommits with head==base = %v, want empty", empty)
	}
}

func TestRewordValidation(t *testing.T) {
	head := newTestCommit("head", "head", "c1")
	c1 := newTestCommit("c1", "c1", "base")
	merge := newTestCommit("merge", "merge", "c1", "side")
	other := newTestCommit("other", "other", "base")
	base := newTestCommit("base", "base")

	commits := []core.Commit{head, merge, c1, other, base}

	if got := rewordValidation(commits, "head", merge); got != "cannot reword a merge commit" {
		t.Errorf("merge validation = %q, want cannot reword a merge commit", got)
	}
	if got := rewordValidation(commits, "head", other); got != "commit is not on the current branch" {
		t.Errorf("off-branch validation = %q, want commit is not on the current branch", got)
	}
	if got := rewordValidation(commits, "head", c1); got != "" {
		t.Errorf("ancestor on current branch = %q, want empty", got)
	}
	if got := rewordValidation(commits, "head", head); got != "" {
		t.Errorf("HEAD commit = %q, want empty", got)
	}
}

func TestRenderRebaseGraph(t *testing.T) {
	prev := branchDrawing
	t.Cleanup(func() { branchDrawing = prev })
	branchDrawing = false

	c2 := newTestCommit("2222222222", "second", "1111111111")
	c1 := newTestCommit("1111111111", "first", "0000000000")
	// 用户把较旧的 c1 移到 c2 上方形成非拓扑顺序。
	input := []core.Commit{c1, c2}

	lines := renderRebaseGraph(input)
	if len(lines) != 2 {
		t.Fatalf("renderRebaseGraph lines = %d, want 2", len(lines))
	}
	// 原切片的 Parents 不得被就地篡改。
	if !slices.Equal(input[0].Parents, []string{"0000000000"}) || !slices.Equal(input[1].Parents, []string{"1111111111"}) {
		t.Errorf("renderRebaseGraph mutated input parents: %+v", input)
	}
	// 线性重放预览不应因为非拓扑顺序出现多列分支（第二条线）。
	for i, line := range lines {
		beforeHash, _, ok := strings.Cut(line, input[i].ShortHash())
		if !ok {
			t.Fatalf("line %d = %q, missing short hash %q", i, line, input[i].ShortHash())
		}
		if w := tview.TaggedStringWidth(beforeHash); w != 3 {
			t.Errorf("line %d graph prefix width = %d (%q), want 3 (single lane)", i, w, beforeHash)
		}
		if !strings.Contains(beforeHash, "◯") || strings.ContainsAny(beforeHash, "│╭╰╮╯├┤┼") {
			t.Errorf("line %d graph prefix %q should be single-lane node without branch lines", i, beforeHash)
		}
		if !strings.Contains(line, input[i].Subject) {
			t.Errorf("line %d = %q, missing subject %q", i, line, input[i].Subject)
		}
	}
}
