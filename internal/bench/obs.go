package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"weatherbench/internal/provider"
)

// Obs is one airport weather report (METAR): the ground truth forecasts are scored against.
type Obs struct {
	Time time.Time
	Temp float64  // °C
	RH   *float64 // %, derived from temperature and dew point
	Wind *float64 // m/s
}

const knotsToMS = 0.514444

// FetchObs returns the last few hours of reports for every station, oldest first.
func FetchObs(ctx context.Context, c *http.Client, userAgent string, stations []provider.Station, hours int) (map[string][]Obs, error) {
	ids := make([]string, len(stations))
	for i, s := range stations {
		ids[i] = s.ICAO
	}
	url := fmt.Sprintf("https://aviationweather.gov/api/data/metar?ids=%s&format=json&hours=%d", strings.Join(ids, ","), hours)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("observations: HTTP %d", resp.StatusCode)
	}
	return parseObs(body)
}

func parseObs(body []byte) (map[string][]Obs, error) {
	var raw []struct {
		ID   string   `json:"icaoId"`
		Time int64    `json:"obsTime"`
		Temp *float64 `json:"temp"`
		Dewp *float64 `json:"dewp"`
		Wspd any      `json:"wspd"` // knots; occasionally a string
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("observations: %w", err)
	}
	out := map[string][]Obs{}
	for _, r := range raw {
		if r.Temp == nil || r.Time == 0 {
			continue
		}
		o := Obs{Time: time.Unix(r.Time, 0).UTC(), Temp: *r.Temp}
		if r.Dewp != nil {
			rh := relativeHumidity(*r.Temp, *r.Dewp)
			o.RH = &rh
		}
		if kt, ok := r.Wspd.(float64); ok {
			ms := kt * knotsToMS
			o.Wind = &ms
		}
		out[r.ID] = append(out[r.ID], o)
	}
	for id := range out {
		sort.Slice(out[id], func(i, j int) bool { return out[id][i].Time.Before(out[id][j].Time) })
	}
	return out, nil
}

// relativeHumidity uses the Magnus approximation.
func relativeHumidity(t, dew float64) float64 {
	e := func(x float64) float64 { return math.Exp(17.625 * x / (243.04 + x)) }
	return math.Min(100, 100*e(dew)/e(t))
}

// nearest returns the report closest to t, if one lies within tol.
func nearest(obs []Obs, t time.Time, tol time.Duration) (Obs, bool) {
	var best Obs
	bestD := tol + 1
	for _, o := range obs {
		d := o.Time.Sub(t)
		if d < 0 {
			d = -d
		}
		if d < bestD {
			best, bestD = o, d
		}
	}
	return best, bestD <= tol
}
