package core

import (
	"fmt"
	"slices"
	"testing"
)

// assertGraphRow 比较一行图数据；Top/Bottom 的 nil 与空 slice 视为相同。
func assertGraphRow(t *testing.T, got GraphRow, nodeCol int, top, bottom [][2]int) {
	t.Helper()
	if got.NodeCol != nodeCol {
		t.Errorf("NodeCol = %d, want %d", got.NodeCol, nodeCol)
	}
	if !slices.Equal(got.Top, top) {
		t.Errorf("Top = %v, want %v", got.Top, top)
	}
	if !slices.Equal(got.Bottom, bottom) {
		t.Errorf("Bottom = %v, want %v", got.Bottom, bottom)
	}
}

func filterFixture() []Commit {
	return []Commit{
		{Hash: "c3", Parents: []string{"c2"}},
		{Hash: "c2", Parents: []string{"c1"}},
		{Hash: "f2", Parents: []string{"f1"}},
		{Hash: "f1", Parents: []string{"c1"}},
		{Hash: "c1"},
	}
}

func commitHashes(commits []Commit) []string {
	hashes := make([]string, len(commits))
	for i, commit := range commits {
		hashes[i] = commit.Hash
	}
	return hashes
}

// filterUser 是过滤测试使用的用户；userCommit 返回的作者都属于它。
var filterUser = User{Name: "me", Email: "me@corp.com"}

// userCommit 返回一条属于 filterUser 的提交。
func userCommit(hash string, parents ...string) Commit {
	return Commit{Hash: hash, Author: filterUser.Name, Email: filterUser.Email, Parents: parents}
}

// commitLinks 把 Links 转成 "parent" / "parent?"（虚线）便于比较。
func commitLinks(commit Commit) []string {
	links := make([]string, len(commit.Links))
	for i, link := range commit.Links {
		links[i] = link.Parent
		if link.Dotted {
			links[i] += "?"
		}
	}
	return links
}

func assertFilterCommitsByUser(t *testing.T, commits []Commit, want map[string][]string) {
	t.Helper()
	got := FilterCommitsByUser(commits, filterUser)
	hashes := make([]string, 0, len(want))
	for _, commit := range commits {
		if _, ok := want[commit.Hash]; ok {
			hashes = append(hashes, commit.Hash)
		}
	}
	if !slices.Equal(commitHashes(got), hashes) {
		t.Fatalf("got %v, want %v", commitHashes(got), hashes)
	}
	for _, commit := range got {
		if commit.Links == nil {
			t.Errorf("%s.Links = nil, want non-nil", commit.Hash)
		}
		if links := commitLinks(commit); !slices.Equal(links, want[commit.Hash]) {
			t.Errorf("%s.Links = %v, want %v", commit.Hash, links, want[commit.Hash])
		}
	}
}

func TestComputeGraphEmpty(t *testing.T) {
	graph := ComputeGraph(nil)
	if len(graph.Rows) != 0 {
		t.Errorf("len(Rows) = %d, want 0", len(graph.Rows))
	}
	if graph.LaneCount != 1 {
		t.Errorf("LaneCount = %d, want 1", graph.LaneCount)
	}
}

func TestComputeGraphLinear(t *testing.T) {
	commits := []Commit{
		{Hash: "3", Parents: []string{"2"}},
		{Hash: "2", Parents: []string{"1"}},
		{Hash: "1"},
	}
	graph := ComputeGraph(commits)

	if len(graph.Rows) != 3 {
		t.Fatalf("len(Rows) = %d, want 3", len(graph.Rows))
	}
	// 首行没有上游 lane，末行没有下游 lane。
	assertGraphRow(t, graph.Rows[0], 0, nil, [][2]int{{0, 0}})
	assertGraphRow(t, graph.Rows[1], 0, [][2]int{{0, 0}}, [][2]int{{0, 0}})
	assertGraphRow(t, graph.Rows[2], 0, [][2]int{{0, 0}}, nil)
	if graph.LaneCount != 1 {
		t.Errorf("LaneCount = %d, want 1", graph.LaneCount)
	}
}

