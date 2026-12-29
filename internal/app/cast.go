package app

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cinearr/internal/cast"
	"cinearr/internal/desktop"
	"cinearr/internal/diag"
	"cinearr/internal/i18n"
	"cinearr/internal/mediainfo"
	"cinearr/internal/subtitles"
)

// A film or an episode of the library played on a television of the network
// (internal/cast), one at a time. While the option is off, nothing runs: no request, no
// open port.

// television is the state of the cast.
type television struct {
	mu      sync.Mutex
	found   map[string]cast.Device // by the last searches
	playing *casting
	ended   *CastStatus // the one that ended with an error, until the next one
	starts  sync.Mutex  // one start at a time
}

// casting is a playback under way.
type casting struct {
	*playing // the film, and what is played of it (watched.go)
	on       *cast.Playback
	status   CastStatus
	look     chan struct{} // at once
	quit     context.CancelFunc
	done     chan struct{}
}

// CastStatus is what the interface shows of a playback on a television.
type CastStatus struct {
	Movie    int        `json:"movie,omitempty"`
	Series   int        `json:"series,omitempty"`
	Season   int        `json:"season,omitempty"`
	Episode  int        `json:"episode,omitempty"`
	Title    string     `json:"title"`
	Device   string     `json:"device"`
	State    cast.State `json:"state"`
	Position float64    `json:"position"`
	Duration float64    `json:"duration"` // 0: not known
	Volume   int        `json:"volume"`   // -1: not known
	Error    string     `json:"error,omitempty"`
}

func (a *App) castOff() error {
	if !a.Store.Settings().Player.Cast {
		return i18n.New("Sending to a television is turned off: tick it in Settings › Player.")
	}
	return nil
}

// CastDevices searches the televisions of the network, during a few seconds.
func (a *App) CastDevices(ctx context.Context) ([]cast.Device, error) {
	if err := a.castOff(); err != nil {
		return nil, err
	}
	list := []cast.Device{}
	err := cast.Search(ctx, func(d cast.Device) { list = append(list, d) })
	switch {
	case errors.Is(err, cast.ErrNoNetwork):
		return nil, i18n.New("this computer is not connected to a local network")
	case err != nil && len(list) == 0:
		return nil, i18n.Errorf("the search of the televisions failed: %w", err)
	}
	slices.SortFunc(list, func(x, y cast.Device) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), strings.Compare(x.ID, y.ID))
	})
	a.tv.mu.Lock()
	defer a.tv.mu.Unlock()
	if a.tv.found == nil {
		a.tv.found = map[string]cast.Device{}
	}
	for _, d := range list {
		a.tv.found[d.ID] = d
	}
	return list, nil
}

// StartCast plays the film or the episode r on the device id, with the subtitle chosen if
// it is a file.
func (a *App) StartCast(ctx context.Context, r Ref, id string, choice SubtitleChoice) error {
	if err := a.castOff(); err != nil {
		return err
	}
	a.tv.mu.Lock()
	device, ok := a.tv.found[id]
	a.tv.mu.Unlock()
	if !ok {
		return i18n.New("television not found: search again")
	}
	md, err := a.media(r)
	if err != nil {
		return err
	}
	if md.file == nil {
		return i18n.New("no file in the library")
	}
	v := cast.Video{Path: md.file.Path, Title: md.player}
	if err := playable(v.Path, false); err != nil {
		return err
	}
	if v.Format, err = mediainfo.ReadFormat(v.Path); err != nil {
		return i18n.New("this file cannot be sent to a television")
	}
	if v.Subtitle, err = castSubtitle(md, choice); err != nil {
		return err
	}

	a.tv.starts.Lock()
	defer a.tv.starts.Unlock()
	a.StopCast()
	on, err := device.Play(ctx, v)
	if err != nil {
		return castError(device.Name, err)
	}
	c := &casting{playing: &playing{a: a, ref: r, video: v.Path}, on: on, look: make(chan struct{}, 1), done: make(chan struct{}),
		status: CastStatus{Movie: r.Movie, Series: r.Series, Season: r.Season, Episode: r.Episode, Title: md.player, Device: device.Name,
			State: cast.Loading, Duration: v.Format.Duration, Volume: -1}}
	c.startViewing()
	run, quit := context.WithCancel(context.Background())
	c.quit = quit
	a.tv.mu.Lock()
	a.tv.playing, a.tv.ended = c, nil
	a.tv.mu.Unlock()
	a.recordFor(r, "played", "Playing %s on %s", md.name, device.Name)
	diag.Go("television", func() { a.followCast(run, c) })
	return nil
}

// castSubtitle reads the subtitle file chosen, in UTF-8 and with its delay. A track inside
// the video is chosen on the television itself.
func castSubtitle(md media, choice SubtitleChoice) (*cast.Subtitle, error) {
	if !choice.Set || choice.Index < 0 {
		return nil, nil
	}
	if choice.Index >= len(md.subtitles) {
		return nil, i18n.New("subtitle not found")
	}
	s := md.subtitles[choice.Index]
	b := readSmall(s.Path)
	if b == nil {
		return nil, i18n.New("subtitle not found")
	}
	out := &cast.Subtitle{Text: subtitles.ToUTF8(b), Language: s.Language}
	var err error
	if out.Ext, err = subtitles.Check(out.Text, strings.ToLower(filepath.Ext(s.Path))); err != nil {
		return nil, err
	}
	if s.Delay.Seconds != 0 && s.Delay.Of == delayMark(md.file.Path, s.Path) {
		out.Delay = time.Duration(s.Delay.Seconds * float64(time.Second))
	}
	return out, nil
}

