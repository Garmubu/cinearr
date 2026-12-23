package dlclient

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"cinearr/internal/bt"
)

// The cross-seed: a torrent of another tracker added over the data that a
// torrent of the library already shares, without ever downloading. These
// functions are only called by the cross-seed, when the user turned it on;
// the requests of Add are not changed by them.

// SeedLabel is the category or label of the cross-seeds (qBittorrent,
// Transmission 4+, Deluge with its Label plugin).
const SeedLabel = "cinearr-cross-seed"

// ErrIncomplete: after its check, the torrent does not have all its data
// in the folder; it was removed, without its data.
var ErrIncomplete = errors.New("data incomplete after the check")

// ErrAlreadyThere: the client already has a torrent with this info-hash.
var ErrAlreadyThere = errors.New("torrent already in the client")

// SeedRequest is a .torrent to share from data already there.
type SeedRequest struct {
	File     []byte
	FileName string
	Hash     string // info-hash, upper case
	// SavePath is the folder of the data, as the client sees it: the
	// folder of the source torrent, or the folder of its hard links.
	SavePath string
	Labels   []string // the indexer
}

// Seeder is implemented by the clients that can cross-seed: qBittorrent,
// Transmission, Deluge and the integrated client. µTorrent cannot be told
// the folder of a torrent properly through its API.
type Seeder interface {
	// SeedExisting adds r paused over its folder, checks its data and
	// starts it only when it is complete; otherwise it removes it, without
	// its data, and returns ErrIncomplete. Nothing is ever downloaded.
	SeedExisting(ctx context.Context, r SeedRequest) error
}

// CanSeed reports that the client can cross-seed.
func CanSeed(c Client) bool {
	_, ok := c.(Seeder)
	return ok
}

// pollEvery and checkStart pace the wait for a check (shorter in tests).
var (
	pollEvery  = 2 * time.Second
	checkStart = time.Minute // a check not seen by then is over
)

// steps are what each client does for a cross-seed.
type steps struct {
	add      func() error
	recheck  func() error
	start    func() error
	checking func(Torrent) bool // the raw state says the data are being checked
}

// seedExisting runs the steps on c for the torrent hash. A torrent already
// in the client is never touched: no addition, and above all no removal.
func seedExisting(ctx context.Context, c Client, hash string, s steps) error {
	if list, err := c.Torrents(ctx, []string{hash}); err != nil {
		return err
	} else if len(list) > 0 {
		return ErrAlreadyThere
	}
	if err := s.add(); err != nil {
		return err
	}
	remove := func() { _ = c.Remove(context.WithoutCancel(ctx), hash, false) } // never its data
	if s.recheck != nil {
		if err := s.recheck(); err != nil {
			remove()
			return err
		}
	}
	t, err := waitCheck(ctx, c, hash, s.checking)
	if err != nil {
		remove()
		return err
	}
	if t.Progress < 1 {
		remove()
		return ErrIncomplete
	}
	if err := s.start(); err != nil {
		remove()
		return err
	}
	return nil
}

