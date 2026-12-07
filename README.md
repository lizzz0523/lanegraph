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

### Diff display

Diff rendering is built in: syntax highlighting, side-by-side view, word-level emphasis, and full-file context. No external highlighter or extra command is required.
