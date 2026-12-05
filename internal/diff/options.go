package diff

// Options 是渲染器需要的展示选项。
type Options struct {
	// Width 是输出面板的内宽；<=0 时使用 80。
	Width int
	// SideBySide 表示是否使用左右对照布局。
	SideBySide bool
}

func (o Options) normalized() Options {
	if o.Width <= 0 {
		o.Width = 80
	}
	return o
}
