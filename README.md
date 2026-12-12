# Weatherbench

A benchmark of weather forecast providers. A small Go program asks each
provider for forecasts at twelve airports, then scores those forecasts against
what the airports actually reported. A static page (plain HTML, CSS and
JavaScript, no build step) shows the results.

## What it measures

- **Accuracy**: temperature error, bias, humidity and wind error, for each
  provider's reading of the present and for forecasts 6, 24, 48 and 72 hours
  ahead. The reference is the airport's own weather report (METAR) taken within
  35 minutes of the forecast's valid time.
- **Speed and reliability**: median and 95th-percentile response time, success
  rate and payload size, measured from wherever the collector runs.
- **Side by side**: every provider's current reading and 72-hour outlook for
  one airport, next to the latest observation.

Scores cover a rolling 30 days. Longer-lead scores appear once those forecasts
come due: the first 72-hour score needs 72 hours of running.

## Providers

| Provider | Data behind it | Notes |
|---|---|---|
| [Open-Meteo](https://open-meteo.com) | blend of national models | hourly |
| [MET Norway](https://api.met.no) | MET Norway / ECMWF | hourly, then 6-hourly |
| [wttr.in](https://wttr.in) | World Weather Online | 3-hourly, whole degrees |
| [7Timer!](https://www.7timer.info) | raw NOAA GFS | 3-hourly, whole degrees, no usable wind |

All four are free and need no API key. Observations come from
[aviationweather.gov](https://aviationweather.gov/data/api/).

To add a provider, write one function in `internal/provider/sources.go` that
builds the request URL and parses the response into `Forecast`, add it to
`All()`, and drop a captured response into `testdata/` for the parser test.
The site has four series colours; a fifth provider needs a fifth colour in
`web/style.css` and `web/app.js`.

## Running it

```sh
go run ./cmd/weatherbench serve     # collect every hour and serve the site on :8080
go run ./cmd/weatherbench update    # collect once and exit (for cron)
go test ./...
```

Flags: `-web` (site directory), `-state` (history file), `-only` (comma-separated
provider ids), `-interval` and `-addr` for `serve`, and `-user-agent`. MET
Norway asks callers to identify themselves; set `-user-agent` or
`WEATHERBENCH_USER_AGENT` to something that names you or your site.

Each cycle rewrites two files:

- `data/state.json`: the collector's memory (forecasts awaiting their moment,
  error tallies, recent request timings)
- `web/data/benchmark.json`: the finished report the page reads

## Layout

```
cmd/weatherbench/     command-line entry point (serve, update)
internal/provider/    one adapter per weather API, plus the station list
internal/bench/       collection cycle, scoring, report
web/                  the static site
data/state.json       collector history
```

## Deployment

**One machine.** Run `weatherbench serve` anywhere that can keep a process
alive. It serves the site and keeps the data fresh.

**Static hosting plus GitHub Actions.** `.github/workflows/collect.yml` runs
`weatherbench update` hourly and force-pushes the result to a `data` branch
(one commit, replaced each run, so history does not grow). The page reads
`benchmark.json` from that branch through the URL in `web/config.js` and uses
whichever is newer, that copy or the one deployed with the site. `web/` can
then sit on any static host. `wrangler.jsonc` points Cloudflare at it.

The schedule only runs from the default branch. If this repository is forked
or renamed, update the URL in `web/config.js`.
