package core

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

type GraphRow struct {
	NodeCol int
	Top     [][2]int
	Bottom  [][2]int
	// TopDotted / BottomDotted 与 Top / Bottom 一一对应，表示这条边中间隔着被过滤掉的提交。
	TopDotted    []bool
	BottomDotted []bool
}

type Graph struct {
	Rows      []GraphRow
	LaneCount int
}

const maxLanes = 24

func ComputeGraph(commits []Commit) Graph {
	rows := make([]GraphRow, 0, len(commits))
	lanes := []string{}
	laneCount := 1
	// dotted 与 lanes 一一对应，记录 lane 上的边是不是虚线
	dotted := []bool{}

	for _, commit := range commits {
		expected := []int{}
		for i := range lanes {
			if lanes[i] == commit.Hash {
				expected = append(expected, i)
			}
		}

		var nodeCol int
		if len(expected) > 0 {
			nodeCol = expected[0]
		} else {
			nodeCol = freeSlot(lanes)
		}

		top := [][2]int{}
		topDotted := []bool{}
		for i := range lanes {
			if lanes[i] == "" {
				continue
			}
			if slices.Contains(expected, i) {
				top = append(top, [2]int{i, nodeCol})
			} else {
				top = append(top, [2]int{i, i})
			}
			topDotted = append(topDotted, dotted[i])
		}

		for _, i := range expected {
			lanes[i] = ""
		}
		if nodeCol < len(lanes) {
			lanes[nodeCol] = ""
		}

		parentCols := []int{}
		for i, link := range commit.links() {
			parent := link.Parent
			// 第一个 parent 始终沿用节点所在 lane，保持主线连续；
			// 若该 parent 已在其他 lane 中，会在它自己那一行汇合
			parentCol := nodeCol
			if i > 0 {
				parentCol = slices.IndexFunc(lanes, func(lane string) bool { return lane == parent })
				if parentCol == -1 {
					parentCol = freeSlot(lanes)
				}
			}
			dotted = ensureLen(dotted, parentCol)
			lanes = ensureLen(lanes, parentCol)
			// 多条边汇入同一 lane 时，只要有一条是实线就画实线
			dotted[parentCol] = link.Dotted && (lanes[parentCol] != parent || dotted[parentCol])
			lanes[parentCol] = parent
			if !slices.Contains(parentCols, parentCol) {
				parentCols = append(parentCols, parentCol)
			}
		}

		bottom := [][2]int{}
		bottomDotted := []bool{}
		for i := range lanes {
			if lanes[i] == "" {
				continue
			}
			if slices.Contains(parentCols, i) {
				bottom = append(bottom, [2]int{nodeCol, i})
			} else {
				bottom = append(bottom, [2]int{i, i})
			}
			bottomDotted = append(bottomDotted, dotted[i])
		}

		for len(lanes) > 0 && lanes[len(lanes)-1] == "" {
			lanes = lanes[:len(lanes)-1]
		}
		dotted = dotted[:len(lanes)]

		for _, edge := range slices.Concat(top, bottom) {
			laneCount = max(laneCount, edge[0]+1, edge[1]+1)
		}
		laneCount = max(laneCount, nodeCol+1, len(lanes))

		rows = append(rows, GraphRow{NodeCol: nodeCol, Top: top, Bottom: bottom, TopDotted: topDotted, BottomDotted: bottomDotted})
	}

	return Graph{Rows: rows, LaneCount: min(maxLanes, max(1, laneCount))}
}

// FilterCommits 返回从 included 可达、且不从 excluded 可达的提交，保持输入顺序。
// included 为空时不限制起点；excluded 优先，同时命中两边的提交会被移除。
func FilterCommits(commits []Commit, included, excluded []string) []Commit {
	if len(included) == 0 && len(excluded) == 0 {
		return commits
	}

	parents := make(map[string][]string, len(commits))
	for _, commit := range commits {
		parents[commit.Hash] = commit.Parents
	}

	reachable := func(tips []string) map[string]bool {
		seen := make(map[string]bool)
		stack := append([]string(nil), tips...)
		for len(stack) > 0 {
			hash := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[hash] {
				continue
			}
			seen[hash] = true
			stack = append(stack, parents[hash]...)
		}
		return seen
	}

	keep := make(map[string]bool, len(commits))
	if len(included) == 0 {
		for _, commit := range commits {
			keep[commit.Hash] = true
		}
	} else {
		keep = reachable(included)
	}
	for hash := range reachable(excluded) {
		delete(keep, hash)
	}

	filtered := make([]Commit, 0, len(keep))
	for _, commit := range commits {
		if keep[commit.Hash] {
			filtered = append(filtered, commit)
		}
	}
	return filtered
}