func TestComputeGraphMerge(t *testing.T) {
	commits := []Commit{
		{Hash: "m", Parents: []string{"p", "q"}},
		{Hash: "p"},
		{Hash: "q"},
	}
	graph := ComputeGraph(commits)

	if len(graph.Rows) != 3 {
		t.Fatalf("len(Rows) = %d, want 3", len(graph.Rows))
	}
	// 合并提交的第二个 parent 占用编号更大的 lane。
	assertGraphRow(t, graph.Rows[0], 0, nil, [][2]int{{0, 0}, {0, 1}})
	assertGraphRow(t, graph.Rows[1], 0, [][2]int{{0, 0}, {1, 1}}, [][2]int{{1, 1}})
	assertGraphRow(t, graph.Rows[2], 1, [][2]int{{1, 1}}, nil)
	if graph.LaneCount != 2 {
		t.Errorf("LaneCount = %d, want 2", graph.LaneCount)
	}
}

func TestComputeGraphConvergingLanes(t *testing.T) {
	// main: M ← C ← A，feature: M ← B ← A；A 会在 M、B 之后被两条 lane 指向。
	commits := []Commit{
		{Hash: "m", Parents: []string{"b", "c"}},
		{Hash: "c", Parents: []string{"a"}},
		{Hash: "b", Parents: []string{"a"}},
		{Hash: "a"},
	}
	graph := ComputeGraph(commits)

	if len(graph.Rows) != 4 {
		t.Fatalf("len(Rows) = %d, want 4", len(graph.Rows))
	}
	assertGraphRow(t, graph.Rows[0], 0, nil, [][2]int{{0, 0}, {0, 1}})
	assertGraphRow(t, graph.Rows[1], 1, [][2]int{{0, 0}, {1, 1}}, [][2]int{{0, 0}, {1, 1}})
	// b 的第一个 parent a 已有 lane，仍沿用节点所在 lane 写入列 0；
	// 列 1 原本就持有 a，继续直连，两列在 a 那一行一起收拢。
	assertGraphRow(t, graph.Rows[2], 0, [][2]int{{0, 0}, {1, 1}}, [][2]int{{0, 0}, {1, 1}})
	// a 同时出现在两条 lane，取最左列作为节点所在 lane，两条 lane 一起收拢。
	assertGraphRow(t, graph.Rows[3], 0, [][2]int{{0, 0}, {1, 0}}, nil)
	if graph.LaneCount != 2 {
		t.Errorf("LaneCount = %d, want 2", graph.LaneCount)
	}
}

func TestComputeGraphMaxLanes(t *testing.T) {
	parents := make([]string, maxLanes+6)
	for i := range parents {
		parents[i] = fmt.Sprintf("p%d", i)
	}
	graph := ComputeGraph([]Commit{{Hash: "h", Parents: parents}})

	// 边本身不会被截断，只有展示用的 LaneCount 有上限。
	if got := len(graph.Rows[0].Bottom); got != len(parents) {
		t.Errorf("len(Bottom) = %d, want %d", got, len(parents))
	}
	if graph.LaneCount != maxLanes {
		t.Errorf("LaneCount = %d, want %d", graph.LaneCount, maxLanes)
	}
}

func TestComputeGraphRootBottom(t *testing.T) {
	graph := ComputeGraph([]Commit{{Hash: "root"}})
	if len(graph.Rows) != 1 {
		t.Fatalf("len(Rows) = %d, want 1", len(graph.Rows))
	}
	assertGraphRow(t, graph.Rows[0], 0, nil, nil)
}

func TestComputeGraphLinks(t *testing.T) {
	// m 的第二条边是虚线；q 所在 lane 在下一行继续保持虚线。
	commits := []Commit{
		{Hash: "m", Links: []CommitLink{{Parent: "p"}, {Parent: "q", Dotted: true}}},
		{Hash: "p", Links: []CommitLink{}},
		{Hash: "q", Links: []CommitLink{}},
	}
	graph := ComputeGraph(commits)

	if got, want := graph.Rows[0].BottomDotted, []bool{false, true}; !slices.Equal(got, want) {
		t.Errorf("Rows[0].BottomDotted = %v, want %v", got, want)
	}
	if got, want := graph.Rows[1].TopDotted, []bool{false, true}; !slices.Equal(got, want) {
		t.Errorf("Rows[1].TopDotted = %v, want %v", got, want)
	}
	if got, want := graph.Rows[2].TopDotted, []bool{true}; !slices.Equal(got, want) {
		t.Errorf("Rows[2].TopDotted = %v, want %v", got, want)
	}
	// Links 为空时不再按 Parents 连线。
	assertGraphRow(t, graph.Rows[1], 0, [][2]int{{0, 0}, {1, 1}}, [][2]int{{1, 1}})
}