// waitCheck waits for the end of the check of a torrent just added:
// complete, or checked (or never seen checking after checkStart).
func waitCheck(ctx context.Context, c Client, hash string, checking func(Torrent) bool) (Torrent, error) {
	begin := time.Now()
	seen := false
	for {
		list, err := c.Torrents(ctx, []string{hash})
		if err != nil {
			return Torrent{}, err
		}
		late := time.Since(begin) > checkStart
		if len(list) == 1 {
			t := list[0]
			switch {
			case checking(t):
				seen = true
			case t.Progress >= 1 || seen || late:
				return t, nil
			}
		} else if late {
			return Torrent{}, ErrIncomplete
		}
		select {
		case <-ctx.Done():
			return Torrent{}, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// ---------------------------------------------------------------- qBittorrent

func (c *qbittorrent) SeedExisting(ctx context.Context, r SeedRequest) error {
	if err := c.prepare(ctx); err != nil {
		return err
	}
	return seedExisting(ctx, c, r.Hash, steps{
		add: func() error {
			// a category without a folder: each cross-seed stays over the
			// data it shares
			if err := c.ensureCategory(ctx, SeedLabel, ""); err != nil {
				return err
			}
			// no automatic management, which would move it to the folder of
			// the category, and the folders of the torrent, as on disk
			return c.add(ctx, AddRequest{File: r.File, FileName: r.FileName}, true, [][2]string{{"category", SeedLabel},
				{"savepath", r.SavePath}, {"autoTMM", "false"}, {"contentLayout", "Original"}, {"tags", strings.Join(r.Labels, ",")}})
		},
		recheck:  func() error { return c.recheck(ctx, r.Hash) },
		start:    func() error { return c.start(ctx, r.Hash) },
		checking: func(t Torrent) bool { return strings.HasPrefix(t.State, "checking") || t.State == "moving" },
	})
}

// ---------------------------------------------------------------- Transmission

func (c *transmission) SeedExisting(ctx context.Context, r SeedRequest) error {
	if err := c.prepare(ctx); err != nil {
		return err
	}
	ids := map[string]any{"ids": []string{strings.ToLower(r.Hash)}}
	return seedExisting(ctx, c, r.Hash, steps{
		add: func() error {
			args := map[string]any{"paused": true, "metainfo": base64.StdEncoding.EncodeToString(r.File), "download-dir": r.SavePath}
			c.mu.Lock()
			if c.labels {
				args["labels"] = append([]string{SeedLabel}, r.Labels...)
			}
			c.mu.Unlock()
			var out struct {
				Duplicate *struct{} `json:"torrent-duplicate"`
			}
			if err := c.call(ctx, "torrent-add", args, &out); err != nil {
				return err
			}
			if out.Duplicate != nil {
				return ErrAlreadyThere
			}
			c.seedLimits(ctx, r.Hash)
			return nil
		},
		recheck: func() error { return c.call(ctx, "torrent-verify", ids, nil) },
		start:   func() error { return c.call(ctx, "torrent-start", ids, nil) },
		checking: func(t Torrent) bool {
			return t.State == strconv.Itoa(trCheck) || t.State == strconv.Itoa(trCheckWait)
		},
	})
}

// ---------------------------------------------------------------- Deluge

func (c *deluge) SeedExisting(ctx context.Context, r SeedRequest) error {
	if err := c.prepare(ctx); err != nil {
		return err
	}
	hash := strings.ToLower(r.Hash)
	return seedExisting(ctx, c, r.Hash, steps{
		add: func() error {
			opts := map[string]any{"add_paused": true, "remove_at_ratio": false, "download_location": r.SavePath}
			if err := c.call(ctx, "core.add_torrent_file", []any{r.FileName, base64.StdEncoding.EncodeToString(r.File), opts}, nil); err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "already") {
					return ErrAlreadyThere
				}
				return err
			}
			c.mu.Lock()
			labels := c.label != "" // the Label plugin is there
			c.mu.Unlock()
			if labels {
				var known []string
				_ = c.call(ctx, "label.get_labels", nil, &known)
				if !slices.Contains(known, SeedLabel) {
					_ = c.call(ctx, "label.add", []any{SeedLabel}, nil)
				}
				_ = c.call(ctx, "label.set_torrent", []any{hash, SeedLabel}, nil)
			}
			c.ratioLimit(ctx, hash)
			return nil
		},
		recheck:  func() error { return c.call(ctx, "core.force_recheck", []any{[]string{hash}}, nil) },
		start:    func() error { return c.call(ctx, "core.resume_torrent", []any{[]string{hash}}, nil) },
		checking: func(t Torrent) bool { return t.State == "Checking" || t.State == "Allocating" },
	})
}

// ---------------------------------------------------------------- integrated client

// SeedExisting checks every piece before anything is added (bt.AddOptions
// SeedOnly): the torrent then seeds at once and never asks a piece.
func (c *builtin) SeedExisting(ctx context.Context, r SeedRequest) error {
	if c.e == nil {
		return errNotStarted
	}
	if _, ok := c.e.Get(r.Hash); ok {
		return ErrAlreadyThere
	}
	_, err := c.e.AddTorrent(r.File, bt.AddOptions{SavePath: r.SavePath, Labels: r.Labels, SeedOnly: true})
	if errors.Is(err, bt.ErrIncomplete) {
		return ErrIncomplete
	}
	return err
}
