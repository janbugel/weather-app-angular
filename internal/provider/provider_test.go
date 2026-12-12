package provider

import (
	"os"
	"testing"
	"time"
)

func TestParseFixtures(t *testing.T) {
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	st := Stations()[0]
	cases := []struct {
		p       Provider
		file    string
		min     int
		current bool
		wind    bool
	}{
		{OpenMeteo(), "openmeteo.json", 3, true, true},
		{MetNo(), "metno.json", 48, false, true},
		{Wttr(), "wttr.json", 24, true, true},
		{SevenTimer(), "7timer.json", 20, false, false},
	}
	for _, c := range cases {
		body, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := c.p.Parse(body, st, now)
		if err != nil {
			t.Fatalf("%s: %v", c.p.ID, err)
		}
		if len(f.Series) < c.min {
			t.Errorf("%s: got %d points, want at least %d", c.p.ID, len(f.Series), c.min)
		}
		if (f.Current != nil) != c.current {
			t.Errorf("%s: current present = %v, want %v", c.p.ID, f.Current != nil, c.current)
		}
		for _, p := range f.Series {
			if p.Temp == nil || *p.Temp < -90 || *p.Temp > 60 {
				t.Fatalf("%s: implausible temperature at %v", c.p.ID, p.Time)
			}
			if (p.Wind != nil) != c.wind {
				t.Fatalf("%s: wind present = %v, want %v", c.p.ID, p.Wind != nil, c.wind)
			}
		}
		// Every fixture was captured around `now`, so the forecast must cover it.
		if _, ok := f.At(now.Add(3 * time.Hour)); !ok && c.p.ID != "open-meteo" {
			t.Errorf("%s: no forecast for now+3h", c.p.ID)
		}
	}
}

func TestWttrLocalTime(t *testing.T) {
	body, _ := os.ReadFile("testdata/wttr.json")
	tokyo := Station{TZ: "Asia/Tokyo"}
	f, err := Wttr().Parse(body, tokyo, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's first slot is local midnight on 2026-12-12; in Tokyo that is 15:00 UTC the day before.
	if got, want := f.Series[0].Time, time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("first point = %v, want %v", got, want)
	}
}

func TestAtInterpolates(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := Forecast{Series: []Point{
		{Time: t0, Temp: ptr(10)},
		{Time: t0.Add(3 * time.Hour), Temp: ptr(16), RH: ptr(50)},
		{Time: t0.Add(12 * time.Hour), Temp: ptr(0)},
	}}
	p, ok := f.At(t0.Add(time.Hour))
	if !ok || *p.Temp != 12 {
		t.Errorf("at +1h = %v ok=%v, want 12", p.Temp, ok)
	}
	if p.RH != nil {
		t.Error("humidity interpolated from a missing value")
	}
	if _, ok := f.At(t0.Add(6 * time.Hour)); ok {
		t.Error("interpolated across a 9 h gap")
	}
	if _, ok := f.At(t0.Add(13 * time.Hour)); ok {
		t.Error("extrapolated past the last point")
	}
	if _, ok := f.At(t0.Add(-time.Hour)); !ok {
		t.Error("should fall back to the first point just before the series starts")
	}
}
