package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

func TestRenderANSIDiffStateMachine(t *testing.T) {
	boom := errors.New("diff failed")
	if _, err := renderDiff(core.Diff{}, boom); !errors.Is(err, boom) {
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

	doc, err := renderDiff(core.Diff{Text: "\x1b[32m+ok\x1b[0m\n"}, nil)
	if err != nil || !strings.Contains(doc.Text, "[#008000:-:BDIUR]+ok") {
		t.Errorf("renderDiff = (%+v, %v)", doc, err)
	}
}
