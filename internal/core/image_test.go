package core

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageSideLoadPreview(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	writeFile := func(name string, data []byte) int64 {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		return int64(len(data))
	}

	// 四象限彩色横图缩放到 previewMaxDim，验证各象限颜色与方向正确（非全黑假测试）。
	quad := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 2000; x++ {
			switch {
			case x < 1000 && y < 500:
				quad.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			case x >= 1000 && y < 500:
				quad.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			case x < 1000 && y >= 500:
				quad.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
			default:
				quad.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 0, A: 255})
			}
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, quad, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	jpgSize := writeFile("quad.jpg", jpgBuf.Bytes())
	jpgSide := ImageSide{Repo: dir, Worktree: "quad.jpg", Key: "jpg", Format: "jpeg", Width: 2000, Height: 1000, Size: jpgSize}
	jpgImg, err := jpgSide.LoadPreview(ctx)
	if err != nil {
		t.Fatalf("jpg LoadPreview: %v", err)
	}
	if jpgImg.Bounds().Dx() != previewMaxDim || jpgImg.Bounds().Dy() != 800 {
		t.Fatalf("scaled jpg bounds = %v, want %dx800", jpgImg.Bounds(), previewMaxDim)
	}
	checkColor := func(label string, got color.Color, wantR, wantG, wantB uint8) {
		t.Helper()
		c := color.NRGBAModel.Convert(got).(color.NRGBA)
		abs := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		if abs(c.R, wantR) > 15 || abs(c.G, wantG) > 15 || abs(c.B, wantB) > 15 {
			t.Errorf("%s color = %+v, want near (%d,%d,%d)", label, c, wantR, wantG, wantB)
		}
	}
	checkColor("top-left", jpgImg.At(100, 100), 255, 0, 0)
	checkColor("top-right", jpgImg.At(1500, 100), 0, 255, 0)
	checkColor("bottom-left", jpgImg.At(100, 700), 0, 0, 255)
	checkColor("bottom-right", jpgImg.At(1500, 700), 255, 255, 0)

	// 竖图缩放验证。
	portrait := image.NewNRGBA(image.Rect(0, 0, 1000, 2000))
	for y := 0; y < 2000; y++ {
		for x := 0; x < 1000; x++ {
			portrait.SetNRGBA(x, y, color.NRGBA{R: 120, G: 200, B: 240, A: 255})
		}
	}
	var portBuf bytes.Buffer
	if err := png.Encode(&portBuf, portrait); err != nil {
		t.Fatal(err)
	}
	portSize := writeFile("port.png", portBuf.Bytes())
	portSide := ImageSide{Repo: dir, Worktree: "port.png", Key: "port", Format: "png", Width: 1000, Height: 2000, Size: portSize}
	portImg, err := portSide.LoadPreview(ctx)
	if err != nil {
		t.Fatalf("portrait LoadPreview: %v", err)
	}
	if portImg.Bounds().Dx() != 800 || portImg.Bounds().Dy() != previewMaxDim {
		t.Errorf("scaled portrait bounds = %v, want 800x%d", portImg.Bounds(), previewMaxDim)
	}

	// 透明边缘缩放在预乘 Alpha 下不应混入黑色 RGB。
	edgeSrc := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			edgeSrc.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
		// 右半边全透明但 RGB 为 0
	}
	edgeScaled := resizeImage(edgeSrc, 2, 2)
	// 中间像素会融合白色与全透明黑色像素；预乘 Alpha 下 R/G/B 必须保持纯白 255，不能变灰发黑。
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			c := edgeScaled.NRGBAAt(x, y)
			if c.A > 0 && (c.R < 250 || c.G < 250 || c.B < 250) {
				t.Errorf("transparent edge pixel (%d,%d) = %+v, want pure white RGB without dark fringe", x, y, c)
			}
		}
	}

	// GIF 解码（保持原尺寸）。
	var gifBuf bytes.Buffer
	pal := color.Palette{color.Black, color.White}
	if err := gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 5, 3), pal), nil); err != nil {
		t.Fatal(err)
	}
	gifSize := writeFile("tiny.gif", gifBuf.Bytes())
	gifSide := ImageSide{Repo: dir, Worktree: "tiny.gif", Key: "gif", Format: "gif", Width: 5, Height: 3, Size: gifSize}
	gifImg, err := gifSide.LoadPreview(ctx)
	if err != nil {
		t.Fatalf("gif LoadPreview: %v", err)
	}
	if gifImg.Bounds().Dx() != 5 || gifImg.Bounds().Dy() != 3 {
		t.Errorf("gif bounds = %v, want 5x3", gifImg.Bounds())
	}

	// Metadata 前置超限校验：单边、总像素、体积。
	tooWide := ImageSide{Repo: dir, Worktree: "tiny.gif", Width: maxImageDim + 1, Height: 10, Size: 10}
	if _, err := tooWide.LoadPreview(ctx); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("tooWide err = %v, want ErrImageTooLarge", err)
	}
	tooManyPixels := ImageSide{Repo: dir, Worktree: "tiny.gif", Width: 6000, Height: 6000, Size: 10}
	if _, err := tooManyPixels.LoadPreview(ctx); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("tooManyPixels err = %v, want ErrImageTooLarge", err)
	}
	tooBig := ImageSide{Repo: dir, Worktree: "tiny.gif", Width: 10, Height: 10, Size: maxImageBytes + 1}
	if _, err := tooBig.LoadPreview(ctx); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("tooBig err = %v, want ErrImageTooLarge", err)
	}

	// 真实流式限流测试 readLimitedBytes（不经 metadata 拦截）。
	if data, err := readLimitedBytes(strings.NewReader("12345"), 5); err != nil || string(data) != "12345" {
		t.Errorf("readLimitedBytes exact = (%q, %v), want (\"12345\", nil)", string(data), err)
	}
	if _, err := readLimitedBytes(strings.NewReader("123456"), 5); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("readLimitedBytes overflow err = %v, want ErrImageTooLarge", err)
	}

	// 空来源与 ctx 取消错误。
	if _, err := (ImageSide{Width: 2, Height: 2, Size: 1}).LoadPreview(ctx); err == nil {
		t.Error("empty source should return error")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	repo := newTestRepo(t)
	writePNG(t, repo, "c.png", 4, 4)
	repo.commit("c")
	gitSide := ImageSide{Repo: repo.dir, Spec: "HEAD:c.png", Width: 4, Height: 4, Size: 10}
	if _, err := gitSide.LoadPreview(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled git LoadPreview err = %v, want context.Canceled", err)
	}
}

