package desktop

import (
	"fmt"
	"testing"
)

func (p place) String() string {
	return fmt.Sprintf("%d,%d %dx%d dpi %d max %v zoom %g", p.Left, p.Top, p.Right-p.Left, p.Bottom-p.Top, p.DPI, p.Maximized, p.Zoom)
}

var (
	fullHD = screen{0, 0, 1920, 1032, 96, true}
	laptop = screen{0, 0, 1366, 720, 96, true}
	hiDPI  = screen{0, 0, 2880, 1704, 192, true}
	second = screen{-2560, 0, 0, 1392, 144, false}
)

func at(x, y, w, h, dpi int32) place {
	return place{Left: x, Top: y, Right: x + w, Bottom: y + h, DPI: dpi}
}

func TestPlaceFit(t *testing.T) {
	for _, c := range []struct {
		name    string
		p       place
		screens []screen
		want    string
	}{
		{"first time", place{}, []screen{fullHD}, "10,10 1440x900 dpi 96 max false zoom 0"},
		{"first time, small screen", place{}, []screen{laptop}, "0,0 1366x720 dpi 96 max false zoom 0"},
		{"first time, 200 %", place{}, []screen{hiDPI}, "0,0 2880x1704 dpi 192 max false zoom 0"},
		{"as it was", at(200, 100, 1200, 700, 96), []screen{fullHD}, "200,100 1200x700 dpi 96 max false zoom 0"},
		{"half outside", at(1500, 400, 1200, 700, 96), []screen{fullHD}, "1500,400 1200x700 dpi 96 max false zoom 0"},
		{"against the edge", at(-7, 0, 974, 1039, 96), []screen{fullHD}, "-7,0 974x1039 dpi 96 max false zoom 0"},
		{"on the second screen", at(-2000, 100, 1800, 1050, 144), []screen{fullHD, second}, "-2000,100 1800x1050 dpi 144 max false zoom 0"},
		{"second screen gone", at(-2000, 100, 1800, 1050, 144), []screen{fullHD}, "10,10 1200x700 dpi 96 max false zoom 0"},
		{"scale changed", at(200, 100, 1200, 700, 96), []screen{hiDPI}, "200,100 2400x1400 dpi 192 max false zoom 0"},
		{"title bar above", at(100, -500, 1200, 700, 96), []screen{fullHD}, "100,0 1200x700 dpi 96 max false zoom 0"},
		{"almost gone below", at(100, 1030, 1200, 700, 96), []screen{fullHD}, "100,992 1200x700 dpi 96 max false zoom 0"},
	} {
		if got := c.p.fit(c.screens).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	p := at(200, 100, 1200, 700, 96)
	p.Maximized, p.Zoom = true, 1.1
	if got := p.fit([]screen{fullHD}); !got.Maximized || got.Zoom != 1.1 {
		t.Errorf("lost: %v", got)
	}
}

// The preferences written by Edge 159 for the window of Cinearr 0.9.0_7.
func TestBrowserPlace(t *testing.T) {
	prefs := func(place, zoom string) []byte {
		return []byte(`{"browser":{"app_window_placement":{"127":{"0":{"0":{"1_/":{` + place + `}}}}}},"partition":{"per_host_zoom_levels":{"x":{` + zoom + `}}}}`)
	}
	where := `"bottom":910,"left":10,"maximized":false,"right":1450,"top":10,"work_area_bottom":1032,"work_area_left":0,"work_area_right":1920,"work_area_top":0`
	zoom := `"127.0.0.1":{"last_modified":"13442798044219663","zoom_level":0.5227586988632231}`
	for _, c := range []struct {
		name    string
		prefs   []byte
		screens []screen
		want    string
	}{
		{"window and zoom", prefs(where, zoom), []screen{fullHD}, "10,10 1440x900 dpi 96 max false zoom 1.1"},
		{"no zoom", prefs(where, ""), []screen{fullHD}, "10,10 1440x900 dpi 96 max false zoom 0"},
		{"another screen now", prefs(where, zoom), []screen{laptop}, "0,0 0x0 dpi 0 max false zoom 1.1"},
		{"200 %, second screen", prefs(`"bottom":600,"left":-1600,"maximized":true,"right":-400,"top":100,"work_area_bottom":928,"work_area_left":-1707,"work_area_right":0,"work_area_top":0`, ""),
			[]screen{fullHD, second}, "-2399,150 1800x750 dpi 144 max true zoom 0"},
		{"nothing", []byte(`{}`), []screen{fullHD}, "0,0 0x0 dpi 0 max false zoom 0"},
		{"damaged", []byte(`{"browser":[`), []screen{fullHD}, "0,0 0x0 dpi 0 max false zoom 0"},
	} {
		if got := browserPlace(c.prefs, c.screens).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
