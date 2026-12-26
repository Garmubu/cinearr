package desktop

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// The small window shown on Windows while what draws the interface is being
// installed: the logo of Cinearr and a bar that moves, without any text.
const (
	splashSize   = 200 // at 100 %
	splashLogo   = 88
	splashPeriod = 1.6 // seconds for the bar to come and go
)

var (
	splashPanel = color.RGBA{0x10, 0x13, 0x1a, 0xff}
	splashLine  = color.RGBA{0x26, 0x2c, 0x39, 0xff}
	splashBar   = color.RGBA{0xf0, 0xb2, 0x4a, 0xff}
)

// splashBase draws what does not move, for a screen at scale (1: 100 %).
func splashBase(logo image.Image, scale float64) *image.RGBA {
	size := int(math.Round(splashSize * scale))
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	full := float64(size)
	fillRound(img, 0, 0, full, full, 14*scale, splashLine)
	fillRound(img, scale, scale, full-scale, full-scale, 13*scale, splashPanel)
	if logo != nil {
		side := int(math.Round(splashLogo * scale))
		x, y := (size-side)/2, int(math.Round(38*scale))
		draw.Draw(img, image.Rect(x, y, x+side, y+side), resized(logo, side), image.Point{}, draw.Over)
	}
	fillRound(img, 60*scale, 154*scale, 140*scale, 158*scale, 2*scale, splashLine)
	return img
}

// splashFrame draws the bar over a copy of base in dst, seconds after the
// start.
func splashFrame(dst, base *image.RGBA, scale, seconds float64) {
	copy(dst.Pix, base.Pix)
	x := 60 + 56*(1-math.Cos(2*math.Pi*seconds/splashPeriod))/2
	fillRound(dst, x*scale, 154*scale, (x+24)*scale, 158*scale, 2*scale, splashBar)
}

// fillRound fills a rectangle with round corners, its edges smoothed.
func fillRound(img *image.RGBA, left, top, right, bottom, radius float64, c color.RGBA) {
	b := image.Rect(int(left), int(top), int(math.Ceil(right)), int(math.Ceil(bottom))).Intersect(img.Rect)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			// distance from the centre of the pixel to the edge
			px, py := float64(x)+0.5, float64(y)+0.5
			dx := math.Max(math.Max(left+radius-px, px-(right-radius)), 0)
			dy := math.Max(math.Max(top+radius-py, py-(bottom-radius)), 0)
			a := math.Min(math.Max(radius-math.Hypot(dx, dy)+0.5, 0), 1)
			if a == 0 {
				continue
			}
			o := img.RGBAAt(x, y)
			mix := func(n, old uint8) uint8 { return uint8(math.Round(float64(n)*a + float64(old)*(1-a))) }
			img.SetRGBA(x, y, color.RGBA{mix(c.R, o.R), mix(c.G, o.G), mix(c.B, o.B), mix(c.A, o.A)})
		}
	}
}

// resized gives a square image of side pixels, each the mean of those it
// covers.
func resized(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	step := float64(b.Dx()) / float64(side)
	n := max(int(math.Ceil(step*2)), 2) // samples per side of a pixel
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			var sum [4]uint32
			for j := 0; j < n; j++ {
				for i := 0; i < n; i++ {
					sx := b.Min.X + min(int((float64(x)+(float64(i)+0.5)/float64(n))*step), b.Dx()-1)
					sy := b.Min.Y + min(int((float64(y)+(float64(j)+0.5)/float64(n))*step), b.Dy()-1)
					r, g, bl, a := src.At(sx, sy).RGBA()
					for k, v := range [4]uint32{r, g, bl, a} {
						sum[k] += v >> 8
					}
				}
			}
			k := uint32(n * n)
			out.SetRGBA(x, y, color.RGBA{uint8(sum[0] / k), uint8(sum[1] / k), uint8(sum[2] / k), uint8(sum[3] / k)})
		}
	}
	return out
}
