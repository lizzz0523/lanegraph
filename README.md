# lanegraph

English | [简体中文](README.zh-CN.md)

A terminal UI for Git.

![lanegraph](screenshot.png)

## Installation

Requires Go 1.24 or later:

```sh
go install github.com/lizzz0523/lanegraph@latest
```

Or build from source:

```sh
git clone https://github.com/lizzz0523/lanegraph.git
cd lanegraph
go install .
```

The binary is placed in `$GOBIN` (`$(go env GOPATH)/bin` if unset); make sure it is on your `PATH`.

## Usage

```sh
lanegraph            # open the repository in the current directory
lanegraph /path/repo # open a specific repository
lanegraph -e         # show only commits of the current branch (--head-only)
```

Press `?` to show key bindings, `q` to quit.

### Better diff display

lanegraph auto-detects a diff highlighter on `PATH`, preferring `prism`, then `delta`, then `git-split-diffs`:

```sh
go install github.com/lizzz0523/lanegraph/cmd/prism@latest   # or
brew install git-delta                                      # or
npm install -g git-split-diffs
```

Built-in basic highlighting is used when none is installed.

Pass `--colorizer` to prefer a specific one; when the binary is missing, lanegraph falls back to auto-detection:

```sh
lanegraph --colorizer=prism
lanegraph --colorizer=delta
lanegraph --colorizer=split-diffs
```

### Benchmarks

`make bench` runs the three colorizers end-to-end on a synthetic diff. Each iteration includes process startup, so the numbers reflect the per-file cost in lanegraph.

Measured on Apple M2 Pro (macOS, arm64) with `go test ./internal/core -run '^$' -bench 'BenchmarkColorizer' -benchmem`:

| diff | prism | delta | git-split-diffs |
|---|---:|---:|---:|
| small (20 lines) | 9 ms | 17 ms | 137 ms |
| large (4000 lines) | 105 ms | 146 ms | 469 ms |

Side-by-side results are within a few milliseconds of unified. Numbers are indicative; the machine and installed versions affect the results.
