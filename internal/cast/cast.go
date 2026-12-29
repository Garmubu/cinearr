// Package cast plays the videos of the library on the televisions of the local network.
//
// Nothing is sent and no port is open before the user asks for the list of the devices.
// A device reads the video from a small server of its own (server.go), which is open
// while it plays only, answers no one else, and knows nothing but that video and its
// subtitle.
package cast

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"sync"
	"time"

	"cinearr/internal/diag"
	"cinearr/internal/mediainfo"
	"cinearr/internal/subtitles"
)

// Device is a television, or something plugged into one.
type Device struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model"`
	Kind  string `json:"kind"` // DLNA or Chromecast

	addr   netip.Addr
	remote remote
}

// Video is what a device plays.
type Video struct {
	Path     string
	Title    string
	Format   mediainfo.Format
	Subtitle *Subtitle // nil: none
}

// Subtitle is a text shown over a video: UTF-8, in the format of the extension Ext, and
// shown later by Delay.
type Subtitle struct {
	Text     []byte
	Ext      string
	Delay    time.Duration
	Language string
}

// State is what a device does with a video.
type State string

const (
	Loading State = "loading"
	Playing State = "playing"
	Paused  State = "paused"
	Ended   State = "ended" // to its end, or stopped with the remote control
)

// Status is where a device is in a video.
type Status struct {
	State              State
	Position, Duration float64 // seconds; a duration of 0 is not known
	Volume             int     // of 100, -1 when it is not known
}

// remote is the remote control of a device, made for its protocol.
type remote interface {
	// prepare tells how to give a video of this format to the device; a NotRead is an
	// error known beforehand.
	prepare(ctx context.Context, f mediainfo.Format) (served, error)
	// load gives the device the addresses of a video and of its subtitle, and starts it.
	load(ctx context.Context, m media) error
	pause(ctx context.Context) error
	resume(ctx context.Context) error
	seek(ctx context.Context, seconds float64) error
	volume(ctx context.Context, percent int) error
	stop(ctx context.Context) error
	status(ctx context.Context) (report, error)
	// unread tells what the device does not read in a video that it did not play.
	unread(f mediainfo.Format) NotRead
	close()
}

// served is how the server of a playback answers.
type served struct {
	mime      string // type of the video
	features  string // what DLNA says of it besides
	subtitles string // extension of the subtitles
	page      bool   // a page of the web reads it: it has to be allowed to
}

// Search asks the network for its devices, during a few seconds, and gives each to found
// when it is known.
func Search(ctx context.Context, found func(Device)) error {
	from, on, err := System.Addresses()
	if err != nil {
		return err
	}
	if len(from) == 0 {
		return ErrNoNetwork
	}
	var mu sync.Mutex
	one := func(d Device) {
		mu.Lock()
		defer mu.Unlock()
		found(d)
	}
	var wg sync.WaitGroup
	var dlna, chromecasts error
	wg.Go(func() { dlna = searchDLNA(ctx, from, one) })
	wg.Go(func() { chromecasts = searchChromecasts(ctx, on, one) })
	wg.Wait()
	if err := errors.Join(dlna, chromecasts); err != nil {
		diag.Printf("[television] search: %v", err)
	}
	if dlna != nil && chromecasts != nil {
		return dlna
	}
	return nil
}

// media is a video as a device is given it.
type media struct {
	served
	key             string // in both addresses
	video, subtitle string // addresses; no subtitle: ""
	language        string // of the subtitle
	title           string
	size            int64
	duration        float64
}

// refusal is an answer of the device that is an error.
type refusal struct {
	error
	format  bool // it does not take this type of file
	unfound bool // it could not read the video at its address
}

// report is the status that a device gives.
type report struct {
	Status
	failed  bool // the device says that it cannot play the video
	another bool // it plays another one
}

var (
	// ErrNoNetwork: this computer is on no local network.
	ErrNoNetwork = errors.New("no local network")
	// ErrLost: the device no longer answers.
	ErrLost = errors.New("the device no longer answers")
	// ErrNotAsked: the device did not play the video, and never came to read it.
	ErrNotAsked = errors.New("the device did not reach Cinearr")
	// ErrRefused: the device did not take the video, without a reason.
	ErrRefused = errors.New("the device refused the video")
)

// NotRead: the device does not play the video. Part is what it does not read, with its
// name: "container" (Matroska), "video" (HEVC), "audio" (DTS), or "" when nothing tells.
// Sure is false when it is only likely.
type NotRead struct {
	Part, Name string
	Sure       bool
}

func (e NotRead) Error() string {
	return "the device does not read this video: " + e.Part + " " + e.Name
}

