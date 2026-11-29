package core

import "os"

// Args 是启动时解析出的命令行参数。
type Args struct {
	Repo  string
	Debug bool
}

// ParseArgs 解析命令行参数；未指定仓库路径时使用当前目录。
func ParseArgs(argv []string) (Args, error) {
	var a Args
	for _, arg := range argv {
		switch arg {
		case "--debug", "-D":
			a.Debug = true
		default:
			if a.Repo == "" {
				a.Repo = arg
			}
		}
	}
	if a.Repo == "" {
		repo, err := os.Getwd()
		if err != nil {
			return Args{}, err
		}
		a.Repo = repo
	}
	return a, nil
}
