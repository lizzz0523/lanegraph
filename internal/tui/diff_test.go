package tui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"
	"github.com/lizzz0523/lanegraph/internal/diff"

	"github.com/rivo/tview"
)

func TestRenderANSIDiffStateMachine(t *testing.T) {
	boom := errors.New("diff failed")
	if _, err := renderDiff(context.Background(), nil, core.Diff{}, boom); !errors.Is(err, boom) {
		t.Errorf("renderDiff error = %v, want boom", err)
	}

	// 1. renderANSIDiff：清理 \r 与首尾换行、跳过 OSC（BEL 和 ST 结尾）、转义方括号、跨行重发完整样式。
	raw := "\n\x1b]8;;https://example.com\x07link\x1b]8;;\x1b\\" +
		"\x1b[1;31m[a]\r\nnext\x1b[0m\n\n"
	out := renderANSIDiff(raw)
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("renderANSIDiff lines = %d (%q), want 2", len(lines), out)
	}
	if strings.Contains(out, "https://") || strings.Contains(out, "\r") {
		t.Errorf("OSC or CR leaked into output: %q", out)
	}
	if !strings.Contains(lines[0], tview.Escape("[a]")) {
		t.Errorf("brackets not escaped in line 0: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "[#800000:-:bDIUR]") {
		t.Errorf("second line did not re-emit active SGR style: %q", lines[1])
	}

	// 2. applySGR + ansi256ToHex + colorTag：16 色、256 色立方体/灰阶、24 位 RGB（含钳制）及属性开关。
	var s ansiStyle
	s.applySGR("1;3;38;5;196;48;5;240")
	if s.colorTag() != "[#ff0000:#585858:bDiUR]" {
		t.Errorf("256-color SGR tag = %q, want [#ff0000:#585858:bDiUR]", s.colorTag())
	}
	s.applySGR("22;23;38;2;10;20;300;102")
	if s.colorTag() != "[#0a14ff:#00ff00:BDIUR]" {
		t.Errorf("RGB+bright-bg SGR tag = %q, want [#0a14ff:#00ff00:BDIUR]", s.colorTag())
	}
	s.applySGR("39;49;4;7")
	if s.colorTag() != "[-:-:BDIur]" {
		t.Errorf("fg/bg reset + underline/reverse = %q, want [-:-:BDIur]", s.colorTag())
	}
	s.applySGR("")
	if s.colorTag() != "[-:-:BDIUR]" {
		t.Errorf("empty SGR reset = %q, want [-:-:BDIUR]", s.colorTag())
	}

	doc, err := renderDiff(context.Background(), nil, core.Diff{Document: diff.Document{Text: "\x1b[32m+ok\x1b[0m\n"}}, nil)
	if err != nil || !strings.Contains(doc.Text, "[#008000:-:BDIUR]+ok") {
		t.Errorf("renderDiff = (%+v, %v)", doc, err)
	}
}

func TestBuildImagePanes(t *testing.T) {
	oldSide := &core.ImageSide{Key: "old", Format: "png", Width: 10, Height: 8, Size: 100}
	newSide := &core.ImageSide{Key: "new", Format: "jpeg", Width: 20, Height: 16, Size: 2048}

	if got := buildImagePanes(nil); got != nil {
		t.Fatalf("nil = %+v, want nil", got)
	}
	if got := buildImagePanes(&core.ImageDiff{}); got != nil {
		t.Fatalf("empty = %+v, want nil", got)
	}

	both := buildImagePanes(&core.ImageDiff{Old: oldSide, New: newSide})
	if len(both) != 2 || both[0].label != "Old" || both[0].labelColor != colorDanger.cell ||
		both[1].label != "New" || both[1].labelColor != colorSuccess.cell ||
		both[0].meta != "PNG 10×8 · 100 B" || both[1].meta != "JPEG 20×16 · 2.0 KiB" {
		t.Errorf("both = %+v", both)
	}

	added := buildImagePanes(&core.ImageDiff{New: newSide, Added: true})
	if len(added) != 1 || added[0].label != "Added" || added[0].labelColor != colorSuccess.cell || added[0].key != "new" {
		t.Errorf("added = %+v", added)
	}

	deleted := buildImagePanes(&core.ImageDiff{Old: oldSide, Deleted: true})
	if len(deleted) != 1 || deleted[0].label != "Deleted" || deleted[0].labelColor != colorDanger.cell || deleted[0].key != "old" {
		t.Errorf("deleted = %+v", deleted)
	}

	// 修改文件只有一侧是图片时不能误标为 Added / Deleted。
	modifiedNew := buildImagePanes(&core.ImageDiff{New: newSide})
	if len(modifiedNew) != 1 || modifiedNew[0].label != "New" || modifiedNew[0].labelColor != colorSuccess.cell {
		t.Errorf("modified new-only = %+v", modifiedNew)
	}
	modifiedOld := buildImagePanes(&core.ImageDiff{Old: oldSide})
	if len(modifiedOld) != 1 || modifiedOld[0].label != "Old" || modifiedOld[0].labelColor != colorDanger.cell {
		t.Errorf("modified old-only = %+v", modifiedOld)
	}
}

func TestRenderDiffPreparesImages(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	side := &core.ImageSide{Repo: dir, Worktree: "a.png", Key: "img-a", Format: "png", Width: 4, Height: 4, Size: int64(buf.Len())}
	raw := core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{New: side}}

	// images 为 nil 或未启用时不应触发 Prepare。
	store := newImageStore()
	if _, err := renderDiff(context.Background(), store, raw, nil); err != nil {
		t.Fatalf("renderDiff disabled: %v", err)
	}
	if store.Has("img-a") {
		t.Error("disabled image store should not prepare image")
	}

	// 启用后应在返回前完成 Prepare。
	store.SetEnabled(true)
	if _, err := renderDiff(context.Background(), store, raw, nil); err != nil {
		t.Fatalf("renderDiff enabled: %v", err)
	}
	if !store.Has("img-a") {
		t.Error("enabled image store should have prepared img-a")
	}
}
