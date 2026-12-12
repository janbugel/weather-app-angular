// Package bench runs the benchmark: it asks every provider for a forecast,
// remembers what each one predicted, and scores those predictions against
// airport observations once the predicted moment has passed.
package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"weatherbench/internal/provider"
)

// Leads are the forecast horizons scored, in hours. 0 is the provider's
// reading of the present.
var Leads = []int{0, 6, 24, 48, 72}

const (
	windowDays   = 30               // how much history the scores cover
	obsTolerance = 35 * time.Minute // how far an observation may be from the forecast's valid time
	settleDelay  = 20 * time.Minute // wait this long after valid time so the nearest report has arrived
	giveUpAfter  = 6 * time.Hour    // drop a forecast that still has no observation by then
	recentKept   = 240              // requests remembered per provider for latency percentiles
	outlookStep  = 3                // hours between points of the side-by-side outlook
	outlookHours = 72
	issueEvery   = 6 * 3600 // seconds between longer-lead forecasts per provider and station
)

// Pending is a prediction waiting for its moment to arrive.
type Pending struct {
	P string   `json:"p"`           // provider
	S string   `json:"s"`           // station
	L int      `json:"l"`           // lead, hours
	V int64    `json:"v"`           // valid at, unix
	T *float64 `json:"t,omitempty"` // °C
	H *float64 `json:"h,omitempty"` // %
	W *float64 `json:"w,omitempty"` // m/s
}

// slot identifies the window a forecast belongs to, so that running the
// collector more often than planned does not pile up duplicates: one "now"
// reading per hour, one longer forecast per six hours.
func (p Pending) slot() string {
	window := int64(3600)
	if p.L > 0 {
		window = issueEvery
	}
	return fmt.Sprintf("%s|%s|%d|%d", p.P, p.S, p.L, p.V/window)
}

// Tally accumulates errors (forecast minus observed) for one provider,
// station, lead and day.
type Tally struct {
	N    int     `json:"n"`
	Err  float64 `json:"e"` // Σ error, °C
	Abs  float64 `json:"a"` // Σ |error|
	Sq   float64 `json:"q"` // Σ error²
	NH   int     `json:"nh,omitempty"`
	AbsH float64 `json:"ah,omitempty"`
	NW   int     `json:"nw,omitempty"`
	AbsW float64 `json:"aw,omitempty"`
}

func (t *Tally) add(o Tally) {
	t.N += o.N
	t.Err += o.Err
	t.Abs += o.Abs
	t.Sq += o.Sq
	t.NH += o.NH
	t.AbsH += o.AbsH
	t.NW += o.NW
	t.AbsW += o.AbsW
}

// Request is one remembered API call.
type Request struct {
	At    int64 `json:"t"`
	MS    int   `json:"ms"`
	OK    bool  `json:"ok"`
	Bytes int   `json:"b,omitempty"`
}

// DayCount is a provider's request total for one day.
type DayCount struct {
	Req int `json:"r"`
	OK  int `json:"ok"`
}

// Reading is what a provider (or the airport) says the weather is right now.
type Reading struct {
	Temp *float64 `json:"temp"`
	RH   *float64 `json:"rh"`
	Wind *float64 `json:"wind"`
}

// Snapshot is the latest side-by-side view for one station.
type Snapshot struct {
	At      int64                 `json:"at"`
	ObsAt   int64                 `json:"obsAt,omitempty"`
	Obs     *Reading              `json:"obs,omitempty"`
	Now     map[string]Reading    `json:"now"`
	Outlook map[string][]*float64 `json:"outlook"` // °C every outlookStep hours from At
}

// State is everything the benchmark remembers between runs.
type State struct {
	Started  int64                          `json:"started"`
	LastRun  int64                          `json:"lastRun"`
	Pending  []Pending                      `json:"pending"`
	Tallies  map[string]*Tally              `json:"tallies"`  // "day|provider|station|lead"
	Days     map[string]map[string]DayCount `json:"days"`     // provider → day → counts
	Recent   map[string][]Request           `json:"recent"`   // provider → latest requests
	LastErr  map[string]string              `json:"lastErr"`  // provider → most recent failure
	Latest   map[string]*Snapshot           `json:"latest"`   // station → snapshot
	Unscored int                            `json:"unscored"` // forecasts dropped for lack of an observation
}