// castError says why a video is not played, or no longer.
func castError(device string, err error) error {
	var unread cast.NotRead
	switch {
	case errors.Is(err, cast.ErrLost):
		return i18n.Errorf("%s no longer answers", device)
	case errors.Is(err, cast.ErrNotAsked):
		return i18n.Errorf("%s could not reach Cinearr: allow Cinearr in the firewall of this computer, then try again", device)
	case errors.Is(err, cast.ErrRefused):
		return i18n.Errorf("%s refused the video: if it asks for a permission, accept it, then try again", device)
	case errors.Is(err, subtitles.ErrConvert):
		return i18n.New("this subtitle cannot be sent to a television: choose another one")
	case errors.As(err, &unread):
		switch {
		case unread.Part == "container":
			return i18n.Errorf("%s does not read %s files", device, containerName(unread.Name))
		case unread.Part == "audio" && unread.Sure:
			return i18n.Errorf("%s does not read %s audio", device, unread.Name)
		case unread.Part == "video" && unread.Sure:
			return i18n.Errorf("%s does not read %s video", device, unread.Name)
		case unread.Part == "audio":
			return i18n.Errorf("%s could not play this video: it probably does not read %s audio", device, unread.Name)
		case unread.Part == "video":
			return i18n.Errorf("%s could not play this video: it probably does not read %s video", device, unread.Name)
		}
		return i18n.Errorf("%s could not play this video", device)
	}
	return err
}

// containerName is the name of a format as the files are known.
func containerName(format string) string {
	if name, ok := map[string]string{"Matroska": "MKV", "ASF": "WMV", "MPEG-TS": "TS"}[format]; ok {
		return name
	}
	return format
}

// followCast keeps the status of a playback until its end.
func (a *App) followCast(ctx context.Context, c *casting) {
	defer close(c.done)
	defer desktop.KeepAwake()()
	defer c.keepPlayed()
	defer c.on.Close()
	at := 0.0
	for {
		st, err := c.on.Status(ctx)
		if ctx.Err() != nil {
			return
		}
		if st.State == cast.Playing && st.Position != at { // it is in whole seconds
			at = st.Position
			c.reached(time.Now(), at, st.Duration, 1)
		}
		a.tv.mu.Lock()
		c.status.State, c.status.Position, c.status.Duration, c.status.Volume = st.State, st.Position, st.Duration, st.Volume
		if err != nil || st.State == cast.Ended {
			if a.tv.playing == c {
				a.tv.playing = nil
				if err != nil {
					ended := c.status
					ended.State, ended.Error = cast.Ended, castError(c.status.Device, err).Error()
					a.tv.ended = &ended
				}
			}
			a.tv.mu.Unlock()
			if err != nil {
				a.Log.Printf("[television] %q: %v", c.status.Device, err)
			}
			return
		}
		a.tv.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-c.look:
		case <-time.After(a.seconds(2)):
		}
	}
}

// Cast is the playback under way on a television, or the one that ended with an error;
// nil without any.
func (a *App) Cast() *CastStatus {
	a.tv.mu.Lock()
	defer a.tv.mu.Unlock()
	if c := a.tv.playing; c != nil {
		st := c.status
		return &st
	}
	if a.tv.ended != nil {
		st := *a.tv.ended
		return &st
	}
	return nil
}

// ControlCast is a button of the remote control: pause, resume, seek (value in seconds),
// volume (of 100), or stop. The error of the last playback goes with stop.
func (a *App) ControlCast(ctx context.Context, action string, value float64) error {
	a.tv.mu.Lock()
	c := a.tv.playing
	if c == nil && action == "stop" {
		a.tv.ended = nil
		a.tv.mu.Unlock()
		return nil
	}
	a.tv.mu.Unlock()
	if c == nil {
		return i18n.New("nothing is playing on a television")
	}
	var err error
	switch action {
	case "pause":
		err = c.on.Pause(ctx)
	case "resume":
		err = c.on.Resume(ctx)
	case "seek":
		if value < 0 {
			value = 0
		}
		err = c.on.Seek(ctx, value)
	case "volume":
		err = c.on.Volume(ctx, int(value))
	case "stop":
		a.StopCast()
		return nil
	default:
		return i18n.New("invalid request")
	}
	select {
	case c.look <- struct{}{}:
	default:
	}
	if err != nil {
		a.Log.Printf("[television] %q, %s: %v", c.status.Device, action, err)
		return i18n.Errorf("%s did not follow the order", c.status.Device)
	}
	return nil
}

// StopCast stops the playback on the television, if any, and waits for its end.
func (a *App) StopCast() {
	a.tv.mu.Lock()
	c := a.tv.playing
	a.tv.playing, a.tv.ended = nil, nil
	a.tv.mu.Unlock()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.on.Stop(ctx)
	c.quit()
	<-c.done
}