func TestComputeGraphLinksSolidWins(t *testing.T) {
	// c1 虚线连到 p，c2 的第二个 parent 也是 p：两条边共用一条 lane，有实线时画实线。
	commits := []Commit{
		{Hash: "c1", Links: []CommitLink{{Parent: "p", Dotted: true}}},
		{Hash: "c2", Parents: []string{"z", "p"}},
		{Hash: "p"},
		{Hash: "z"},
	}
	graph := ComputeGraph(commits)

	if got, want := graph.Rows[1].TopDotted, []bool{true}; !slices.Equal(got, want) {
		t.Errorf("Rows[1].TopDotted = %v, want %v", got, want)
	}
	if got, want := graph.Rows[1].BottomDotted, []bool{false, false}; !slices.Equal(got, want) {
		t.Errorf("Rows[1].BottomDotted = %v, want %v", got, want)
	}
}

func TestFilterCommitsNone(t *testing.T) {
	commits := filterFixture()
	got := FilterCommits(commits, nil, nil)
	if !slices.Equal(commitHashes(got), commitHashes(commits)) {
		t.Errorf("got %v, want %v", commitHashes(got), commitHashes(commits))
	}
}

func TestFilterCommitsInclude(t *testing.T) {
	got := FilterCommits(filterFixture(), []string{"f2"}, nil)
	want := []string{"f2", "f1", "c1"}
	if !slices.Equal(commitHashes(got), want) {
		t.Errorf("got %v, want %v", commitHashes(got), want)
	}
}

func TestFilterCommitsExclude(t *testing.T) {
	got := FilterCommits(filterFixture(), nil, []string{"c3"})
	want := []string{"f2", "f1"}
	if !slices.Equal(commitHashes(got), want) {
		t.Errorf("got %v, want %v", commitHashes(got), want)
	}
}

func TestFilterCommitsIncludeExclude(t *testing.T) {
	// excluded 优先：同时可达的提交会被移除。
	got := FilterCommits(filterFixture(), []string{"f2"}, []string{"f1"})
	want := []string{"f2"}
	if !slices.Equal(commitHashes(got), want) {
		t.Errorf("got %v, want %v", commitHashes(got), want)
	}
}

func TestFilterCommitsUnknownTip(t *testing.T) {
	got := FilterCommits(filterFixture(), []string{"missing"}, nil)
	if len(got) != 0 {
		t.Errorf("got %v, want empty", commitHashes(got))
	}
}

func TestFilterCommitsMissingParents(t *testing.T) {
	// 浅克隆时 parent 可能不在列表里，遍历不能 panic。
	commits := []Commit{{Hash: "x", Parents: []string{"ghost"}}}
	got := FilterCommits(commits, []string{"x"}, nil)
	want := []string{"x"}
	if !slices.Equal(commitHashes(got), want) {
		t.Errorf("got %v, want %v", commitHashes(got), want)
	}
}

func TestUserKey(t *testing.T) {
	tests := []struct{ name, want string }{
		{"John Doe", "john doe"},
		{"john.doe", "john doe"},
		{"john_doe", "john doe"},
		{"JDoe", "jdoe"},
		{"John Q Doe", "john q doe"},
		{"张三", "张三"},
	}
	for _, tt := range tests {
		if got := userKey(tt.name); got != tt.want {
			t.Errorf("userKey(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestFilterCommitsByUser(t *testing.T) {
	commits := []Commit{
		{Hash: "a", Author: "John Doe", Email: "jd@corp.com"},
		{Hash: "b", Author: "jdoe", Email: "John.Doe@Corp.com"}, // 邮箱 @ 前部分归一化后是 john doe
		{Hash: "c", Author: "Johnny", Email: "jd@corp.com"},     // 和 user.email 同前缀，且邮箱已出现过
		{Hash: "d", Author: "Jane", Email: "jd@other.com"},      // 同前缀但邮箱没出现过
		{Hash: "e", Author: "Other", Email: "x@corp.com"},
	}
	got := commitHashes(FilterCommitsByUser(commits, User{Name: "John Doe", Email: "jd@corp.com"}))
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("filtered = %v, want %v", got, want)
	}

	// 只有 name 的虚拟用户按名字匹配，不触发邮箱规则。
	got = commitHashes(FilterCommitsByUser(commits, User{Name: "John Doe"}))
	if want := []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("name-only filtered = %v, want %v", got, want)
	}
}

func TestFilterCommitsByUserNeedsNameMatch(t *testing.T) {
	// 没有名字对得上的作者时，邮箱完全相同也不算。
	commits := []Commit{{Hash: "a", Author: "zhangsan", Email: "zs@corp.com"}}
	if got := commitHashes(FilterCommitsByUser(commits, User{Name: "张三", Email: "zs@corp.com"})); len(got) != 0 {
		t.Errorf("filtered = %v, want empty", got)
	}

	// 非 ASCII 名字按原样比较；名字对上后，同邮箱的其他名字也算。
	commits = append(commits,
		Commit{Hash: "b", Author: "张三", Email: "zs@corp.com"},
		Commit{Hash: "c", Author: "Zhang San", Email: "san@corp.com"},
	)
	got := commitHashes(FilterCommitsByUser(commits, User{Name: "张三", Email: "zs@corp.com"}))
	if want := []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("filtered = %v, want %v", got, want)
	}

	// user 为空时匹配不到任何作者。
	if got := commitHashes(FilterCommitsByUser(commits, User{})); len(got) != 0 {
		t.Errorf("empty user filtered = %v, want empty", got)
	}
}

