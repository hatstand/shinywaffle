package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/golang/protobuf/proto"
	"github.com/hatstand/shinywaffle"
	"github.com/hatstand/shinywaffle/control"
	"github.com/hatstand/shinywaffle/sniff"
)

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return v
	}
	return def
}

// ringLog keeps the most recent log lines for the status page.
type ringLog struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func (r *ringLog) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		r.lines = append(r.lines, l)
	}
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
	return len(p), nil
}

func (r *ringLog) dump(w io.Writer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.lines {
		fmt.Fprintln(w, l)
	}
}

// frostAll sends the "off" (frost) command to every radiator in the config.
func frostAll(radio *shinywaffle.CC1101, logger *log.Logger) error {
	text, err := os.ReadFile(*config)
	if err != nil {
		return err
	}
	var cfg control.Config
	if err := proto.UnmarshalText(string(text), &cfg); err != nil {
		return err
	}
	for _, z := range cfg.Zone {
		for _, r := range z.Radiator {
			logger.Printf("setting %s radiator %x to frost before sniffing", z.GetName(), r.GetAddress())
			p := control.OffPacket(r.GetAddress())
			for i := 0; i < 3; i++ {
				if err := radio.Send(p); err != nil {
					logger.Printf("send failed: %v", err)
				}
			}
		}
	}
	return nil
}

func runSniffer() error {
	ring := &ringLog{max: 500}
	logger := log.New(io.MultiWriter(os.Stdout, ring), "sniff: ", log.LstdFlags|log.Lmicroseconds)

	profile, ok := sniff.Profiles[*sniffProfile]
	if !ok {
		// Allow SNIFF=1/true as shorthand for the basic profile.
		if *sniffProfile != "1" && *sniffProfile != "true" {
			return fmt.Errorf("unknown sniff profile %q, want one of %s", *sniffProfile, strings.Join(sniff.ProfileNames(), ", "))
		}
		profile = sniff.Profiles["basic"]
	}
	extra, err := sniff.ParseRegs(*sniffRegs)
	if err != nil {
		return err
	}

	// Keep the healthcheck happy and expose recent output, e.g. over tailscale.
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "OK")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		ring.dump(w)
	})
	srv := &http.Server{Addr: ":" + strconv.Itoa(*port), Handler: mux}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Printf("http server: %v", err)
		}
	}()
	defer srv.Close()

	radio, err := shinywaffle.OpenCC1101()
	if err != nil {
		return fmt.Errorf("opening CC1101: %w", err)
	}
	defer radio.Close()

	logger.Printf("SNIFF MODE: heating control is disabled; unset SNIFF to resume")
	if *sniffFrost {
		if err := frostAll(radio, logger); err != nil {
			logger.Printf("failed to set radiators to frost: %v", err)
		}
		// Sending leaves the radio idle with default settings; Run reconfigures it.
		time.Sleep(100 * time.Millisecond)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return sniff.Run(ctx, radio, sniff.Config{
		Profile:       profile,
		Extra:         extra,
		RSSIThreshold: *sniffRSSI,
		Logf:          logger.Printf,
	})
}
