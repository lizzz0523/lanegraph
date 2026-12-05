package core

import (
	"os"
	"testing"
)

func TestParseArgs(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		argv []string
		want Args
	}{
		{"default", nil, Args{Path: cwd}},
		{"debug", []string{"--debug"}, Args{Path: cwd, Debug: true}},
		{"short debug", []string{"-D"}, Args{Path: cwd, Debug: true}},
		{"head only", []string{"--head-only"}, Args{Path: cwd, HeadOnly: true}},
		{"short head only", []string{"-e"}, Args{Path: cwd, HeadOnly: true}},
		{"combined short", []string{"-eD"}, Args{Path: cwd, Debug: true, HeadOnly: true}},
		{"combined short reversed", []string{"-De"}, Args{Path: cwd, Debug: true, HeadOnly: true}},
		{"colorizer equals", []string{"--colorizer=delta"}, Args{Path: cwd, Colorizer: ColorizerDelta}},
		{"colorizer value", []string{"--colorizer", "split-diffs"}, Args{Path: cwd, Colorizer: ColorizerSplitDiff}},
		{"colorizer prism", []string{"--colorizer=prism"}, Args{Path: cwd, Colorizer: ColorizerPrism}},
		{"path", []string{"/tmp/repo"}, Args{Path: "/tmp/repo"}},
		{"flag after path", []string{"/tmp/repo", "--colorizer=delta"}, Args{Path: "/tmp/repo", Colorizer: ColorizerDelta}},
		{"flag before path", []string{"--colorizer=delta", "/tmp/repo"}, Args{Path: "/tmp/repo", Colorizer: ColorizerDelta}},
		{"debug after path", []string{"/tmp/repo", "-D"}, Args{Path: "/tmp/repo", Debug: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseArgs(tt.argv)
			if err != nil {
				t.Fatalf("ParseArgs(%v) error: %v", tt.argv, err)
			}
			if got != tt.want {
				t.Errorf("ParseArgs(%v) = %+v, want %+v", tt.argv, got, tt.want)
			}
		})
	}
}

func TestParseArgsColorizerMissingValue(t *testing.T) {
	if _, err := ParseArgs([]string{"--colorizer"}); err == nil {
		t.Error("ParseArgs(--colorizer) error = nil, want error")
	}
}

func TestParseArgsUnknownShortFlag(t *testing.T) {
	if _, err := ParseArgs([]string{"-x"}); err == nil {
		t.Error("ParseArgs(-x) error = nil, want error")
	}
}

func TestParseArgsColorizerUnknown(t *testing.T) {
	if _, err := ParseArgs([]string{"--colorizer=foo"}); err == nil {
		t.Error("ParseArgs(--colorizer=foo) error = nil, want error")
	}
}
