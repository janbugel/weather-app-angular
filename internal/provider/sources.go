package provider

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // wttr.in reports local time; don't depend on the host's zoneinfo
)

// OpenMeteo is api.open-meteo.com: hourly, blends national weather models.
func OpenMeteo() Provider {
	const vars = "temperature_2m,relative_humidity_2m,wind_speed_10m"
	return Provider{
		Info: Info{"open-meteo", "Open-Meteo", "https://open-meteo.com", "Blend of national models (ECMWF, ICON, GFS…)", "1 h"},
		URL: func(s Station) string {
			return fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=%s&hourly=%s&forecast_days=4&wind_speed_unit=ms&timeformat=unixtime&timezone=UTC", s.Lat, s.Lon, vars, vars)
		},
		Parse: func(body []byte, _ Station, _ time.Time) (Forecast, error) {
			var r struct {
				Current *struct {
					Time int64    `json:"time"`
					T    *float64 `json:"temperature_2m"`
					RH   *float64 `json:"relative_humidity_2m"`
					W    *float64 `json:"wind_speed_10m"`
				} `json:"current"`
				Hourly struct {
					Time []int64    `json:"time"`
					T    []*float64 `json:"temperature_2m"`
					RH   []*float64 `json:"relative_humidity_2m"`
					W    []*float64 `json:"wind_speed_10m"`
				} `json:"hourly"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				return Forecast{}, err
			}
			var f Forecast
			if c := r.Current; c != nil && c.T != nil {
				f.Current = &Point{Time: time.Unix(c.Time, 0).UTC(), Temp: c.T, RH: c.RH, Wind: c.W}
			}
			h := r.Hourly
			for i, ts := range h.Time {
				if i >= len(h.T) || h.T[i] == nil {
					continue
				}
				p := Point{Time: time.Unix(ts, 0).UTC(), Temp: h.T[i]}
				if i < len(h.RH) {
					p.RH = h.RH[i]
				}
				if i < len(h.W) {
					p.Wind = h.W[i]
				}
				f.Series = append(f.Series, p)
			}
			return f, nil
		},
	}
}

// MetNo is the Norwegian Meteorological Institute's locationforecast.
func MetNo() Provider {
	return Provider{
		Info: Info{"met-no", "MET Norway", "https://api.met.no", "MET Norway / ECMWF", "1 h, then 6 h"},
		URL: func(s Station) string {
			return fmt.Sprintf("https://api.met.no/weatherapi/locationforecast/2.0/compact?lat=%.4f&lon=%.4f", s.Lat, s.Lon)
		},
		Parse: func(body []byte, _ Station, _ time.Time) (Forecast, error) {
			var r struct {
				Properties struct {
					Timeseries []struct {
						Time time.Time `json:"time"`
						Data struct {
							Instant struct {
								Details struct {
									T  *float64 `json:"air_temperature"`
									RH *float64 `json:"relative_humidity"`
									W  *float64 `json:"wind_speed"`
								} `json:"details"`
							} `json:"instant"`
						} `json:"data"`
					} `json:"timeseries"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				return Forecast{}, err
			}
			var f Forecast
			for _, ts := range r.Properties.Timeseries {
				d := ts.Data.Instant.Details
				if d.T == nil {
					continue
				}
				f.Series = append(f.Series, Point{Time: ts.Time.UTC(), Temp: d.T, RH: d.RH, Wind: d.W})
			}
			return f, nil
		},
	}
}

// Wttr is wttr.in, a front end to World Weather Online data. It reports
// whole degrees, three-hourly, in the location's local time.
func Wttr() Provider {
	num := func(s string) *float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil
		}
		return &v
	}
	kmh := func(s string) *float64 {
		if v := num(s); v != nil {
			return ptr(*v / 3.6)
		}
		return nil
	}
	return Provider{
		Info: Info{"wttr", "wttr.in", "https://wttr.in", "World Weather Online", "3 h, whole °C"},
		URL: func(s Station) string {
			return fmt.Sprintf("https://wttr.in/%.4f,%.4f?format=j1", s.Lat, s.Lon)
		},
		Parse: func(body []byte, st Station, now time.Time) (Forecast, error) {
			var r struct {
				Current []struct {
					T  string `json:"temp_C"`
					RH string `json:"humidity"`
					W  string `json:"windspeedKmph"`
				} `json:"current_condition"`
				Weather []struct {
					Date   string `json:"date"`
					Hourly []struct {
						Time string `json:"time"` // "0", "300", … "2100"
						T    string `json:"tempC"`
						RH   string `json:"humidity"`
						W    string `json:"windspeedKmph"`
					} `json:"hourly"`
				} `json:"weather"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				return Forecast{}, err
			}
			loc, err := time.LoadLocation(st.TZ)
			if err != nil {
				return Forecast{}, err
			}
			var f Forecast
			if len(r.Current) > 0 && num(r.Current[0].T) != nil {
				c := r.Current[0]
				f.Current = &Point{Time: now, Temp: num(c.T), RH: num(c.RH), Wind: kmh(c.W)}
			}
			for _, day := range r.Weather {
				d, err := time.ParseInLocation("2006-01-02", day.Date, loc)
				if err != nil {
					continue
				}
				for _, h := range day.Hourly {
					hhmm, err := strconv.Atoi(h.Time)
					if err != nil || num(h.T) == nil {
						continue
					}
					t := time.Date(d.Year(), d.Month(), d.Day(), hhmm/100, hhmm%100, 0, 0, loc)
					f.Series = append(f.Series, Point{Time: t.UTC(), Temp: num(h.T), RH: num(h.RH), Wind: kmh(h.W)})
				}
			}
			return f, nil
		},
	}
}

// SevenTimer is 7timer.info: raw NOAA GFS output, three-hourly, whole degrees.
// Its wind is a coarse 1–8 scale, so wind is left out rather than guessed.
func SevenTimer() Provider {
	return Provider{
		Info: Info{"7timer", "7Timer!", "https://www.7timer.info", "NOAA GFS (raw)", "3 h, whole °C"},
		URL: func(s Station) string {
			return fmt.Sprintf("https://www.7timer.info/bin/civil.php?lon=%.3f&lat=%.3f&ac=0&unit=metric&output=json&tzshift=0", s.Lon, s.Lat)
		},
		Parse: func(body []byte, _ Station, _ time.Time) (Forecast, error) {
			var r struct {
				Init   string `json:"init"` // YYYYMMDDHH, UTC
				Series []struct {
					Hours int     `json:"timepoint"`
					T     float64 `json:"temp2m"`
					RH    string  `json:"rh2m"`
				} `json:"dataseries"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				return Forecast{}, err
			}
			init, err := time.Parse("2006010215", r.Init)
			if err != nil {
				return Forecast{}, fmt.Errorf("bad init time %q", r.Init)
			}
			var f Forecast
			for _, d := range r.Series {
				if d.T < -90 || d.T > 70 { // -9999 marks missing data
					continue
				}
				p := Point{Time: init.Add(time.Duration(d.Hours) * time.Hour), Temp: ptr(d.T)}
				if v, err := strconv.ParseFloat(strings.TrimSuffix(d.RH, "%"), 64); err == nil && v >= 0 && v <= 100 {
					p.RH = &v
				}
				f.Series = append(f.Series, p)
			}
			return f, nil
		},
	}
}