// The delays of a playback, in seconds of System: the time that a device has to start a
// video, the one after which it is not going to when it says that it is stopped, and the
// one without an answer after which it is lost.
const startWithin, stopsAfter, lostAfter = 45, 10, 15

// Playback is a video that plays on a device.
type Playback struct {
	Device Device

	video  Video
	server *server

	mu       sync.Mutex
	begun    time.Time
	answered time.Time // the last time
	playing  time.Time // since then without a stop, before it is started
	started  bool
	last     Status
}

// Play starts a video on the device. The server of the playback runs until Close.
func (d Device) Play(ctx context.Context, v Video) (*Playback, error) {
	how, err := d.remote.prepare(ctx, v.Format)
	if err != nil {
		return nil, err
	}
	var text []byte
	if v.Subtitle != nil {
		if text, err = subtitles.Convert(v.Subtitle.Text, v.Subtitle.Ext, how.subtitles, v.Subtitle.Delay); err != nil {
			return nil, err
		}
	}
	s, m, err := serve(d.addr, v, how, text)
	if err != nil {
		return nil, err
	}
	p := &Playback{Device: d, video: v, server: s, last: Status{State: Loading, Duration: v.Format.Duration, Volume: -1}}
	diag.Printf("[television] %q (%s): %s, %s and %s, sent as %s, subtitle: %v", d.Name, d.Model, v.Format.Container, cmp.Or(v.Format.Video, "?"), cmp.Or(v.Format.Audio, "?"), how.mime, text != nil)
	if err := d.remote.load(ctx, m); err != nil {
		diag.Printf("[television] %q: %v", d.Name, err)
		p.Close()
		return nil, p.why(err)
	}
	p.begun = time.Now()
	p.answered = p.begun
	return p, nil
}

// why tells the reason of a video that did not start: err is what the device answered to
// it, nil when it took it.
func (p *Playback) why(err error) error {
	var r refusal
	answered := errors.As(err, &r)
	switch {
	case err != nil && !answered:
		return ErrLost
	case r.format:
		return NotRead{Part: "container", Name: p.video.Format.Container, Sure: true}
	case p.server.asked.Load():
		return p.Device.remote.unread(p.video.Format)
	case err != nil && !r.unfound:
		return ErrRefused
	}
	return ErrNotAsked
}

// Status asks the device where it is. An error is the end of the playback: ErrLost,
// ErrNotAsked or a NotRead.
func (p *Playback) Status(ctx context.Context) (Status, error) {
	r, err := p.Device.remote.status(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if err != nil {
		if now.Sub(p.answered) > lostAfter*System.Second {
			return p.last, ErrLost
		}
		return p.last, nil
	}
	p.answered = now
	if r.Duration <= 0 {
		r.Duration = p.video.Format.Duration
	}
	if r.Volume < 0 {
		r.Volume = p.last.Volume
	}
	// it moves on, or plays for a while: some do not give their position
	if r.State != Playing {
		p.playing = time.Time{}
	} else if p.playing.IsZero() {
		p.playing = now
	}
	if r.Position > 0 && (r.State == Playing || r.State == Paused) || r.State == Playing && now.Sub(p.playing) > stopsAfter*System.Second {
		p.started = true
	}
	if r.State != p.last.State {
		diag.Debugf("[television] %q: %s at %.0f s of %.0f", p.Device.Name, r.State, r.Position, r.Duration)
	}
	since := now.Sub(p.begun)
	switch {
	case r.another:
		r.State = Ended
	case p.started:
	case r.failed, r.State == Ended && since > stopsAfter*System.Second, since > startWithin*System.Second && r.State != Paused:
		return p.last, p.why(nil)
	default:
		if r.State == Ended { // not started yet
			r.State = Loading
		}
	}
	if r.State == Ended {
		r.Position = p.last.Position
	}
	p.last = r.Status
	return p.last, nil
}

// Pause, Resume, Seek (in seconds), Volume (of 100) and Stop are the buttons of the
// remote control.
func (p *Playback) Pause(ctx context.Context) error            { return p.Device.remote.pause(ctx) }
func (p *Playback) Resume(ctx context.Context) error           { return p.Device.remote.resume(ctx) }
func (p *Playback) Seek(ctx context.Context, at float64) error { return p.Device.remote.seek(ctx, at) }
func (p *Playback) Volume(ctx context.Context, percent int) error {
	percent = min(max(percent, 0), 100)
	err := p.Device.remote.volume(ctx, percent)
	if err == nil { // known at once
		p.mu.Lock()
		p.last.Volume = percent
		p.mu.Unlock()
	}
	return err
}
func (p *Playback) Stop(ctx context.Context) error { return p.Device.remote.stop(ctx) }

// Close ends the server of the playback: the device can read nothing more.
func (p *Playback) Close() {
	p.server.close()
	p.Device.remote.close()
}
