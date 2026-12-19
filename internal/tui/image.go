package tui

import (
	"bytes"
	"container/list"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
)

const (
	// defaultCellWidth / defaultCellHeight 是无法读取终端像素尺寸时的回退比例（1:2）。
	defaultCellWidth  = 8.0
	defaultCellHeight = 16.0

	imageChunkSize    = 4096     // KGP 分块 base64 负载上限
	maxPreparedImages = 64       // 内存 PNG LRU 条目上限
	maxPreparedBytes  = 32 << 20 // 内存 PNG LRU 字节上限（32 MiB）
	maxUploadedImages = 16       // 终端显存 LRU 上限
	maxFailedImages   = 256      // 失败记录上限，避免无界增长
	maxImageID        = 0xFFFFFE // 24-bit 前景色编码的 imageID 上限
	checkerTileSize   = 8        // 透明图棋盘格像素边长
)

// MARK: capability

// supportsImagePreview 按终端色彩能力与环境变量判断是否启用 KGP Unicode 占位符预览。
func supportsImagePreview(colors int) bool {
	if colors <= 256 {
		return false
	}
	if os.Getenv("TMUX") != "" || os.Getenv("STY") != "" {
		return false
	}
	return os.Getenv("KITTY_WINDOW_ID") != "" ||
		os.Getenv("TERM") == "xterm-kitty" ||
		os.Getenv("TERM") == "xterm-rex" ||
		strings.EqualFold(os.Getenv("TERM_PROGRAM"), "ghostty") ||
		strings.EqualFold(os.Getenv("TERM_PROGRAM"), "rex") ||
		os.Getenv("GHOSTTY_RESOURCES_DIR") != ""
}

// MARK: store

// imageStore 管理预览图片的 PNG 内存缓存、终端 KGP 显存 LRU 以及待发送控制序列。
// 后台任务只调用 Prepare 写入 prepared 缓存；所有协议序列仅在 UI 绘制阶段入队并在 Show 前刷出。
type imageStore struct {
	mu      sync.Mutex
	enabled bool
	cellW   float64
	cellH   float64

	prepared      map[string]*list.Element
	preparedLRU   *list.List
	preparedBytes int

	nextID      uint32
	uploaded    map[string]*list.Element
	uploadedLRU *list.List

	failed map[string]struct{}

	pending bytes.Buffer
}

type preparedImage struct {
	key    string
	png    []byte
	width  int
	height int
}

type uploadedImage struct {
	key  string
	id   uint32
	cols int
	rows int
}

func newImageStore() *imageStore {
	return &imageStore{
		cellW:       defaultCellWidth,
		cellH:       defaultCellHeight,
		prepared:    make(map[string]*list.Element),
		preparedLRU: list.New(),
		uploaded:    make(map[string]*list.Element),
		uploadedLRU: list.New(),
		failed:      make(map[string]struct{}),
	}
}

func (s *imageStore) SetEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = enabled
}

func (s *imageStore) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

func (s *imageStore) RefreshCellSize() {
	w, h := queryCellSize()
	s.mu.Lock()
	defer s.mu.Unlock()
	if w > 0 && h > 0 {
		s.cellW, s.cellH = w, h
	}
}

func (s *imageStore) CellSize() (float64, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cellW, s.cellH
}

// Prepare 在后台读取、解码、合成棋盘格并编码 PNG，存入内存 LRU。
// 不会向 tty 写入任何数据。
func (s *imageStore) Prepare(ctx context.Context, side core.ImageSide) bool {
	if side.Key == "" {
		return false
	}
	s.mu.Lock()
	if _, ok := s.prepared[side.Key]; ok {
		s.mu.Unlock()
		return true
	}
	s.mu.Unlock()

	img, err := side.LoadPreview(ctx)
	if err != nil {
		// 只有内容本身导致的失败才记为永久失败；I/O、git 进程等瞬时错误需允许后续重试。
		if ctx.Err() == nil && (errors.Is(err, core.ErrImageTooLarge) || errors.Is(err, core.ErrImageUnsupported)) {
			s.markFailed(side.Key)
		}
		return false
	}
	if ctx.Err() != nil {
		return false
	}

	if !isOpaque(img) {
		img = compositeCheckerboard(img, colorFromCell(colorPanel.cell), colorFromCell(colorElement.cell), checkerTileSize)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		s.markFailed(side.Key)
		return false
	}
	bounds := img.Bounds()
	s.putPrepared(preparedImage{
		key:    side.Key,
		png:    buf.Bytes(),
		width:  bounds.Dx(),
		height: bounds.Dy(),
	})
	return true
}

// ReadyOrFailed 判断 img 的每一侧是否都已在缓存/显存中就绪或已确认失败，
// 供 async.Task.Valid 检测缓存条目是否因 LRU 淘汰而需要重新准备。
func (s *imageStore) ReadyOrFailed(img *core.ImageDiff) bool {
	if img == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, side := range []*core.ImageSide{img.Old, img.New} {
		if side == nil || side.Key == "" {
			continue
		}
		if _, ok := s.uploaded[side.Key]; ok {
			continue
		}
		if _, ok := s.prepared[side.Key]; ok {
			continue
		}
		if _, ok := s.failed[side.Key]; ok {
			continue
		}
		return false
	}
	return true
}

// Has 判断 key 对应的图片是否已准备就绪（在内存缓存或已上传至终端）。
func (s *imageStore) Has(key string) bool {
	if key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.uploaded[key]; ok {
		return true
	}
	_, ok := s.prepared[key]
	return ok
}

