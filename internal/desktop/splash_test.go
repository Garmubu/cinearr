package desktop

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

// The logo is drawn, the corners are clear and the bar moves.
// CINEARR_TEST_SHOTS=<folder> writes what is shown.
func TestSplash(t *testing.T) {
	logo := image.NewRGBA(image.Rect(0, 0, 128, 128))
	draw.Draw(logo, logo.Rect, image.NewUniform(color.RGBA{0xff, 0, 0, 0xff}), image.Point{}, draw.Src)
	if f, err := os.Open("../../packaging/icons/icon-128.png"); err == nil && os.Getenv("CINEARR_TEST_SHOTS") != "" {
		if img, err := png.Decode(f); err == nil {
			logo = resized(img, 128)
		}
		f.Close()
	}
	for _, scale := range []float64{1, 1.5, 2} {
		base := splashBase(logo, scale)
		frame := image.NewRGBA(base.Rect)
		splashFrame(frame, base, scale, 0)
		at := func(x, y float64) color.RGBA { return frame.RGBAAt(int(x*scale), int(y*scale)) }
		if at(0, 0).A != 0 || at(100, 10) != splashPanel || at(100, 80) == splashPanel {
			t.Errorf("scale %g: corner %v, panel %v, logo %v", scale, at(0, 0), at(100, 10), at(100, 80))
		}
		if at(70, 156) != splashBar || at(130, 156) != splashLine {
			t.Errorf("scale %g: bar at the start: %v, %v", scale, at(70, 156), at(130, 156))
		}
		splashFrame(frame, base, scale, splashPeriod/2)
		if at(70, 156) != splashLine || at(130, 156) != splashBar {
			t.Errorf("scale %g: bar half way: %v, %v", scale, at(70, 156), at(130, 156))
		}
		if d := os.Getenv("CINEARR_TEST_SHOTS"); d != "" && scale == 2 {
			splashFrame(frame, base, scale, 0.5)
			f, err := os.Create(d + "/splash.png")
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, frame)
			f.Close()
		}
	}
}
