package core

import (
	"slices"
	"testing"
)

func TestBranchLocalName(t *testing.T) {
	tests := []struct {
		name   string
		branch Branch
		want   string
	}{
		{"local", Branch{Name: "main"}, "main"},
		{"remote", Branch{Name: "origin/main", Remote: true, RemoteName: "origin"}, "main"},
		{"remote nested", Branch{Name: "origin/feature/x", Remote: true, RemoteName: "origin"}, "feature/x"},
		{"remote without name", Branch{Name: "origin/main", Remote: true}, "main"},
		{"remote without slash", Branch{Name: "main", Remote: true}, "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.branch.LocalName(); got != tt.want {
				t.Errorf("LocalName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShortHash(t *testing.T) {
	tests := []struct {
		hash string
		want string
	}{
		{"", ""},
		{"abc", "abc"},
		{"abcdefg", "abcdefg"},
		{"abcdefgh", "abcdefg"},
	}
	for _, tt := range tests {
		t.Run(tt.hash, func(t *testing.T) {
			if got := shortHash(tt.hash); got != tt.want {
				t.Errorf("shortHash(%q) = %q, want %q", tt.hash, got, tt.want)
			}
			if got := (Commit{Hash: tt.hash}).ShortHash(); got != tt.want {
				t.Errorf("Commit.ShortHash(%q) = %q, want %q", tt.hash, got, tt.want)
			}
		})
	}
}

func TestCommitDiffBase(t *testing.T) {
	compare := &Commit{Hash: "base"}
	tests := []struct {
		name    string
		commit  Commit
		compare *Commit
		want    string
	}{
		{"explicit compare wins", Commit{Hash: "c", Parents: []string{"p1", "p2"}}, compare, "base"},
		{"first parent", Commit{Hash: "c", Parents: []string{"p1", "p2"}}, nil, "p1"},
		{"root commit", Commit{Hash: "c"}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.commit.diffBase(tt.compare); got != tt.want {
				t.Errorf("diffBase() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommitLinkedParent(t *testing.T) {
	tests := []struct {
		name   string
		commit Commit
		want   string
	}{
		{"first parent", Commit{Hash: "c", Parents: []string{"p1", "p2"}}, "p1"},
		{"root commit", Commit{Hash: "c"}, ""},
		{"dotted link", Commit{Hash: "c", Parents: []string{"h"}, Links: []CommitLink{{Parent: "p1", Dotted: true}}}, "p1"},
		{"no visible link", Commit{Hash: "c", Parents: []string{"h"}, Links: []CommitLink{}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.commit.LinkedParent(); got != tt.want {
				t.Errorf("LinkedParent() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseCommitRefs(t *testing.T) {
	tests := []struct {
		name string
		refs string
		want []CommitRef
	}{
		{"empty", "", nil},
		{"head branch", "HEAD -> refs/heads/main", []CommitRef{
			{Label: "main", Local: "main", Head: true},
		}},
		{"local branch", "refs/heads/feature", []CommitRef{
			{Label: "feature", Local: "feature"},
		}},
		{"remote branch", "refs/remotes/origin/main", []CommitRef{
			{Label: "origin/main", Remote: "main"},
		}},
		{"remote branch with slash", "refs/remotes/upstream/foo/bar", []CommitRef{
			{Label: "upstream/foo/bar", Remote: "foo/bar"},
		}},
		{"tag", "tag: refs/tags/v1.0", []CommitRef{
			{Label: "tag: v1.0"},
		}},
		{"multiple", "HEAD -> refs/heads/main, tag: refs/tags/v1", []CommitRef{
			{Label: "main", Local: "main", Head: true},
			{Label: "tag: v1"},
		}},
		{"unknown format", "weird", []CommitRef{
			{Label: "weird"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseCommitRefs(tt.refs); !slices.Equal(got, tt.want) {
				t.Errorf("parseCommitRefs(%q) = %+v, want %+v", tt.refs, got, tt.want)
			}
		})
	}
}

func TestResetModeString(t *testing.T) {
	tests := []struct {
		mode ResetMode
		want string
	}{
		{ResetSoft, "soft"},
		{ResetMixed, "mixed"},
		{ResetHard, "hard"},
		{ResetMode(3), "unknown(3)"},
	}
	for _, tt := range tests {
		if got := tt.mode.String(); got != tt.want {
			t.Errorf("ResetMode(%d).String() = %q, want %q", tt.mode, got, tt.want)
		}
	}
}

func TestMergeModeString(t *testing.T) {
	tests := []struct {
		mode MergeMode
		want string
	}{
		{MergeFF, "ff"},
		{MergeNoFF, "no-ff"},
		{MergeSquash, "squash"},
		{MergeMode(3), "unknown(3)"},
	}
	for _, tt := range tests {
		if got := tt.mode.String(); got != tt.want {
			t.Errorf("MergeMode(%d).String() = %q, want %q", tt.mode, got, tt.want)
		}
	}
}

func TestFileChangePaths(t *testing.T) {
	if got := (FileChange{Path: "a.go"}).paths(); !slices.Equal(got, []string{"a.go"}) {
		t.Errorf("paths() = %v, want [a.go]", got)
	}
	got := (FileChange{Path: "new.go", OldPath: "old.go"}).paths()
	if want := []string{"old.go", "new.go"}; !slices.Equal(got, want) {
		t.Errorf("paths() = %v, want %v", got, want)
	}
}

func TestParseNameStatus(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   []FileChange
	}{
		{"empty", "", nil},
		{"modified", "M\x00a.go\x00", []FileChange{
			{Status: "M", Path: "a.go"},
		}},
		{"multiple", "M\x00a.go\x00A\x00b.go\x00", []FileChange{
			{Status: "M", Path: "a.go"},
			{Status: "A", Path: "b.go"},
		}},
		{"rename", "R100\x00old.go\x00new.go\x00", []FileChange{
			{Status: "R100", OldPath: "old.go", Path: "new.go"},
		}},
		{"copy", "C75\x00old.go\x00new.go\x00", []FileChange{
			{Status: "C75", OldPath: "old.go", Path: "new.go"},
		}},
		{"truncated rename", "R100\x00old.go", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseNameStatus(tt.output, ScopeCommit); !slices.Equal(got, tt.want) {
				t.Errorf("parseNameStatus(%q) = %+v, want %+v", tt.output, got, tt.want)
			}
		})
	}
}

func TestParseNameStatusScope(t *testing.T) {
	got := parseNameStatus("M\x00a.go\x00", ScopeStaged)
	if len(got) != 1 || got[0].Scope != ScopeStaged {
		t.Errorf("got %+v, want one ScopeStaged change", got)
	}
}

func TestDiffOptionsString(t *testing.T) {
	tests := []struct {
		name    string
		options DiffOptions
		want    string
	}{
		{
			name: "zero",
			want: "false\x00false\x000\x000",
		},
		{
			name: "all fields",
			options: DiffOptions{
				IgnoreWhitespace: true,
				SideBySide:       true,
				ContextSize:      10,
				Width:            80,
			},
			want: "true\x00true\x0010\x0080",
		},
		{
			name:    "full context",
			options: DiffOptions{ContextSize: FullDiffContextSize},
			want:    "false\x00false\x001000000\x000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.options.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDiffArgs(t *testing.T) {
	tests := []struct {
		name    string
		command []string
		options DiffOptions
		rest    []string
		want    []string
	}{
		{"without whitespace", []string{"diff"}, DiffOptions{}, []string{"a", "b"}, []string{"diff", "a", "b"}},
		{"with whitespace", []string{"diff", "--no-color"}, DiffOptions{IgnoreWhitespace: true}, []string{"a"}, []string{"diff", "--no-color", "-w", "a"}},
		{"with context", []string{"diff"}, DiffOptions{ContextSize: 10}, []string{"a"}, []string{"diff", "--unified=10", "a"}},
		{"full context", []string{"diff"}, DiffOptions{ContextSize: FullDiffContextSize}, []string{"a"}, []string{"diff", "--unified=1000000", "a"}},
		{"no rest", []string{"show"}, DiffOptions{}, nil, []string{"show"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := diffArgs(tt.command, tt.options, tt.rest...); !slices.Equal(got, tt.want) {
				t.Errorf("diffArgs() = %v, want %v", got, tt.want)
			}
		})
	}
}