func TestFilterCommitsByUserLinear(t *testing.T) {
	commits := []Commit{
		userCommit("m1", "o1"),
		{Hash: "o1", Parents: []string{"m2"}},
		userCommit("m2", "m3"),
		userCommit("m3"),
	}
	// 隔着 o1 的连虚线，直接 parent 连实线；保留原 Parents 不变。
	assertFilterCommitsByUser(t, commits, map[string][]string{
		"m1": {"m2?"},
		"m2": {"m3"},
		"m3": {},
	})
	got := FilterCommitsByUser(commits, filterUser)
	if !slices.Equal(got[0].Parents, []string{"o1"}) {
		t.Errorf("m1.Parents = %v, want [o1]", got[0].Parents)
	}
}

func TestFilterCommitsByUserSkipRedundant(t *testing.T) {
	// x 经由隐藏的 h1 连到 u，u 再直连 v；x 经由 h1、h2 也能到 v，但不再重复连 x⇢v。
	commits := []Commit{
		userCommit("x", "h1"),
		{Hash: "h1", Parents: []string{"u", "h2"}},
		userCommit("u", "v"),
		{Hash: "h2", Parents: []string{"v"}},
		userCommit("v"),
	}
	assertFilterCommitsByUser(t, commits, map[string][]string{
		"x": {"u?"},
		"u": {"v"},
		"v": {},
	})
}

func TestFilterCommitsByUserBranches(t *testing.T) {
	// 两条隐藏分支在 base 汇合：a、b 各自虚线连到 base，互不相连。
	commits := []Commit{
		{Hash: "merge", Parents: []string{"h1", "h2"}},
		{Hash: "h2", Parents: []string{"b"}},
		userCommit("b", "h3"),
		{Hash: "h1", Parents: []string{"a"}},
		userCommit("a", "h4"),
		{Hash: "h3", Parents: []string{"base"}},
		{Hash: "h4", Parents: []string{"base"}},
		userCommit("base"),
	}
	assertFilterCommitsByUser(t, commits, map[string][]string{
		"b":    {"base?"},
		"a":    {"base?"},
		"base": {},
	})
}

func TestFreeSlot(t *testing.T) {
	tests := []struct {
		name  string
		lanes []string
		want  int
	}{
		{"empty", nil, 0},
		{"no hole", []string{"a", "b"}, 2},
		{"middle hole", []string{"a", "", "b"}, 1},
		{"first hole", []string{"", "a"}, 0},
		{"all holes", []string{"", "", ""}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := freeSlot(tt.lanes); got != tt.want {
				t.Errorf("freeSlot(%v) = %d, want %d", tt.lanes, got, tt.want)
			}
		})
	}
}

func TestEnsureLen(t *testing.T) {
	tests := []struct {
		name  string
		lanes []string
		idx   int
		want  []string
	}{
		{"shrink is noop", []string{"a"}, 0, []string{"a"}},
		// 补齐到 idx 可用，长度是 idx+1。
		{"grow from nil", nil, 2, []string{"", "", ""}},
		{"grow keeps data", []string{"a", "b"}, 1, []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ensureLen(tt.lanes, tt.idx); !slices.Equal(got, tt.want) {
				t.Errorf("ensureLen(%v, %d) = %q, want %q", tt.lanes, tt.idx, got, tt.want)
			}
		})
	}
}
