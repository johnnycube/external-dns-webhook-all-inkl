// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

// Command external-dns-webhook-allinkl is an external-dns webhook provider
// for zones hosted at all-inkl.com. It runs as a sidecar of external-dns,
// serves the webhook protocol on WEBHOOK_ADDRESS, health probes and
// Prometheus metrics on HEALTH_ADDRESS, and manages DNS records through the
// KAS API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/johnnycube/kasapi"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/provider"
	"sigs.k8s.io/external-dns/provider/webhook/api"

	"github.com/johnnycube/external-dns-webhook-all-inkl/internal/kasprovider"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// maxBodySize caps webhook request bodies; a change set for thousands of
// records stays well below it.
const maxBodySize = 8 << 20

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("external-dns-webhook-allinkl", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv, nil); err != nil {
		slog.Error("webhook exited", "error", err)
		os.Exit(1)
	}
}

// run starts both servers and blocks until ctx ends or a server fails. When
// ready is non-nil it receives the bound addresses once both listen.
func run(ctx context.Context, getenv func(string) string, ready chan<- [2]string) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	slog.SetDefault(log)

	reg := newRegistry()
	p, err := newProvider(cfg, getenv, log, reg)
	if err != nil {
		return err
	}

	webhookLn, healthLn, err := listen(ctx, cfg)
	if err != nil {
		return err
	}

	servers := []*http.Server{
		newServer(webhookHandler(p), cfg.timeout+30*time.Second),
		newServer(healthHandler(reg), 10*time.Second),
	}
	listeners := []net.Listener{webhookLn, healthLn}

	errc := make(chan error, len(servers))
	for i, s := range servers {
		go func() { errc <- s.Serve(listeners[i]) }()
	}
	log.Info("started", "version", version, "webhook", webhookLn.Addr().String(),
		"health", healthLn.Addr().String(), "domainFilter", cfg.domainFilter, "dryRun", cfg.dryRun)
	if ready != nil {
		ready <- [2]string{webhookLn.Addr().String(), healthLn.Addr().String()}
	}

	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(shutdownCtx)
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// newProvider builds the kasapi client and the provider on top of it, with
// the provider's metrics registered in reg.
func newProvider(cfg config, getenv func(string) string, log *slog.Logger, reg prometheus.Registerer) (*kasprovider.Provider, error) {
	client, err := kasapi.New(kasapi.Config{
		Login:     cfg.login,
		Password:  cfg.password,
		AuthType:  cfg.authType,
		UserAgent: "external-dns-webhook-allinkl/" + version,
		// Test hooks, not a supported setting; empty means the public KAS
		// endpoints.
		APIEndpoint:  getenv("KAS_API_ENDPOINT"),
		AuthEndpoint: getenv("KAS_AUTH_ENDPOINT"),
	})
	if err != nil {
		return nil, err
	}
	return kasprovider.New(client, kasprovider.Config{
		DomainFilter: endpoint.NewDomainFilterWithExclusions(cfg.domainFilter, cfg.excludeDomains),
		ZoneCacheTTL: cfg.zoneCacheTTL,
		Timeout:      cfg.timeout,
		DryRun:       cfg.dryRun,
		Logger:       log,
		Registerer:   reg,
	}), nil
}

// listen opens the webhook and health listeners, or neither.
func listen(ctx context.Context, cfg config) (webhook, health net.Listener, err error) {
	var lc net.ListenConfig
	webhook, err = lc.Listen(ctx, "tcp", cfg.webhookAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("webhook listener: %w", err)
	}
	health, err = lc.Listen(ctx, "tcp", cfg.healthAddr)
	if err != nil {
		_ = webhook.Close()
		return nil, nil, fmt.Errorf("health listener: %w", err)
	}
	return webhook, health, nil
}

// webhookHandler serves the external-dns webhook protocol: negotiation on /,
// GET and POST /records, POST /adjustendpoints.
func webhookHandler(p provider.Provider) http.Handler {
	s := &api.WebhookServer{Provider: p, MaxBodySize: maxBodySize}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.NegotiateHandler)
	mux.HandleFunc(api.UrlRecords, s.RecordsHandler)
	mux.HandleFunc(api.UrlAdjustEndpoints, s.AdjustEndpointsHandler)
	return mux
}

// healthHandler answers the kubelet probes and serves /metrics. The probes
// deliberately do not call KAS: a probe every few seconds would eat into the
// flood-protection budget, and a KAS outage is not fixed by restarting the
// pod.
func healthHandler(reg *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) }
	mux.HandleFunc("/healthz", ok)
	mux.HandleFunc("/readyz", ok)
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
	return mux
}

// newRegistry returns a registry with the Go runtime and process metrics and
// allinkl_webhook_build_info; the provider adds its own.
func newRegistry() *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace:   kasprovider.MetricsNamespace,
			Name:        "build_info",
			Help:        "Always 1; the version label carries the webhook version.",
			ConstLabels: prometheus.Labels{"version": version},
		}, func() float64 { return 1 }),
	)
	return reg
}

func newServer(h http.Handler, writeTimeout time.Duration) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       2 * time.Minute,
	}
}

func newLogger(cfg config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.logLevel}
	if cfg.logJSON {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
