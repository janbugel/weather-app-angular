package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"weatherbench/internal/provider"
)

// fakeWeb answers provider and observation requests from memory.
type fakeWeb struct {
	obsTemp float64
	obsAt   time.Time
}

func (f fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	switch r.URL.Host {
	case "aviationweather.gov":
		// Like the real feed: a report every half hour for the last eight hours.
		var reports []string
		for m := 0; m <= 480; m += 30 {
			at := f.obsAt.Add(-time.Duration(m) * time.Minute)
			reports = append(reports, fmt.Sprintf(`{"icaoId":"TEST","obsTime":%d,"temp":%v,"dewp":%v,"wspd":10}`, at.Unix(), f.obsTemp, f.obsTemp))
		}
		body = "[" + strings.Join(reports, ",") + "]"
	default:
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("down")), Header: http.Header{}}, nil
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

// steady forecasts a constant temperature for four days.
func steady(id string, temp float64, start time.Time) provider.Provider {
	return provider.Provider{
		Info: provider.Info{ID: id, Name: id},
		URL:  func(provider.Station) string { return "https://aviationweather.gov/fake" },
		Parse: func([]byte, provider.Station, time.Time) (provider.Forecast, error) {
			var f provider.Forecast
			for h := -1; h <= 96; h++ {
				t := temp
				f.Series = append(f.Series, provider.Point{Time: start.Add(time.Duration(h) * time.Hour), Temp: &t})
			}
			return f, nil
		},
	}
}

func down(id string) provider.Provider {
	p := steady(id, 0, time.Time{})
	p.URL = func(provider.Station) string { return "https://down.invalid/" }
	return p
}

func TestCycleScoresForecastsAgainstObservations(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) // a 6-hourly issue time
	web := &fakeWeb{obsTemp: 20, obsAt: t0}
	b := &Bench{
		Providers: []provider.Provider{steady("warm", 22, t0), steady("cold", 19, t0), down("dead")},
		Stations:  []provider.Station{{ICAO: "TEST", TZ: "UTC"}},
		Client:    &http.Client{Transport: web},
		StatePath: filepath.Join(dir, "state.json"),
		OutPath:   filepath.Join(dir, "out.json"),
	}
	run := func(at time.Time) Report {
		t.Helper()
		web.obsAt = at
		if err := b.Load(); err != nil { // reload every time: state must survive on disk
			t.Fatal(err)
		}
		if err := b.Run(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(b.OutPath)
		var rep Report
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		return rep
	}

	rep := run(t0)
	if rep.Scored != 0 {
		t.Fatalf("scored %d forecasts before any could be verified", rep.Scored)
	}
	if want := 2 * len(Leads); rep.Pending != want {
		t.Fatalf("pending = %d, want %d", rep.Pending, want)
	}
	if again := run(t0.Add(5 * time.Minute)); again.Pending != rep.Pending {
		t.Fatalf("a second run in the same hour added forecasts: %d → %d", rep.Pending, again.Pending)
	}

	rep = run(t0.Add(time.Hour)) // the "now" readings from t0 are verifiable
	warm, cold, dead := rep.Providers[0], rep.Providers[1], rep.Providers[2]
	if s := warm.Leads["0"]; s == nil || s.N != 1 || s.MAE != 2 || s.Bias != 2 {
		t.Errorf("warm now-score = %+v, want n=1 mae=2 bias=+2", s)
	}
	if s := cold.Leads["0"]; s == nil || s.MAE != 1 || s.Bias != -1 {
		t.Errorf("cold now-score = %+v, want mae=1 bias=-1", s)
	}
	if warm.Leads["6"] != nil {
		t.Error("6 h forecast scored after only 1 h")
	}
	if dead.Reliability.OKPct == nil || *dead.Reliability.OKPct != 0 || dead.Reliability.LastErr == "" || dead.Reliability.P50 != nil {
		t.Errorf("dead provider reliability = %+v", dead.Reliability)
	}
	if warm.Reliability.OKPct == nil || *warm.Reliability.OKPct != 100 {
		t.Errorf("warm provider ok%% = %v", warm.Reliability.OKPct)
	}

	rep = run(t0.Add(6*time.Hour + 30*time.Minute))
	if s := rep.Providers[0].Leads["6"]; s == nil || s.N != 1 || s.MAE != 2 {
		t.Errorf("warm 6 h score = %+v, want n=1 mae=2", s)
	}
	if st := rep.Stations[0]; st.Obs == nil || *st.Obs.Temp != 20 || *st.Now["cold"].Temp != 19 || len(st.Outlook["warm"]) != 25 {
		t.Errorf("station snapshot wrong: %+v", st.Snapshot)
	}
}

func TestParseObs(t *testing.T) {
	obs, err := parseObs([]byte(`[{"icaoId":"A","obsTime":200,"temp":10,"dewp":10,"wspd":"VRB"},{"icaoId":"A","obsTime":100,"temp":5,"dewp":0,"wspd":10},{"icaoId":"A","obsTime":300,"temp":null}]`))
	if err != nil {
		t.Fatal(err)
	}
	a := obs["A"]
	if len(a) != 2 || a[0].Temp != 5 {
		t.Fatalf("got %+v, want two reports oldest first", a)
	}
	if *a[1].RH != 100 || a[1].Wind != nil {
		t.Errorf("saturated report: rh=%v wind=%v", *a[1].RH, a[1].Wind)
	}
	if rh := *a[0].RH; rh < 69 || rh > 71 {
		t.Errorf("5 °C / 0 °C dew point → %.1f %% RH, want about 70", rh)
	}
	if w := *a[0].Wind; w < 5.1 || w > 5.2 {
		t.Errorf("10 kt → %.2f m/s", w)
	}
}
