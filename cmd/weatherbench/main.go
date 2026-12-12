// Command weatherbench collects weather forecasts from several providers,
// scores them against airport observations and publishes the results as a
// JSON file that a static site reads.
//
//	weatherbench update   run one collection cycle and exit (for cron)
//	weatherbench serve    run a cycle every -interval and serve the site
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"weatherbench/internal/bench"
	"weatherbench/internal/provider"
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "update" && os.Args[1] != "serve") {
		fmt.Fprintln(os.Stderr, "usage: weatherbench <update|serve> [flags]   (-h lists flags)")
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	web := fs.String("web", "web", "directory of the static site")
	state := fs.String("state", "data/state.json", "file the benchmark keeps its history in")
	only := fs.String("only", "", "comma-separated provider ids to run (default: all)")
	ua := fs.String("user-agent", envOr("WEATHERBENCH_USER_AGENT", "weatherbench/1.0"), "User-Agent sent to providers; MET Norway asks for one that identifies you")
	addr := fs.String("addr", ":8080", "serve: listen address")
	interval := fs.Duration("interval", time.Hour, "serve: time between collection cycles")
	fs.Parse(os.Args[2:])

	providers := provider.All()
	if *only != "" {
		ids := strings.Split(*only, ",")
		providers = slices.DeleteFunc(providers, func(p provider.Provider) bool { return !slices.Contains(ids, p.ID) })
		if len(providers) == 0 {
			log.Fatalf("-only %q matches no provider", *only)
		}
	}
	b := &bench.Bench{
		Providers: providers,
		Stations:  provider.Stations(),
		Client:    &http.Client{Timeout: 30 * time.Second},
		UserAgent: *ua,
		StatePath: *state,
		OutPath:   filepath.Join(*web, "data", "benchmark.json"),
	}
	if err := b.Load(); err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cycle := func() error {
		start := time.Now()
		if err := b.Run(ctx, start); err != nil {
			return err
		}
		log.Printf("cycle done in %s", time.Since(start).Round(time.Millisecond))
		return nil
	}

	if cmd == "update" {
		if err := cycle(); err != nil {
			log.Fatal(err)
		}
		return
	}

	go func() {
		for {
			if err := cycle(); err != nil {
				log.Printf("cycle failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(*interval):
			}
		}
	}()
	srv := &http.Server{Addr: *addr, Handler: noCacheData(http.FileServer(http.Dir(*web))), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Printf("serving %s on %s, collecting every %s", *web, *addr, *interval)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// noCacheData keeps browsers from holding on to a stale benchmark file.
func noCacheData(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/data/") {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
