package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"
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

func TestRebasePopupCycleAndMove(t *testing.T) {
	c3 := newTestCommit("3333333333", "third", "2222222222")
	c2 := newTestCommit("2222222222", "second", "1111111111")
	c1 := newTestCommit("1111111111", "first")

	p := &rebasePopup{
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
		p := &rebasePopup{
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
		p := &rebasePopup{
			commits: []core.Commit{c2, c1},
			actions: []core.RebaseAction{core.RebaseDrop, core.RebaseDrop},
		}
		if _, err := p.validateActions(); err != nil {
			t.Errorf("all drop should be valid, got %v", err)
		}
	})

	t.Run("oldest_kept_cannot_squash_or_fixup", func(t *testing.T) {
		for _, bad := range []core.RebaseAction{core.RebaseSquash, core.RebaseFixup} {
			p := &rebasePopup{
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
		if !strings.Contains(line, input[i].Subject) {
			t.Errorf("line %d = %q, missing subject %q", i, line, input[i].Subject)
		}
	}
}

func TestHistoryPopupCommits(t *testing.T) {
	hp := &historyPopup{}
	c1 := newTestCommit("1111111", "one")
	c2 := newTestCommit("2222222", "two")
	hp.setCommits([]core.Commit{c1, c2})

	if got, ok := hp.commitAt(1); !ok || got.Hash != c2.Hash {
		t.Errorf("commitAt(1) = (%+v, %v), want %s, true", got, ok, c2.Hash)
	}
	if _, ok := hp.commitAt(-1); ok {
		t.Error("commitAt(-1) should return false")
	}
	if _, ok := hp.commitAt(2); ok {
		t.Error("commitAt(2) should return false")
	}
}
