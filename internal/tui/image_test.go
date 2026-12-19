package tui

import (
	"bytes"
	"container/list"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

type kgpFrame struct {
	header  string
	payload string
}

// parseKGPFrames 解析 APC \x1b_G<header>[;<payload>]\x1b\\ 帧序列。
func parseKGPFrames(t *testing.T, raw string) []kgpFrame {
	t.Helper()
	var frames []kgpFrame
	rest := raw
	for len(rest) > 0 {
		if !strings.HasPrefix(rest, "\x1b_G") {
			t.Fatalf("unexpected KGP prefix in %q", rest[:min(len(rest), 32)])
		}
		rest = rest[3:]
		end := strings.Index(rest, "\x1b\\")
		if end < 0 {
			t.Fatalf("unterminated KGP frame in %q", rest[:min(len(rest), 32)])
		}
		body := rest[:end]
		rest = rest[end+2:]
		header, payload, _ := strings.Cut(body, ";")
		frames = append(frames, kgpFrame{header: header, payload: payload})
	}
	return frames
}

func TestSupportsImagePreview(t *testing.T) {
	tests := []struct {
		name   string
		colors int
		env    map[string]string
		want   bool
	}{
		{"ghostty_term_program", 1 << 24, map[string]string{"TERM_PROGRAM": "ghostty"}, true},
		{"ghostty_resources", 1 << 24, map[string]string{"GHOSTTY_RESOURCES_DIR": "/opt/ghostty"}, true},
		{"rex_term_program", 1 << 24, map[string]string{"TERM_PROGRAM": "rex"}, true},
		{"rex_term", 1 << 24, map[string]string{"TERM": "xterm-rex"}, true},
		{"kitty_window_id", 1 << 24, map[string]string{"KITTY_WINDOW_ID": "1"}, true},
		{"kitty_term", 1 << 24, map[string]string{"TERM": "xterm-kitty"}, true},
		{"iterm2_disabled", 1 << 24, map[string]string{"TERM_PROGRAM": "iTerm.app"}, false},
		{"unknown_disabled", 1 << 24, map[string]string{"TERM": "xterm-256color"}, false},
		{"256_colors_disabled", 256, map[string]string{"TERM_PROGRAM": "ghostty"}, false},
		{"tmux_disabled", 1 << 24, map[string]string{"TERM_PROGRAM": "ghostty", "TMUX": "/tmp/tmux"}, false},
		{"screen_disabled", 1 << 24, map[string]string{"KITTY_WINDOW_ID": "1", "STY": "1234.pts"}, false},
	}

	keys := []string{"TMUX", "STY", "KITTY_WINDOW_ID", "TERM", "TERM_PROGRAM", "GHOSTTY_RESOURCES_DIR"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range keys {
				t.Setenv(k, "")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			if got := supportsImagePreview(tt.colors); got != tt.want {
				t.Errorf("supportsImagePreview() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestImageStoreUploadPlacementEvictionAndReset(t *testing.T) {
	store := newImageStore()

	// 未上传过图片时 Reset 不应输出任何序列；非法参数返回 false。
	var out bytes.Buffer
	store.Reset(&out)
	if out.Len() != 0 {
		t.Fatalf("Reset with empty store wrote %q, want empty", out.String())
	}
	if _, ok := store.EnsurePlacement("", 2, 2); ok {
		t.Error("empty key EnsurePlacement should fail")
	}
	if _, ok := store.EnsurePlacement("missing", 2, 2); ok {
		t.Error("unprepared key EnsurePlacement should fail")
	}
	if _, ok := store.EnsurePlacement("missing", 0, 2); ok {
		t.Error("zero cols EnsurePlacement should fail")
	}

	// >= 9000 字节确保 base64 >= 12000 字符 -> 至少 3 个分块（首块 m=1、中间块 m=1、末块 m=0）。
	rawPNG := make([]byte, 9000)
	for i := range rawPNG {
		rawPNG[i] = byte(i*37 + 13)
	}
	store.putPrepared(preparedImage{key: "big", png: rawPNG, width: 10, height: 10})

	id, ok := store.EnsurePlacement("big", 6, 3)
	if !ok || id != 1 {
		t.Fatalf("EnsurePlacement(big) = (%d, %v), want (1, true)", id, ok)
	}
	store.Flush(&out)
	frames := parseKGPFrames(t, out.String())
	if len(frames) < 4 {
		t.Fatalf("expected at least 3 upload chunks + 1 placement, got %d frames", len(frames))
	}
	if frames[0].header != "a=t,f=100,t=d,i=1,q=2,m=1" {
		t.Errorf("first frame header = %q", frames[0].header)
	}
	if frames[1].header != "m=1" {
		t.Errorf("middle frame header = %q, want m=1", frames[1].header)
	}
	lastUpload := len(frames) - 2
	if frames[lastUpload].header != "m=0" {
		t.Errorf("last upload chunk header = %q, want m=0", frames[lastUpload].header)
	}
	if frames[len(frames)-1].header != "a=p,U=1,i=1,p=1,c=6,r=3,q=2" {
		t.Errorf("placement frame header = %q", frames[len(frames)-1].header)
	}
	var b64 strings.Builder
	for _, f := range frames[:lastUpload+1] {
		b64.WriteString(f.payload)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil || !bytes.Equal(decoded, rawPNG) {
		t.Fatalf("reassembled upload mismatch: err=%v len=%d want=%d", err, len(decoded), len(rawPNG))
	}

	// 相同尺寸再次 EnsurePlacement 不产生新序列；resize 只重发 placement。
	out.Reset()
	if id2, ok := store.EnsurePlacement("big", 6, 3); !ok || id2 != id {
		t.Fatalf("repeated EnsurePlacement = (%d, %v), want (%d, true)", id2, ok, id)
	}
	store.Flush(&out)
	if out.Len() != 0 {
		t.Errorf("repeated same-size EnsurePlacement wrote %q, want empty", out.String())
	}
	if id3, ok := store.EnsurePlacement("big", 8, 4); !ok || id3 != id {
		t.Fatalf("resized EnsurePlacement = (%d, %v), want (%d, true)", id3, ok, id)
	}
	store.Flush(&out)
	if got, want := out.String(), "\x1b_Ga=p,U=1,i=1,p=1,c=8,r=4,q=2\x1b\\"; got != want {
		t.Errorf("resized EnsurePlacement wrote %q, want %q", got, want)
	}

	// 验证真 LRU：先上传 k0，再访问 big 使其移至队首，填满后被淘汰的必须是 k0 而非 big。
	store.putPrepared(preparedImage{key: "k0", png: []byte{1}, width: 2, height: 2})
	if _, ok := store.EnsurePlacement("k0", 2, 2); !ok {
		t.Fatal("EnsurePlacement(k0) failed")
	}
	if _, ok := store.EnsurePlacement("big", 8, 4); !ok {
		t.Fatal("touch EnsurePlacement(big) failed")
	}
	for i := 1; i < maxUploadedImages; i++ {
		key := fmt.Sprintf("k%d", i)
		store.putPrepared(preparedImage{key: key, png: []byte{1, 2, 3}, width: 2, height: 2})
		if _, ok := store.EnsurePlacement(key, 2, 2); !ok {
			t.Fatalf("EnsurePlacement(%s) failed", key)
		}
	}
	out.Reset()
	store.Flush(&out)
	if !strings.Contains(out.String(), "\x1b_Ga=d,d=I,i=2,q=2\x1b\\") {
		t.Errorf("true LRU eviction should delete k0 (id=2): %q", out.String())
	}
	if strings.Contains(out.String(), "\x1b_Ga=d,d=I,i=1,q=2\x1b\\") {
		t.Errorf("true LRU eviction must not delete touched big (id=1): %q", out.String())
	}

	// Reset 清空 pending 与 uploaded，保留 prepared；随后再次 EnsurePlacement 必须重新上传 PNG。
	store.putPrepared(preparedImage{key: "queued", png: []byte{9}, width: 2, height: 2})
	if _, ok := store.EnsurePlacement("queued", 2, 2); !ok {
		t.Fatal("EnsurePlacement(queued) failed")
	}
	out.Reset()
	store.Reset(&out)
	if got, want := out.String(), "\x1b_Ga=d,d=A,q=2\x1b\\"; got != want {
		t.Errorf("Reset wrote %q, want %q", got, want)
	}
	out.Reset()
	store.Flush(&out)
	if out.Len() != 0 {
		t.Errorf("Reset should clear pending buffer, got %q", out.String())
	}
	if !store.Has("big") {
		t.Fatal("Reset should retain prepared cache")
	}
	if _, ok := store.EnsurePlacement("big", 6, 3); !ok {
		t.Fatal("EnsurePlacement(big) after Reset failed")
	}
	out.Reset()
	store.Flush(&out)
	if !strings.Contains(out.String(), "a=t,f=100,t=d,") {
		t.Errorf("EnsurePlacement(big) after Reset should re-upload PNG: %q", out.String())
	}
}

func TestImageStorePreparedLRUAndReadyOrFailed(t *testing.T) {
	store := newImageStore()

	// 同 key 覆盖记账正确 + 条目数上限淘汰。
	store.putPrepared(preparedImage{key: "a", png: make([]byte, 100), width: 1, height: 1})
	store.putPrepared(preparedImage{key: "a", png: make([]byte, 40), width: 1, height: 1})
	if store.preparedBytes != 40 {
		t.Errorf("preparedBytes after overwrite = %d, want 40", store.preparedBytes)
	}
	for i := 0; i < maxPreparedImages; i++ {
		store.putPrepared(preparedImage{key: fmt.Sprintf("p%d", i), png: []byte{1}, width: 1, height: 1})
	}
	if store.Has("a") {
		t.Error("expected oldest prepared entry 'a' to be evicted at count cap")
	}

	// ReadyOrFailed：已淘汰返回 false；重新准备返回 true。
	side := &core.ImageSide{Key: "a", Format: "png", Width: 10, Height: 10, Size: 10}
	imgDiff := &core.ImageDiff{Old: side}
	if store.ReadyOrFailed(imgDiff) {
		t.Error("evicted side should report ReadyOrFailed == false")
	}
	if !store.ReadyOrFailed(nil) {
		t.Error("nil ImageDiff should report ReadyOrFailed == true")
	}

	// ctx 取消不得标记为 failed；永久错误（如 ErrImageTooLarge）应标记为 failed，使 ReadyOrFailed 返回 true。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	badSide := core.ImageSide{Key: "cancel", Format: "png", Width: 4, Height: 4, Size: 10}
	if store.Prepare(canceled, badSide) {
		t.Error("canceled Prepare should return false")
	}
	if store.ReadyOrFailed(&core.ImageDiff{New: &badSide}) {
		t.Error("canceled Prepare must not mark side permanently failed")
	}
	tooLarge := core.ImageSide{Key: "huge", Format: "png", Width: 10000, Height: 10000, Size: 10}
	if store.Prepare(context.Background(), tooLarge) {
		t.Error("tooLarge Prepare should return false")
	}
	if !store.ReadyOrFailed(&core.ImageDiff{New: &tooLarge}) {
		t.Error("permanently failed side should report ReadyOrFailed == true")
	}

	dir := t.TempDir()
	// 瞬时读取失败（文件不存在）不能标记为 failed，否则后续刷新不会重试。
	missing := core.ImageSide{Repo: dir, Worktree: "missing.png", Key: "missing", Format: "png", Width: 4, Height: 4, Size: 10}
	if store.Prepare(context.Background(), missing) {
		t.Error("missing Prepare should return false")
	}
	if store.ReadyOrFailed(&core.ImageDiff{New: &missing}) {
		t.Error("transient read failure must not report ReadyOrFailed == true")
	}
	// 内容本身无法解码属于永久失败，应标记 failed。
	if err := os.WriteFile(filepath.Join(dir, "corrupt.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	corrupt := core.ImageSide{Repo: dir, Worktree: "corrupt.png", Key: "corrupt", Format: "png", Width: 4, Height: 4, Size: 12}
	if store.Prepare(context.Background(), corrupt) {
		t.Error("corrupt Prepare should return false")
	}
	if !store.ReadyOrFailed(&core.ImageDiff{New: &corrupt}) {
		t.Error("undecodable image should report ReadyOrFailed == true")
	}
}

func TestImageStorePrepareCheckerboard(t *testing.T) {
	dir := t.TempDir()
	// 同时包含不透明(A=255)、半透明(A=128)、全透明(A=0) 三种像素，覆盖 compositeCheckerboard 全部分支。
	mixed := image.NewNRGBA(image.Rect(0, 0, checkerTileSize*2, checkerTileSize*2))
	// tile (0,0)：全透明；tile (1,0)：全透明（验证不同棋盘格相位）
	// tile (0,1)：半透明红；tile (1,1)：不透明蓝
	for y := checkerTileSize; y < checkerTileSize*2; y++ {
		for x := 0; x < checkerTileSize; x++ {
			mixed.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
		}
		for x := checkerTileSize; x < checkerTileSize*2; x++ {
			mixed.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
		}
	}
	var mixedBuf bytes.Buffer
	if err := png.Encode(&mixedBuf, mixed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mixed.png"), mixedBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	store := newImageStore()
	mixedSide := core.ImageSide{
		Repo: dir, Worktree: "mixed.png", Key: "mixed",
		Format: "png", Width: checkerTileSize * 2, Height: checkerTileSize * 2, Size: int64(mixedBuf.Len()),
	}
	if !store.Prepare(context.Background(), mixedSide) {
		t.Fatal("Prepare(mixed) returned false")
	}
	decoded, err := png.Decode(bytes.NewReader(store.prepared["mixed"].Value.(*preparedImage).png))
	if err != nil {
		t.Fatalf("decode prepared png: %v", err)
	}
	t00 := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	t10 := color.NRGBAModel.Convert(decoded.At(checkerTileSize, 0)).(color.NRGBA)
	t01 := color.NRGBAModel.Convert(decoded.At(0, checkerTileSize)).(color.NRGBA)
	t11 := color.NRGBAModel.Convert(decoded.At(checkerTileSize, checkerTileSize)).(color.NRGBA)
	c1 := colorFromCell(colorPanel.cell)
	c2 := colorFromCell(colorElement.cell)
	if t00 != c1 || t10 != c2 {
		t.Errorf("transparent tiles = (%+v, %+v), want (%+v, %+v)", t00, t10, c1, c2)
	}
	// tile (0,1) 底色是 c2，半透明红(255,0,0,128)混合后 R 应介于 c2.R 与 255 之间且 A=255。
	if t01.A != 255 || t01.R <= c2.R || t01.R >= 255 {
		t.Errorf("semi-transparent blended pixel = %+v, want opaque blend over %+v", t01, c2)
	}
	if t11 != (color.NRGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Errorf("opaque pixel = %+v, want pure blue", t11)
	}

	// 纯不透明图走 fast-path：Prepare 不应改动原像素，重复 Prepare 命中缓存。
	opaque := image.NewRGBA(image.Rect(0, 0, 4, 4))
	wantOpaque := color.NRGBA{R: 10, G: 20, B: 30, A: 255}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			opaque.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	var opBuf bytes.Buffer
	if err := png.Encode(&opBuf, opaque); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opaque.png"), opBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	opSide := core.ImageSide{
		Repo: dir, Worktree: "opaque.png", Key: "opaque",
		Format: "png", Width: 4, Height: 4, Size: int64(opBuf.Len()),
	}
	if !store.Prepare(context.Background(), opSide) {
		t.Fatal("Prepare(opaque) returned false")
	}
	opDecoded, err := png.Decode(bytes.NewReader(store.prepared["opaque"].Value.(*preparedImage).png))
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(opDecoded.At(0, 0)).(color.NRGBA); got != wantOpaque {
		t.Errorf("opaque pixel modified = %+v, want %+v", got, wantOpaque)
	}
	// 删除磁盘文件后再次 Prepare 仍应命中缓存返回 true。
	_ = os.Remove(filepath.Join(dir, "opaque.png"))
	if !store.Prepare(context.Background(), opSide) {
		t.Error("expected cached opaque Prepare to succeed after source file removed")
	}
}

func TestImagePreviewEndToEnd(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "ghostty")
	t.Setenv("TMUX", "")
	t.Setenv("STY", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	saveAndSetEastAsianWidth(t, true)

	// 创建真实 git 仓库并提交两版 PNG 图片。
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	writeImg := func(name string, w, h int, c color.RGBA) {
		t.Helper()
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoDir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("init")
	writeImg("logo.png", 32, 32, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	runGit("add", "logo.png")
	runGit("commit", "-m", "v1")
	writeImg("logo.png", 48, 32, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	runGit("add", "logo.png")
	runGit("commit", "-m", "v2")

	ctx := context.Background()
	state, err := core.NewState(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}
	session := core.NewSession(false)
	tu := New(&state, &session)
	app := tview.NewApplication()
	tu.app = app

	stub, tty := newStubScreen(t, 1<<24)
	ts := &tuiScreen{Screen: stub, app: app}

	// 真实装配顺序：SetScreen -> setupUI -> setupTasks -> setupImages -> app.Run。
	app.SetScreen(ts)
	stub.SetSize(70, 14)
	tu.root = tu.setupUI().(*tview.Pages)
	tu.setupTasks()
	t.Cleanup(tu.tasks.close)
	tu.setupImages(ts)
	app.SetRoot(tu.fileDiff, true)

	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run()
	}()
	stopped := false
	stopApp := func() {
		if stopped {
			return
		}
		stopped = true
		app.Stop()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("app.Run exited with error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("timeout waiting for app.Run to stop")
		}
	}
	t.Cleanup(stopApp)
	app.QueueUpdate(func() {})

	commits, err := core.GitCommits(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := core.GitCommitFiles(ctx, repoDir, commits[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 changed file, got %+v", files)
	}

	req := diffRequest{repo: tu.Repo, commit: commits[0], change: files[0]}
	waitDiffReady := func(phase string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			ready := false
			app.QueueUpdate(func() {
				ready = !tu.tasks.diff.Running() && tu.fileDiff.image.Active()
			})
			if ready {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timeout waiting for diff task (%s)", phase)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	countFrames := func(raw string) (uploads, placements int) {
		for _, f := range parseKGPFrames(t, raw) {
			if strings.HasPrefix(f.header, "a=t,f=100,t=d,") {
				uploads++
			}
			if strings.HasPrefix(f.header, "a=p,U=1,") {
				placements++
			}
		}
		return uploads, placements
	}

	var seenBeforeShow string
	app.QueueUpdate(func() {
		tty.buf.Reset()
		stub.onShow = func() { seenBeforeShow = tty.buf.String() }
		tu.tasks.diff.Execute(req)
	})
	waitDiffReady("initial load")

	// 1. 经由真实 tasks.diff 执行后，tty 在 Screen.Show() 之前收到两张图片的合法 KGP 上传+放置帧。
	var uploads, placements int
	var rectCount int
	var rectDump string
	app.QueueUpdate(func() {
		stub.onShow = nil
		uploads, placements = countFrames(seenBeforeShow)
		rects := placeholderRectsByColor(ts, 0, 0, 70, 14)
		rectCount = len(rects)
		rectDump = fmt.Sprintf("%+v", rects)
	})
	if uploads != 2 || placements != 2 {
		t.Errorf("initial: expected 2 uploads & 2 placements before Screen.Show(), got %d & %d", uploads, placements)
	}
	// 2. 屏幕上有两个独立槽位的 U+10EEEE 网格，前景色分别编码两个不同的 imageID。
	if rectCount != 2 {
		t.Fatalf("initial: expected 2 placeholder rects on screen, got %d: %s", rectCount, rectDump)
	}

	// 3. 模拟 LRU 淘汰 + Suspend/Reset 清空 uploaded 后，再次 Execute 同一个 req，
	// 验证完整 async.Task.Valid 失效 -> 重跑 Run -> 重新 Prepare -> showFileDiff -> Draw -> KGP flush 链路。
	app.QueueUpdate(func() {
		tu.images.Reset(nil)
		tu.images.mu.Lock()
		tu.images.prepared = make(map[string]*list.Element)
		tu.images.preparedLRU.Init()
		tu.images.preparedBytes = 0
		tu.images.mu.Unlock()
		if tu.fileDiff.image.Active() {
			t.Fatal("evicted image must make imageDiffView.Active() == false before re-execute")
		}
		tty.buf.Reset()
		seenBeforeShow = ""
		stub.onShow = func() { seenBeforeShow = tty.buf.String() }
		tu.tasks.diff.Execute(req)
	})
	waitDiffReady("after eviction")

	app.QueueUpdate(func() {
		stub.onShow = nil
		uploads, placements = countFrames(seenBeforeShow)
		rects := placeholderRectsByColor(ts, 0, 0, 70, 14)
		rectCount = len(rects)
		rectDump = fmt.Sprintf("%+v", rects)
	})
	if uploads != 2 || placements != 2 {
		t.Errorf("after eviction: expected 2 uploads & 2 placements before Screen.Show(), got %d & %d", uploads, placements)
	}
	if rectCount != 2 {
		t.Fatalf("after eviction: expected 2 placeholder rects on screen, got %d: %s", rectCount, rectDump)
	}

	// 4. 验证退出/Fini 发送全局删除序列与 OSC 111。
	app.QueueUpdate(func() {
		tty.buf.Reset()
	})
	stopApp()
	if tty.buf.Len() == 0 {
		ts.Fini()
	}
	if got := tty.buf.String(); got != "\x1b_Ga=d,d=A,q=2\x1b\\\x1b]111\x1b\\" {
		t.Errorf("Fini tty = %q, want delete-all + OSC 111", got)
	}
}
