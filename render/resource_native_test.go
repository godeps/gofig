//go:build gofig_native && cgo

package render

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"testing"
)

func TestSharedSourcePixelsKeepPathRulesAndImagePaint(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以检查共享素材的实际像素")
	}
	r, err := NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var shape []byte
	for _, rect := range [][2]float32{{0, 10}, {3, 7}} {
		lo, hi := rect[0], rect[1]
		for i, point := range [][2]float32{{lo, lo}, {hi, lo}, {hi, hi}, {lo, hi}} {
			op := byte(2)
			if i == 0 {
				op = 1
			}
			shape = append(shape, op)
			for _, v := range point {
				shape = binary.LittleEndian.AppendUint32(shape, math.Float32bits(v))
			}
		}
		shape = append(shape, 0)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	path := Draw{Op: Path, Width: 10, Height: 10, Encoded: shape, ARGB: 0xff0000ff, Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	hole := path
	hole.EvenOdd = true
	hole.Transform[2] = 10
	bitmap := Draw{Op: Image, Width: 10, Height: 10, Encoded: encoded.Bytes(), ARGB: 0xffffffff, Transform: [6]float32{1, 0, 20, 0, 1, 0}}
	gray := bitmap
	gray.ImageGrayscale = true
	gray.ImageColorManaged = true
	gray.Transform[2] = 30
	f := Frame{Width: 40, Height: 10, BackgroundARGB: 0xffffffff, Draws: []Draw{path, hole, bitmap, gray}}
	wire, buf, _ := encodeFrame(f)
	if len(buf) != len(shape)+encoded.Len() || wire[0].payload != wire[1].payload || wire[2].payload != wire[3].payload {
		t.Fatal("同一编码资源未共用原生字节区间")
	}
	data, err := r.PNG(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	at := func(x int) color.RGBA { return color.RGBAModel.Convert(dst.At(x, 5)).(color.RGBA) }
	grayPixel := at(35)
	if at(5) != (color.RGBA{B: 255, A: 255}) || at(15) != (color.RGBA{255, 255, 255, 255}) || at(25) != (color.RGBA{R: 255, A: 255}) || grayPixel.R != grayPixel.G || grayPixel.G != grayPixel.B || grayPixel.R == 0 || grayPixel.R == 255 {
		t.Fatalf("不同放置丢失绘制语义: %v %v %v %v", at(5), at(15), at(25), grayPixel)
	}
}
