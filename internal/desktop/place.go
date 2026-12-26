package desktop

import (
	"encoding/json"
	"math"
)

// place is where the window of Cinearr is, in pixels of the screen, on the
// systems where Cinearr draws it itself (Windows), and its zoom. It is kept
// from one start to the next.
type place struct {
	Left      int32   `json:"left"`
	Top       int32   `json:"top"`
	Right     int32   `json:"right"`
	Bottom    int32   `json:"bottom"`
	DPI       int32   `json:"dpi"` // of the screen it was on (96: 100 %)
	Maximized bool    `json:"maximized,omitempty"`
	Zoom      float64 `json:"zoom,omitempty"` // of the page (0 or 1: 100 %)
}

// screen is what a monitor leaves to the windows (its taskbar left out).
type screen struct {
	left, top, right, bottom, dpi int32
	primary                       bool
}

// scaled converts a length at 100 % to the pixels of the screen.
func (s screen) scaled(n float64) int32 { return int32(math.Round(n * float64(s.dpi) / 96)) }

// common is the area shared with p.
func (s screen) common(p place) int64 {
	w := int64(min(s.right, p.Right)) - int64(max(s.left, p.Left))
	h := int64(min(s.bottom, p.Bottom)) - int64(max(s.top, p.Top))
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// Size and position of the window the first time, at 100 %.
const (
	firstLeft, firstTop     = 10, 10
	firstWidth, firstHeight = 1440, 900
)

// fit gives where the window opens on the screens there are now: where it
// was when it can still be seen and moved there, at the same size for the
// eye when the scale of the screen changed.
func (p place) fit(screens []screen) place {
	if len(screens) == 0 {
		return p
	}
	on := screens[0]
	for _, s := range screens {
		if s.primary {
			on = s
		}
	}
	if p.Right <= p.Left || p.Bottom <= p.Top || p.DPI <= 0 {
		p.Left, p.Top, p.DPI = 0, 0, on.dpi
		p.Right, p.Bottom = on.scaled(firstWidth), on.scaled(firstHeight)
		screens = nil
	}
	best := int64(0)
	for _, s := range screens {
		if c := s.common(p); c > best {
			best, on = c, s
		}
	}
	width := int64(p.Right-p.Left) * int64(on.dpi) / int64(p.DPI)
	height := int64(p.Bottom-p.Top) * int64(on.dpi) / int64(p.DPI)
	// the borders of a window, which are not seen, may go over the edges
	border := on.scaled(8)
	w, h := int32(min(width, 1<<16)), int32(min(height, 1<<16))
	if room := on.right - on.left; w > room+2*border {
		p.Left, w = on.left, room
	}
	if room := on.bottom - on.top; h > room+border {
		p.Top, h = on.top, room
	}
	if best == 0 { // the first time, or its screen is gone
		p.Left = max(on.left, min(on.left+on.scaled(firstLeft), on.right-w))
		p.Top = max(on.top, min(on.top+on.scaled(firstTop), on.bottom-h))
	}
	seen := min(on.scaled(100), w) // of the title bar
	p.Left = min(max(p.Left, on.left-w+seen), on.right-seen)
	p.Top = min(max(p.Top, on.top), on.bottom-on.scaled(40))
	p.Right, p.Bottom, p.DPI = p.Left+w, p.Top+h, on.dpi
	return p
}

// browserPlace reads where the window was, and its zoom, in the preferences
// of the browser that drew it before Cinearr did (up to 0.9.0_7): positions
// at 100 %, with the work area of the screen they were on.
func browserPlace(preferences []byte, screens []screen) place {
	var prefs struct {
		Browser struct {
			Windows any `json:"app_window_placement"`
		} `json:"browser"`
		Partition struct {
			Zoom map[string]map[string]struct {
				Level float64 `json:"zoom_level"`
			} `json:"per_host_zoom_levels"`
		} `json:"partition"`
	}
	var p place
	if json.Unmarshal(preferences, &prefs) != nil {
		return p
	}
	for _, hosts := range prefs.Partition.Zoom {
		if z, ok := hosts["127.0.0.1"]; ok && math.Abs(z.Level) < 9 {
			p.Zoom = math.Round(math.Pow(1.2, z.Level)*100) / 100
		}
	}
	// the name of the window is an address, whose points make levels
	var find func(v any) map[string]any
	find = func(v any) map[string]any {
		m, _ := v.(map[string]any)
		if _, ok := m["work_area_right"]; ok {
			return m
		}
		for _, x := range m {
			if r := find(x); r != nil {
				return r
			}
		}
		return nil
	}
	m := find(prefs.Browser.Windows)
	if m == nil {
		return p
	}
	n := func(name string) float64 { f, _ := m[name].(float64); return f }
	for _, s := range screens {
		w, h := s.scaled(n("work_area_right")-n("work_area_left")), s.scaled(n("work_area_bottom")-n("work_area_top"))
		if near := func(a, b int32) bool { return a-b <= 2 && b-a <= 2 }; !near(w, s.right-s.left) || !near(h, s.bottom-s.top) || p.DPI != 0 && !s.primary {
			continue
		}
		p.Left, p.Top = s.left+s.scaled(n("left")-n("work_area_left")), s.top+s.scaled(n("top")-n("work_area_top"))
		p.Right, p.Bottom = p.Left+s.scaled(n("right")-n("left")), p.Top+s.scaled(n("bottom")-n("top"))
		p.DPI = s.dpi
	}
	p.Maximized, _ = m["maximized"].(bool)
	return p
}
