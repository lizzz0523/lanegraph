package core

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Args 是启动时解析出的命令行参数。
type Args struct {
	Path      string
	Debug     bool
	Colorizer DiffColorizer // 优先使用的 diff 着色器；零值为 split-diffs
}

// ParseArgs 解析命令行参数；未指定路径时使用当前目录。
func ParseArgs(argv []string) (Args, error) {
	var a Args
	var colorizer string
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--debug" || arg == "-D":
			a.Debug = true
		case strings.HasPrefix(arg, "--colorizer="):
			colorizer = strings.TrimPrefix(arg, "--colorizer=")
		case arg == "--colorizer":
			i++
			if i >= len(argv) {
				return Args{}, errors.New("--colorizer requires a value")
			}
			colorizer = argv[i]
		default:
			if a.Path == "" {
				a.Path = arg
			}
		}
	}

	switch colorizer {
	case "":
	case "split-diffs":
		a.Colorizer = ColorizerSplitDiff
	case "delta":
		a.Colorizer = ColorizerDelta
	case "prism":
		a.Colorizer = ColorizerPrism
	default:
		return Args{}, fmt.Errorf("unknown diff colorizer %q (want prism, split-diffs or delta)", colorizer)
	}
	if a.Path == "" {
		dir, err := os.Getwd()
		if err != nil {
			return Args{}, err
		}
		a.Path = dir
	}
	return a, nil
}
