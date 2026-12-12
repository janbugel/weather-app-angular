package bench

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"weatherbench/internal/provider"
)

// Score is the published accuracy of one provider at one lead time.
type Score struct {
	N       int      `json:"n"`
	MAE     float64  `json:"mae"`  // mean absolute temperature error, °C
	Bias    float64  `json:"bias"` // mean error: positive = forecasts too warm
	RMSE    float64  `json:"rmse"`
	MAERH   *float64 `json:"maeRh"`   // % points
	MAEWind *float64 `json:"maeWind"` // m/s
}

// Reliability is the published speed and availability of one provider.
type Reliability struct {
	Requests int       `json:"requests"`
	OKPct    *float64  `json:"okPct"`
	P50      *int      `json:"p50"`
	P95      *int      `json:"p95"`
	AvgKB    *float64  `json:"avgKb"`
	LastErr  string    `json:"lastError,omitempty"`
	Recent   []Request `json:"recent"`
}

// ProviderReport is everything the site shows about one provider.
type ProviderReport struct {
	provider.Info
	Leads       map[string]*Score            `json:"leads"`    // lead → score, all stations
	Stations    map[string]map[string]*Score `json:"stations"` // station → lead → score
	Daily       []DailyPoint                 `json:"daily"`
	Reliability Reliability                  `json:"reliability"`
}

// DailyPoint is one day's present-conditions error, for the trend line.
type DailyPoint struct {
	Day string  `json:"day"`
	MAE float64 `json:"mae"`
	N   int     `json:"n"`
}

// StationReport is a station plus its latest side-by-side snapshot.
type StationReport struct {
	provider.Station
	*Snapshot
}

// Report is the whole data file the static site reads.
type Report struct {
	GeneratedAt int64            `json:"generatedAt"`
	Started     int64            `json:"started"`
	WindowDays  int              `json:"windowDays"`
	Leads       []int            `json:"leads"`
	OutlookStep int              `json:"outlookStepHours"`
	Scored      int              `json:"scored"`
	Pending     int              `json:"pending"`
	Unscored    int              `json:"unscored"`
	Providers   []ProviderReport `json:"providers"`
	Stations    []StationReport  `json:"stations"`
}

func (b *Bench) report(now time.Time) Report {
	s := &b.state
	rep := Report{
		GeneratedAt: now.Unix(), Started: s.Started, WindowDays: windowDays,
		Leads: Leads, OutlookStep: outlookStep, Pending: len(s.Pending), Unscored: s.Unscored,
	}

	type key struct{ prov, station, lead string }
	overall := map[key]*Tally{}     // station == "" means all stations
	daily := map[[2]string]*Tally{} // provider, day → lead-0 tally
	for k, t := range s.Tallies {
		f := strings.Split(k, "|") // day, provider, station, lead
		if len(f) != 4 {
			continue
		}
		for _, kk := range []key{{f[1], "", f[3]}, {f[1], f[2], f[3]}} {
			if overall[kk] == nil {
				overall[kk] = &Tally{}
			}
			overall[kk].add(*t)
		}
		if f[3] == "0" {
			dk := [2]string{f[1], f[0]}
			if daily[dk] == nil {
				daily[dk] = &Tally{}
			}
			daily[dk].add(*t)
		}
		rep.Scored += t.N
	}

	for _, p := range b.Providers {
		pr := ProviderReport{Info: p.Info, Leads: map[string]*Score{}, Stations: map[string]map[string]*Score{}, Daily: []DailyPoint{}}
		for _, lead := range Leads {
			l := strconv.Itoa(lead)
			pr.Leads[l] = score(overall[key{p.ID, "", l}])
			for _, st := range b.Stations {
				if sc := score(overall[key{p.ID, st.ICAO, l}]); sc != nil {
					if pr.Stations[st.ICAO] == nil {
						pr.Stations[st.ICAO] = map[string]*Score{}
					}
					pr.Stations[st.ICAO][l] = sc
				}
			}
		}
		for dk, t := range daily {
			if dk[0] == p.ID && t.N > 0 {
				pr.Daily = append(pr.Daily, DailyPoint{Day: dk[1], MAE: r2(t.Abs / float64(t.N)), N: t.N})
			}
		}
		sort.Slice(pr.Daily, func(i, j int) bool { return pr.Daily[i].Day < pr.Daily[j].Day })
		pr.Reliability = b.reliability(p.ID)
		rep.Providers = append(rep.Providers, pr)
	}

	for _, st := range b.Stations {
		rep.Stations = append(rep.Stations, StationReport{Station: st, Snapshot: s.Latest[st.ICAO]})
	}
	return rep
}

func score(t *Tally) *Score {
	if t == nil || t.N == 0 {
		return nil
	}
	n := float64(t.N)
	sc := &Score{N: t.N, MAE: r2(t.Abs / n), Bias: r2(t.Err / n), RMSE: r2(math.Sqrt(t.Sq / n))}
	if t.NH > 0 {
		v := r2(t.AbsH / float64(t.NH))
		sc.MAERH = &v
	}
	if t.NW > 0 {
		v := r2(t.AbsW / float64(t.NW))
		sc.MAEWind = &v
	}
	return sc
}

func (b *Bench) reliability(id string) Reliability {
	s := &b.state
	rel := Reliability{Recent: s.Recent[id], LastErr: s.LastErr[id]}
	if rel.Recent == nil {
		rel.Recent = []Request{}
	}
	ok := 0
	for _, c := range s.Days[id] {
		rel.Requests += c.Req
		ok += c.OK
	}
	if rel.Requests > 0 {
		v := r2(100 * float64(ok) / float64(rel.Requests))
		rel.OKPct = &v
	}
	// Latency percentiles count successful requests only: a fast error is not a fast answer.
	var ms []int
	bytes := 0
	for _, r := range rel.Recent {
		if r.OK {
			ms = append(ms, r.MS)
			bytes += r.Bytes
		}
	}
	if len(ms) > 0 {
		sort.Ints(ms)
		p50, p95 := percentile(ms, 0.50), percentile(ms, 0.95)
		kb := r2(float64(bytes) / float64(len(ms)) / 1024)
		rel.P50, rel.P95, rel.AvgKB = &p50, &p95, &kb
	}
	return rel
}

// percentile uses the nearest-rank method on a sorted slice.
func percentile(sorted []int, q float64) int {
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func r2(v float64) float64 { return math.Round(v*100) / 100 }
