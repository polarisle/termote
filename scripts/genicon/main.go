// genicon 生成 termote 的 PWA 图标（web/public/）。
// 设计：深色圆角方块 + 蓝色 ">_" 终端提示符。纯标准库逐像素绘制。
//
// 用法：go run ./scripts/genicon
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

var (
	bg     = color.RGBA{0x10, 0x14, 0x18, 0xff}
	glyph  = color.RGBA{0x4d, 0xa3, 0xff, 0xff}
	accent = color.RGBA{0x4d, 0xa3, 0xff, 0xff}
)

func main() {
	sizes := []int{192, 512, 180}
	for _, size := range sizes {
		img := draw(size)
		name := fmt.Sprintf("icon-%d.png", size)
		if size == 180 {
			name = "apple-touch-icon.png"
		}
		f, err := os.Create("web/public/" + name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := png.Encode(f, img); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		f.Close()
		fmt.Println("wrote web/public/" + name)
	}
}

func draw(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	r := 0.22 * float64(size) // 圆角半径
	// ">": 两段斜线；"_": 横条。坐标为 0..1 的设计稿。
	segs := [][2][2]float64{
		{{0.30, 0.30}, {0.52, 0.50}}, // > 上半
		{{0.52, 0.50}, {0.30, 0.70}}, // > 下半
	}
	stroke := 0.075
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			u := (float64(x) + 0.5) / float64(size)
			v := (float64(y) + 0.5) / float64(size)
			c := bg
			if !inRounded(u, v, r/float64(size)) {
				c = color.RGBA{0, 0, 0, 0}
			}
			if onChevron(u, v, segs, stroke) || onUnderscore(u, v) {
				c = glyph
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func inRounded(u, v, r float64) bool {
	if u < 0 || u > 1 || v < 0 || v > 1 {
		return false
	}
	cx, cy := u, v
	switch {
	case u < r && v < r:
		cx, cy = r, r
	case u > 1-r && v < r:
		cx, cy = 1-r, r
	case u < r && v > 1-r:
		cx, cy = r, 1-r
	case u > 1-r && v > 1-r:
		cx, cy = 1-r, 1-r
	default:
		return true
	}
	return math.Hypot(u-cx, v-cy) <= r
}

func onChevron(u, v float64, segs [][2][2]float64, stroke float64) bool {
	for _, s := range segs {
		if distToSeg(u, v, s[0][0], s[0][1], s[1][0], s[1][1]) <= stroke/2 {
			return true
		}
	}
	return false
}

func onUnderscore(u, v float64) bool {
	return u >= 0.58 && u <= 0.80 && v >= 0.615 && v <= 0.615+0.065
}

func distToSeg(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := ((px-ax)*dx + (py-ay)*dy) / (dx*dx + dy*dy)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}