// FilterCommitsByUser 返回作者属于 user 的提交，保持输入顺序，并为它们设置 graph 用的 Links。
// 连线规则同 IntelliJ VCS Log 的 DottedFilterEdgesGenerator：直接 parent 仍可见时连实线；
// 隔着被隐藏的提交时，每个提交最多向上、向下各连一条虚线到最近的可见提交，
// 已能经由相邻的可见提交连到同一个提交时不再重复连。
func FilterCommitsByUser(commits []Commit, user User) []Commit {
	matched := matchingAuthors(commitAuthors(commits), user)
	rows := make(map[string]int, len(commits))
	for i, commit := range commits {
		rows[commit.Hash] = i
	}
	visible := make([]bool, len(commits))
	ups := make([][]int, len(commits))   // 列表中的 child 行
	downs := make([][]int, len(commits)) // 列表中的 parent 行
	for i, commit := range commits {
		visible[i] = matched[commit.author()]
		for _, parent := range commit.Parents {
			if j, ok := rows[parent]; ok {
				downs[i] = append(downs[i], j)
				ups[j] = append(ups[j], i)
			}
		}
	}

	dotted := make([][]int, len(commits)) // 每个可见提交向下连的虚线 parent 行
	addDotted := func(a, b int) {
		up, down := min(a, b), max(a, b)
		if !slices.Contains(downs[up], down) && !slices.Contains(dotted[up], down) {
			dotted[up] = append(dotted[up], down)
		}
	}

	// numbers 在隐藏提交上记录经由隐藏提交能到达的最近可见提交；
	// 在可见提交上记录它已经连到的提交，用来跳过重复的虚线。
	numbers := make([]int, len(commits))
	for i := range commits {
		nearest, adjacent := math.MinInt, math.MinInt
		for _, up := range ups[i] {
			switch {
			case !visible[i] && visible[up]:
				nearest = max(nearest, up)
			case visible[up]:
				adjacent = max(adjacent, numbers[up])
			default:
				nearest = max(nearest, numbers[up])
			}
		}
		if visible[i] && nearest != adjacent && nearest != math.MinInt {
			addDotted(nearest, i)
			numbers[i] = nearest
		} else if visible[i] {
			numbers[i] = adjacent
		} else {
			numbers[i] = nearest
		}
	}
	for i := len(commits) - 1; i >= 0; i-- {
		nearest, adjacent := math.MaxInt, math.MaxInt
		for _, down := range downs[i] {
			switch {
			case !visible[i] && visible[down]:
				nearest = min(nearest, down)
			case visible[down]:
				adjacent = min(adjacent, numbers[down])
			default:
				nearest = min(nearest, numbers[down])
			}
		}
		if visible[i] && nearest != adjacent && nearest != math.MaxInt {
			addDotted(i, nearest)
			numbers[i] = nearest
		} else if visible[i] {
			numbers[i] = adjacent
		} else {
			numbers[i] = nearest
		}
	}

	filtered := make([]Commit, 0, len(commits))
	for i, commit := range commits {
		if !visible[i] {
			continue
		}
		links := make([]CommitLink, 0, len(downs[i])+len(dotted[i]))
		for _, j := range downs[i] {
			if visible[j] {
				links = append(links, CommitLink{Parent: commits[j].Hash})
			}
		}
		slices.Sort(dotted[i])
		for _, j := range dotted[i] {
			links = append(links, CommitLink{Parent: commits[j].Hash, Dotted: true})
		}
		commit.Links = links
		filtered = append(filtered, commit)
	}
	return filtered
}

// commitAuthors 返回 commits 中出现过的作者身份，按首次出现顺序去重。
func commitAuthors(commits []Commit) []User {
	seen := make(map[User]bool)
	authors := make([]User, 0, len(commits))
	for _, commit := range commits {
		author := commit.author()
		if !seen[author] {
			seen[author] = true
			authors = append(authors, author)
		}
	}
	return authors
}

// userNamePattern 和 printablePattern 与 IntelliJ VcsUserUtil 一致：
// 两段式名字（John Doe、john.doe 等）统一成 "john doe"，其余可打印 ASCII 名字只转小写。
var (
	userNamePattern  = regexp.MustCompile(`^(\w+)[[:punct:]\s](\w+)$`)
	printablePattern = regexp.MustCompile(`^[ -~]*$`)
)

// userKey 按 IntelliJ VcsUserUtil.getNameInStandardForm 归一化名字。
func userKey(name string) string {
	if m := userNamePattern.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]) + " " + strings.ToLower(m[2])
	}
	if printablePattern.MatchString(name) {
		return strings.ToLower(name)
	}
	return name
}

// emailName 返回邮箱 @ 前的部分；没有 @ 或 @ 在开头时返回 false。
func emailName(email string) (string, bool) {
	at := strings.Index(email, "@")
	if at <= 0 {
		return "", false
	}
	return email[:at], true
}

// matchingAuthors 返回 authors 中属于 user 的作者集合，规则同 Android Studio 的 User: me：
// 名字或邮箱 @ 前部分归一化后与 user.Name 相同的作者；
// 以及邮箱 @ 前部分与 user.Email 的相同、且邮箱已在前一组作者中出现过的作者。
// 作者按名字和小写邮箱区分。
func matchingAuthors(authors []User, user User) map[User]bool {
	resolve := func(name string) []User {
		key := userKey(name)
		var users []User
		for _, author := range authors {
			local, ok := emailName(author.Email)
			if (author.Name != "" && userKey(author.Name) == key) || (ok && userKey(local) == key) {
				users = append(users, author)
			}
		}
		return users
	}

	matched := make(map[User]bool)
	emails := make(map[string]bool)
	for _, author := range resolve(user.Name) {
		matched[author] = true
		emails[author.Email] = true
	}
	// 只按邮箱 @ 前部分会把 ivan@a.com 和 ivan@b.com 当成同一个人，所以要求邮箱已经出现过。
	if local, ok := emailName(user.Email); ok {
		for _, author := range resolve(local) {
			if emails[author.Email] {
				matched[author] = true
			}
		}
	}
	return matched
}

func freeSlot(lanes []string) int {
	slot := slices.IndexFunc(lanes, func(lane string) bool { return lane == "" })
	if slot != -1 {
		return slot
	}
	return len(lanes)
}

func ensureLen[T any](lanes []T, idx int) []T {
	var zero T
	for idx >= len(lanes) {
		lanes = append(lanes, zero)
	}
	return lanes
}