// Bench ties the providers, stations and stored state together.
type Bench struct {
	Providers []provider.Provider
	Stations  []provider.Station
	Client    *http.Client
	UserAgent string
	StatePath string // where State is kept
	OutPath   string // the JSON file the site reads
	state     State
}

// Load reads saved state; a missing file means a fresh start.
func (b *Bench) Load() error {
	b.state = State{}
	raw, err := os.ReadFile(b.StatePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &b.state); err != nil {
			return fmt.Errorf("%s: %w", b.StatePath, err)
		}
	}
	s := &b.state
	if s.Tallies == nil {
		s.Tallies = map[string]*Tally{}
	}
	if s.Days == nil {
		s.Days = map[string]map[string]DayCount{}
	}
	if s.Recent == nil {
		s.Recent = map[string][]Request{}
	}
	if s.LastErr == nil {
		s.LastErr = map[string]string{}
	}
	if s.Latest == nil {
		s.Latest = map[string]*Snapshot{}
	}
	return nil
}

// Run does one full cycle and rewrites the state and the site's data file.
func (b *Bench) Run(ctx context.Context, now time.Time) error {
	now = now.UTC()
	s := &b.state
	if s.Started == 0 {
		s.Started = now.Unix()
	}

	obs, err := FetchObs(ctx, b.Client, b.UserAgent, b.Stations, 8)
	if err != nil {
		// Keep going: forecasts are still worth recording, scoring catches up next run.
		log.Printf("observations unavailable: %v", err)
	}
	b.score(obs, now)
	b.collect(ctx, obs, now)
	b.prune(now)
	s.LastRun = now.Unix()

	if err := writeJSON(b.StatePath, s, false); err != nil {
		return err
	}
	return writeJSON(b.OutPath, b.report(now), true)
}

// score settles every pending forecast whose moment has passed.
func (b *Bench) score(obs map[string][]Obs, now time.Time) {
	s := &b.state
	keep := s.Pending[:0]
	for _, p := range s.Pending {
		valid := time.Unix(p.V, 0).UTC()
		if now.Before(valid.Add(settleDelay)) {
			keep = append(keep, p)
			continue
		}
		o, ok := nearest(obs[p.S], valid, obsTolerance)
		if !ok {
			if now.After(valid.Add(giveUpAfter)) {
				s.Unscored++
			} else {
				keep = append(keep, p)
			}
			continue
		}
		if p.T == nil {
			continue
		}
		e := *p.T - o.Temp
		t := Tally{N: 1, Err: e, Abs: abs(e), Sq: e * e}
		if p.H != nil && o.RH != nil {
			t.NH, t.AbsH = 1, abs(*p.H-*o.RH)
		}
		if p.W != nil && o.Wind != nil {
			t.NW, t.AbsW = 1, abs(*p.W-*o.Wind)
		}
		key := fmt.Sprintf("%s|%s|%s|%d", valid.Format(time.DateOnly), p.P, p.S, p.L)
		if s.Tallies[key] == nil {
			s.Tallies[key] = &Tally{}
		}
		s.Tallies[key].add(t)
	}
	s.Pending = keep
}

