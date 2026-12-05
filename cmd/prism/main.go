package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/diff"
)

func main() {
	options, err := parseOpts(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "prism:", err)
		os.Exit(2)
	}

	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "prism:", err)
		os.Exit(1)
	}
	fmt.Print(diff.Render(string(input), options))
}

// parseOpts 解析 prism 的命令行参数。
func parseOpts(argv []string) (diff.Options, error) {
	options := diff.Options{Width: 80}

	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--side-by-side":
			options.SideBySide = true
		case strings.HasPrefix(arg, "--width="):
			value := strings.TrimPrefix(arg, "--width=")
			width, err := strconv.Atoi(value)
			if err != nil || width <= 0 {
				return diff.Options{}, fmt.Errorf("invalid --width value %q", value)
			}
			options.Width = width
		case arg == "--width":
			i++
			if i >= len(argv) {
				return diff.Options{}, errors.New("--width requires a value")
			}
			width, err := strconv.Atoi(argv[i])
			if err != nil || width <= 0 {
				return diff.Options{}, fmt.Errorf("invalid --width value %q", argv[i])
			}
			options.Width = width
		default:
			return diff.Options{}, fmt.Errorf("unknown argument %q", arg)
		}
	}
	return options, nil
}