// EnsurePlacement 确保 key 已上传到终端并拥有指定 cols×rows 的虚拟放置（p=1）。
// 必要时把上传/更新/淘汰序列写入 pending，由 tuiScreen.Show 在刷屏前输出。
func (s *imageStore) EnsurePlacement(key string, cols, rows int) (uint32, bool) {
	if key == "" || cols <= 0 || rows <= 0 {
		return 0, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if elem, ok := s.uploaded[key]; ok {
		entry := elem.Value.(*uploadedImage)
		s.uploadedLRU.MoveToFront(elem)
		if entry.cols != cols || entry.rows != rows {
			writeKGPPlacement(&s.pending, entry.id, cols, rows)
			entry.cols = cols
			entry.rows = rows
		}
		return entry.id, true
	}

	prepElem, ok := s.prepared[key]
	if !ok {
		return 0, false
	}
	s.preparedLRU.MoveToFront(prepElem)
	prep := prepElem.Value.(*preparedImage)

	for s.uploadedLRU.Len() >= maxUploadedImages {
		back := s.uploadedLRU.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*uploadedImage)
		writeKGPDeleteImage(&s.pending, evicted.id)
		delete(s.uploaded, evicted.key)
		s.uploadedLRU.Remove(back)
	}

	id := s.allocIDLocked()
	writeKGPUpload(&s.pending, id, prep.png)
	writeKGPPlacement(&s.pending, id, cols, rows)

	entry := &uploadedImage{key: key, id: id, cols: cols, rows: rows}
	elem := s.uploadedLRU.PushFront(entry)
	s.uploaded[key] = elem
	return id, true
}

// Flush 把待发送的 KGP 控制序列写入 w 并清空缓冲。
func (s *imageStore) Flush(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending.Len() == 0 {
		return
	}
	if w != nil {
		_, _ = w.Write(s.pending.Bytes())
	}
	s.pending.Reset()
}

// Reset 清理终端显存记录；仅在确实上传过图片时才写入全局删除序列。
// 保留 prepared 内存缓存，以便 Resume 后立即重传。
func (s *imageStore) Reset(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.uploaded) > 0 && w != nil {
		_, _ = io.WriteString(w, "\x1b_Ga=d,d=A,q=2\x1b\\")
	}
	s.uploaded = make(map[string]*list.Element)
	s.uploadedLRU.Init()
	s.pending.Reset()
}

func (s *imageStore) markFailed(key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failed) >= maxFailedImages {
		s.failed = make(map[string]struct{})
	}
	s.failed[key] = struct{}{}
}

func (s *imageStore) putPrepared(item preparedImage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failed, item.key)

	if elem, ok := s.prepared[item.key]; ok {
		old := elem.Value.(*preparedImage)
		s.preparedBytes -= len(old.png)
		*old = item
		s.preparedBytes += len(item.png)
		s.preparedLRU.MoveToFront(elem)
	} else {
		cp := item
		elem := s.preparedLRU.PushFront(&cp)
		s.prepared[item.key] = elem
		s.preparedBytes += len(item.png)
	}

	for s.preparedLRU.Len() > maxPreparedImages || (s.preparedBytes > maxPreparedBytes && s.preparedLRU.Len() > 1) {
		back := s.preparedLRU.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*preparedImage)
		delete(s.prepared, evicted.key)
		s.preparedBytes -= len(evicted.png)
		s.preparedLRU.Remove(back)
	}
}

func (s *imageStore) allocIDLocked() uint32 {
	if s.nextID >= maxImageID {
		s.nextID = 1
	} else {
		s.nextID++
	}
	return s.nextID
}

// MARK: protocol

func writeKGPUpload(buf *bytes.Buffer, id uint32, pngData []byte) {
	encoded := base64.StdEncoding.EncodeToString(pngData)
	if len(encoded) == 0 {
		return
	}
	first := true
	for len(encoded) > 0 {
		n := min(len(encoded), imageChunkSize)
		chunk := encoded[:n]
		encoded = encoded[n:]
		more := 0
		if len(encoded) > 0 {
			more = 1
		}
		if first {
			fmt.Fprintf(buf, "\x1b_Ga=t,f=100,t=d,i=%d,q=2,m=%d;%s\x1b\\", id, more, chunk)
			first = false
		} else {
			fmt.Fprintf(buf, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
}

func writeKGPPlacement(buf *bytes.Buffer, id uint32, cols, rows int) {
	fmt.Fprintf(buf, "\x1b_Ga=p,U=1,i=%d,p=1,c=%d,r=%d,q=2\x1b\\", id, cols, rows)
}

func writeKGPDeleteImage(buf *bytes.Buffer, id uint32) {
	fmt.Fprintf(buf, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}

// MARK: checkerboard

func isOpaque(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok {
		return op.Opaque()
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

func colorFromCell(c tcell.Color) color.NRGBA {
	r, g, b := c.RGB()
	if r < 0 || g < 0 || b < 0 {
		return color.NRGBA{A: 255}
	}
	return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}
}

func compositeCheckerboard(src image.Image, c1, c2 color.NRGBA, tile int) *image.NRGBA {
	if tile <= 0 {
		tile = checkerTileSize
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bg := c1
			if ((x/tile)+(y/tile))%2 == 1 {
				bg = c2
			}
			sc := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if sc.A == 255 {
				dst.SetNRGBA(x, y, sc)
				continue
			}
			if sc.A == 0 {
				dst.SetNRGBA(x, y, bg)
				continue
			}
			alpha := float64(sc.A) / 255.0
			inv := 1.0 - alpha
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(float64(sc.R)*alpha + float64(bg.R)*inv + 0.5),
				G: uint8(float64(sc.G)*alpha + float64(bg.G)*inv + 0.5),
				B: uint8(float64(sc.B)*alpha + float64(bg.B)*inv + 0.5),
				A: 255,
			})
		}
	}
	return dst
}
