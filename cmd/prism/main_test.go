package main

import (
	"testing"

	"github.com/lizzz0523/lanegraph/internal/diff"
)

func TestParseOpts(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		want diff.Options
	}{
		{"default", nil, diff.Options{Width: 80}},
		{"width equals", []string{"--width=100"}, diff.Options{Width: 100}},
		{"width value", []string{"--width", "100"}, diff.Options{Width: 100}},
		{"side by side", []string{"--side-by-side"}, diff.Options{Width: 80, SideBySide: true}},
		{"combined", []string{"--side-by-side", "--width=120"}, diff.Options{Width: 120, SideBySide: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOpts(tt.argv)
			if err != nil {
				t.Fatalf("parseOpts(%v) error: %v", tt.argv, err)
			}
			if got != tt.want {
				t.Errorf("parseOpts(%v) = %+v, want %+v", tt.argv, got, tt.want)
			}
		})
	}
}

func TestParseOptsErrors(t *testing.T) {
	tests := [][]string{
		{"--width"},
		{"--width=0"},
		{"--width=abc"},
		{"--unknown"},
	}
	for _, argv := range tests {
		if _, err := parseOpts(argv); err == nil {
			t.Errorf("parseOpts(%v) error = nil, want error", argv)
		}
	}
}
