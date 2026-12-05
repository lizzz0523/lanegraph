# lanegraph

[English](README.md) | 简体中文

一个在终端里操作 Git 的 TUI 工具。

![lanegraph](screenshot.png)

## 安装

需要 Go 1.24 或以上版本：

```sh
go install github.com/lizzz0523/lanegraph@latest
```

也可以克隆仓库后本地安装：

```sh
git clone https://github.com/lizzz0523/lanegraph.git
cd lanegraph
go install .
```

安装后二进制位于 `$GOBIN`（未设置时为 `$(go env GOPATH)/bin`），确保该目录在 `PATH` 中。

## 使用

```sh
lanegraph            # 打开当前目录所在仓库
lanegraph /path/repo # 打开指定仓库
lanegraph -e         # 只显示当前分支的提交（--head-only）
```

按 `?` 查看快捷键，按 `q` 退出。

### 更好的 diff 显示

lanegraph 会自动探测 `PATH` 中的 diff 着色器，优先使用 `prism`，其次 `delta`，再次 `git-split-diffs`：

```sh
go install github.com/lizzz0523/lanegraph/cmd/prism@latest   # 或
brew install git-delta                                      # 或
npm install -g git-split-diffs
```

未安装时使用内置的基础着色。

可以用 `--colorizer` 指定优先使用的着色器；本地没有对应命令时退回自动探测：

```sh
lanegraph --colorizer=prism
lanegraph --colorizer=delta
lanegraph --colorizer=split-diffs
```

### 性能对比

`make bench` 会用同一份合成 diff 对三个着色器做端到端测试。每次迭代都包含进程启动，因此反映的是 lanegraph 切换文件时的真实成本。

在 Apple M2 Pro（macOS，arm64）上执行 `go test ./internal/core -run '^$' -bench 'BenchmarkColorizer' -benchmem` 的结果：

| diff | prism | delta | git-split-diffs |
|---|---:|---:|---:|
| small（20 行） | 9ms | 17ms | 137ms |
| large（4000 行） | 105ms | 146ms | 469ms |

side-by-side 与 unified 的差异在几毫秒内。数字仅供参考，实际结果取决于机器和安装的版本。
