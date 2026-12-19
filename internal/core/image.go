package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrImageTooLarge 表示图片体积或像素尺寸超过预览上限。
var ErrImageTooLarge = errors.New("image too large for preview")

// ErrImageUnsupported 表示图片内容无法解码；对同一份内容重试也不会成功。
var ErrImageUnsupported = errors.New("image decode failed")

// ErrImageChanged 表示读取期间文件内容已相对元信息快照发生变化，需要稍后重试而不是缓存本次结果。
var ErrImageChanged = errors.New("image source changed")

const (
	maxImageBytes  = 20 << 20   // 单侧原始文件大小上限（20 MiB）
	maxImageDim    = 8192       // 单边最大像素
	maxImagePixels = 32_000_000 // 总像素上限
	previewMaxDim  = 1600       // 预览缩放最大边长
)

// ImageDiff 描述二进制图片 diff 的新旧两侧；某一侧不是可预览图片时该侧为 nil。
// Added/Deleted 表示文件本身是新增/删除，仅一侧有图片的修改文件两者都为 false。
type ImageDiff struct {
	Old     *ImageSide
	New     *ImageSide
	Added   bool
	Deleted bool
}

// ImageSide 描述图片 diff 一侧的元信息与内容来源。
type ImageSide struct {
	Repo     string
	Spec     string // git 对象表达式（如 "HEAD:a.png"、":a.png"），工作区文件为空
	OID      string // git 侧解析后的 blob hash；读取内容时优先于可能变化的 Spec
	Worktree string // 工作区相对路径，git 对象为空
	Key      string // 内容指纹：git 侧用 blob hash，工作区侧用 repo+path+size+mtime
	ModTime  int64  // 工作区文件 mtime（UnixNano）；0 表示未提供快照，读取时不校验
	Format   string // 解码格式（png / jpeg / gif）
	Width    int
	Height   int
	Size     int64
}

// Meta 返回便于阅读的图片元信息（如 "PNG 1200×800 · 42.3 KiB"）；未知大小时省略大小字段。
func (s ImageSide) Meta() string {
	meta := fmt.Sprintf("%s %d×%d", strings.ToUpper(s.Format), s.Width, s.Height)
	if s.Size >= 0 {
		meta += " · " + formatBinarySize(s.Size)
	}
	return meta
}

// LoadPreview 读取并解码该侧图片；超限时返回 ErrImageTooLarge，尺寸超过 previewMaxDim 时等比缩小。
func (s ImageSide) LoadPreview(ctx context.Context) (image.Image, error) {
	if !validImageDims(s.Width, s.Height) || s.Size > maxImageBytes {
		return nil, ErrImageTooLarge
	}

	data, err := readImageSideBytes(ctx, s)
	if err != nil {
		return nil, err
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrImageUnsupported, err)
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if !validImageDims(w, h) {
		return nil, ErrImageTooLarge
	}
	if w > previewMaxDim || h > previewMaxDim {
		dstW, dstH := fitPreviewDims(w, h, previewMaxDim)
		img = resizeImage(img, dstW, dstH)
	}
	return img, nil
}

func validImageDims(w, h int) bool {
	return w > 0 && h > 0 && w <= maxImageDim && h <= maxImageDim && int64(w)*int64(h) <= maxImagePixels
}

func fitPreviewDims(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	scale := float64(maxDim) / float64(max(w, h))
	dstW := max(int(math.Round(float64(w)*scale)), 1)
	dstH := max(int(math.Round(float64(h)*scale)), 1)
	return dstW, dstH
}

func readImageSideBytes(ctx context.Context, s ImageSide) ([]byte, error) {
	switch {
	case s.Worktree != "":
		file, err := os.Open(filepath.Join(s.Repo, s.Worktree))
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if err := checkSnapshot(file, s); err != nil {
			return nil, err
		}
		data, err := readLimitedBytes(file, maxImageBytes)
		if err != nil {
			return nil, err
		}
		if err := checkSnapshot(file, s); err != nil {
			return nil, err
		}
		return data, nil
	case s.OID != "" || s.Spec != "":
		object := s.OID
		if object == "" {
			object = s.Spec
		}
		cmd := exec.CommandContext(ctx, "git", "cat-file", "blob", object)
		cmd.Dir = s.Repo
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		data, readErr := readLimitedBytes(stdout, maxImageBytes)
		// 先关闭读端再 Wait，避免超过上限提前结束时 cat-file 阻塞在写满的管道上。
		stdout.Close()
		waitErr := cmd.Wait()
		if readErr != nil {
			return nil, readErr
		}
		if waitErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, waitErr
		}
		return data, nil
	default:
		return nil, errors.New("empty image source")
	}
}

func readLimitedBytes(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrImageTooLarge
	}
	return data, nil
}

// checkSnapshot 确认打开的文件仍与生成 key 时的元信息一致；
// ModTime 为 0 表示调用方未提供快照，跳过校验。
func checkSnapshot(file *os.File, s ImageSide) error {
	if s.ModTime == 0 {
		return nil
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (s.Size >= 0 && info.Size() != s.Size) || info.ModTime().UnixNano() != s.ModTime {
		return ErrImageChanged
	}
	return nil
}

// resizeImage 使用双线性插值把图片等比缩放到 dstW×dstH（返回 NRGBA）。
func resizeImage(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}

	xRatio := float64(sw) / float64(dstW)
	yRatio := float64(sh) / float64(dstH)
	for dy := 0; dy < dstH; dy++ {
		sy := (float64(dy)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		} else if maxY := float64(sh - 1); sy > maxY {
			sy = maxY
		}
		y0 := int(sy)
		y1 := min(y0+1, sh-1)
		fy := sy - float64(y0)

		for dx := 0; dx < dstW; dx++ {
			sx := (float64(dx)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			} else if maxX := float64(sw - 1); sx > maxX {
				sx = maxX
			}
			x0 := int(sx)
			x1 := min(x0+1, sw-1)
			fx := sx - float64(x0)

			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			a00 := float64(c00.A) * w00
			a10 := float64(c10.A) * w10
			a01 := float64(c01.A) * w01
			a11 := float64(c11.A) * w11
			a := a00 + a10 + a01 + a11

			if a <= 0 {
				continue
			}
			// 在预乘 Alpha 空间插值后再反预乘，避免透明边缘混入全透明像素的黑色 RGB。
			r := (float64(c00.R)*a00 + float64(c10.R)*a10 + float64(c01.R)*a01 + float64(c11.R)*a11) / a
			g := (float64(c00.G)*a00 + float64(c10.G)*a10 + float64(c01.G)*a01 + float64(c11.G)*a11) / a
			b := (float64(c00.B)*a00 + float64(c10.B)*a10 + float64(c01.B)*a01 + float64(c11.B)*a11) / a

			dst.SetNRGBA(dx, dy, color.NRGBA{
				R: clampUint8(r),
				G: clampUint8(g),
				B: clampUint8(b),
				A: clampUint8(a),
			})
		}
	}
	return dst
}

func clampUint8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