// collect asks every provider about every station and files the answers.
func (b *Bench) collect(ctx context.Context, obs map[string][]Obs, now time.Time) {
	s := &b.state
	hour := now.Truncate(time.Hour)
	have := map[string]bool{}
	for _, p := range s.Pending {
		have[p.slot()] = true
	}
	steps := outlookHours/outlookStep + 1
	for _, st := range b.Stations {
		snap := &Snapshot{At: hour.Unix(), Now: map[string]Reading{}, Outlook: map[string][]*float64{}}
		if o, ok := nearest(obs[st.ICAO], now, 90*time.Minute); ok {
			snap.ObsAt = o.Time.Unix()
			snap.Obs = &Reading{Temp: round1(&o.Temp), RH: round1(o.RH), Wind: round1(o.Wind)}
		}
		s.Latest[st.ICAO] = snap
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range b.Providers {
		wg.Add(1)
		// One goroutine per provider: providers run side by side, but each
		// sees its stations one at a time so nobody gets a burst of requests.
		go func(p provider.Provider) {
			defer wg.Done()
			for _, st := range b.Stations {
				rctx, cancel := context.WithTimeout(ctx, 25*time.Second)
				r := p.Fetch(rctx, b.Client, b.UserAgent, st, now)
				cancel()

				mu.Lock()
				b.recordRequest(p.ID, r, now)
				if r.Err != nil {
					log.Printf("%s %s: %v", p.ID, st.ICAO, r.Err)
					mu.Unlock()
					continue
				}
				snap := s.Latest[st.ICAO]
				cur, ok := r.Forecast.At(now)
				if r.Forecast.Current != nil {
					cur, ok = *r.Forecast.Current, true
				}
				if ok {
					snap.Now[p.ID] = Reading{round1(cur.Temp), round1(cur.RH), round1(cur.Wind)}
				}
				line := make([]*float64, steps)
				for i := range line {
					if pt, ok := r.Forecast.At(hour.Add(time.Duration(i*outlookStep) * time.Hour)); ok {
						line[i] = round1(pt.Temp)
					}
				}
				snap.Outlook[p.ID] = line

				for _, lead := range Leads {
					var pt provider.Point
					valid := hour.Add(time.Duration(lead) * time.Hour)
					if lead == 0 {
						pt, valid = cur, now
					} else if pt, ok = r.Forecast.At(valid); !ok {
						continue
					}
					if !ok || pt.Temp == nil {
						continue
					}
					pen := Pending{P: p.ID, S: st.ICAO, L: lead, V: valid.Unix(), T: round1(pt.Temp), H: round1(pt.RH), W: round1(pt.Wind)}
					if !have[pen.slot()] {
						have[pen.slot()] = true
						s.Pending = append(s.Pending, pen)
					}
				}
				mu.Unlock()
			}
		}(p)
	}
	wg.Wait()
}

func (b *Bench) recordRequest(id string, r provider.Result, now time.Time) {
	s := &b.state
	day := now.Format(time.DateOnly)
	if s.Days[id] == nil {
		s.Days[id] = map[string]DayCount{}
	}
	c := s.Days[id][day]
	c.Req++
	if r.Err == nil {
		c.OK++
		delete(s.LastErr, id)
	} else {
		s.LastErr[id] = r.Err.Error()
	}
	s.Days[id][day] = c
	rec := append(s.Recent[id], Request{At: now.Unix(), MS: int(r.Latency.Milliseconds()), OK: r.Err == nil, Bytes: r.Bytes})
	if len(rec) > recentKept {
		rec = rec[len(rec)-recentKept:]
	}
	s.Recent[id] = rec
}

// prune forgets everything older than the scoring window.
func (b *Bench) prune(now time.Time) {
	cutoff := now.AddDate(0, 0, -windowDays).Format(time.DateOnly)
	for k := range b.state.Tallies {
		if k[:10] < cutoff {
			delete(b.state.Tallies, k)
		}
	}
	for _, days := range b.state.Days {
		for d := range days {
			if d < cutoff {
				delete(days, d)
			}
		}
	}
}

func writeJSON(path string, v any, pretty bool) error {
	var raw []byte
	var err error
	if pretty {
		raw, err = json.MarshalIndent(v, "", " ")
	} else {
		raw, err = json.Marshal(v)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Write beside the target and rename, so the site never reads half a file.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func round1(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := float64(int64(*v*10+copysign(0.5, *v))) / 10
	return &r
}

func copysign(m, s float64) float64 {
	if s < 0 {
		return -m
	}
	return m
}