func TestImageSideMeta(t *testing.T) {
	withSize := ImageSide{Format: "png", Width: 1200, Height: 800, Size: 1536}
	if got, want := withSize.Meta(), "PNG 1200×800 · 1.5 KiB"; got != want {
		t.Errorf("Meta() = %q, want %q", got, want)
	}
	noSize := ImageSide{Format: "jpeg", Width: 64, Height: 32, Size: -1}
	if got, want := noSize.Meta(), "JPEG 64×32"; got != want {
		t.Errorf("Meta() without size = %q, want %q", got, want)
	}
}

func TestImageSideLoadPreviewDetectsChangedWorktree(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pic.png")
	writePNG := func(w, h int) {
		t.Helper()
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writePNG(4, 4)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	side := ImageSide{
		Repo: dir, Worktree: "pic.png", Key: "k",
		ModTime: info.ModTime().UnixNano(), Format: "png", Width: 4, Height: 4, Size: info.Size(),
	}
	if _, err := side.LoadPreview(context.Background()); err != nil {
		t.Fatalf("unchanged LoadPreview: %v", err)
	}

	// 文件内容在元信息快照之后变化时，必须拒绝按旧 key 读取。
	writePNG(8, 8)
	if _, err := side.LoadPreview(context.Background()); !errors.Is(err, ErrImageChanged) {
		t.Fatalf("changed LoadPreview error = %v, want ErrImageChanged", err)
	}
}
