package core

import "os"

// Args 是启动时解析出的命令行参数。
type Args struct {
	Path  string
	Debug bool
}

// ParseArgs 解析命令行参数；未指定路径时使用当前目录。
func ParseArgs(argv []string) (Args, error) {
	var a Args
	for _, arg := range argv {
		switch arg {
		case "--debug", "-D":
			a.Debug = true
		default:
			if a.Path == "" {
				a.Path = arg
			}
		}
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
