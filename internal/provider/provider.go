// Package provider adapts weather APIs to one common forecast shape.
package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"
)

// Station is a place we benchmark at: an airport, because airports publish
// independent hourly observations (METAR) to score forecasts against.
type Station struct {
	ICAO string  `json:"id"`
	City string  `json:"city"`
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	TZ   string  `json:"tz"`
}

// Point is one moment of weather. Nil fields are values the source does not give.
type Point struct {
	Time time.Time
	Temp *float64 // °C
	RH   *float64 // %
	Wind *float64 // m/s
}

// Forecast is what a provider said in one response.
type Forecast struct {
	Current *Point  // the provider's own "now" reading, if it has one
	Series  []Point // forecast points, any spacing
}

// Info describes a provider for the site.
type Info struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Home   string `json:"home"`
	Source string `json:"source"` // where its data comes from
	Step   string `json:"step"`   // native time resolution
}

// Provider is one weather API.
type Provider struct {
	Info
	URL   func(Station) string
	Parse func(body []byte, st Station, now time.Time) (Forecast, error)
}

// Result is the outcome of one request, successful or not.
type Result struct {
	Forecast Forecast
	Latency  time.Duration
	Bytes    int
	Status   int // HTTP status, 0 when the request never completed
	Err      error
}

// Fetch calls the provider for one station and times it.
func (p Provider) Fetch(ctx context.Context, c *http.Client, userAgent string, st Station, now time.Time) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL(st), nil)
	if err != nil {
		return Result{Err: err}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return Result{Latency: time.Since(start), Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	r := Result{Latency: time.Since(start), Bytes: len(body), Status: resp.StatusCode}
	if err != nil {
		r.Err = err
		return r
	}
	if resp.StatusCode != http.StatusOK {
		r.Err = fmt.Errorf("HTTP %d", resp.StatusCode)
		return r
	}
	r.Forecast, r.Err = p.Parse(body, st, now)
	if r.Err == nil && len(r.Forecast.Series) == 0 {
		r.Err = fmt.Errorf("response had no forecast points")
	}
	return r
}

// maxGap is the widest hole between two forecast points we will interpolate across.
const maxGap = 6 * time.Hour

// At returns the forecast for time t, interpolating linearly between the two
// surrounding points. ok is false when t is outside what the provider covered.
func (f Forecast) At(t time.Time) (Point, bool) {
	s := f.Series
	if len(s) == 0 {
		return Point{}, false
	}
	sort.Slice(s, func(i, j int) bool { return s[i].Time.Before(s[j].Time) })
	i := sort.Search(len(s), func(i int) bool { return !s[i].Time.Before(t) })
	switch {
	case i == len(s):
		return Point{}, false
	case s[i].Time.Equal(t):
		return s[i], true
	case i == 0:
		// Slightly before the first point: the first point is the best we have.
		if s[0].Time.Sub(t) <= 90*time.Minute {
			p := s[0]
			p.Time = t
			return p, true
		}
		return Point{}, false
	}
	a, b := s[i-1], s[i]
	span := b.Time.Sub(a.Time)
	if span > maxGap {
		return Point{}, false
	}
	w := float64(t.Sub(a.Time)) / float64(span)
	return Point{Time: t, Temp: lerp(a.Temp, b.Temp, w), RH: lerp(a.RH, b.RH, w), Wind: lerp(a.Wind, b.Wind, w)}, true
}

func lerp(a, b *float64, w float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	v := *a + (*b-*a)*w
	return &v
}

func ptr(v float64) *float64 { return &v }

// All is every provider the benchmark knows, in display order. The order is
// fixed so each provider keeps its colour on the site.
func All() []Provider {
	return []Provider{OpenMeteo(), MetNo(), Wttr(), SevenTimer()}
}

// Stations is the fixed set of airports the benchmark runs at, chosen to
// spread across climates and continents.
func Stations() []Station {
	return []Station{
		{"EGLL", "London", "Heathrow", 51.4775, -0.4614, "Europe/London"},
		{"EDDB", "Berlin", "Brandenburg", 52.3667, 13.5033, "Europe/Berlin"},
		{"BIRK", "Reykjavik", "Reykjavik Airport", 64.1300, -21.9406, "Atlantic/Reykjavik"},
		{"KJFK", "New York", "John F. Kennedy", 40.6398, -73.7789, "America/New_York"},
		{"KDEN", "Denver", "Denver International", 39.8617, -104.6731, "America/Denver"},
		{"SBGR", "São Paulo", "Guarulhos", -23.4356, -46.4731, "America/Sao_Paulo"},
		{"FAOR", "Johannesburg", "O. R. Tambo", -26.1392, 28.2460, "Africa/Johannesburg"},
		{"OMDB", "Dubai", "Dubai International", 25.2528, 55.3644, "Asia/Dubai"},
		{"VIDP", "Delhi", "Indira Gandhi", 28.5665, 77.1031, "Asia/Kolkata"},
		{"WSSS", "Singapore", "Changi", 1.3502, 103.9940, "Asia/Singapore"},
		{"RJTT", "Tokyo", "Haneda", 35.5523, 139.7798, "Asia/Tokyo"},
		{"YSSY", "Sydney", "Kingsford Smith", -33.9461, 151.1772, "Australia/Sydney"},
	}
}
