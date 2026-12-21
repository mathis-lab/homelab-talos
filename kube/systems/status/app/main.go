// status : dashboard one-page du cluster. Lit Prometheus et l'API Kubernetes (lecture
// seule), met le résultat en cache et sert la page + deux endpoints JSON.
//
//	GET /api/summary          tout le dashboard (cache rafraîchi toutes les REFRESH)
//	GET /api/series?range=1h  courbes des sparklines (1h | 24h)
//	GET /healthz /readyz      sondes
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/collect"
	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/kube"
	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/prom"
	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/web"
)

func main() {
	listen := flag.String("listen", env("LISTEN", ":8080"), "adresse d'écoute")
	promURL := flag.String("prometheus", env("PROMETHEUS_URL",
		"http://kps-kube-prometheus-stack-prometheus.monitoring.svc:9090"), "URL de Prometheus")
	kubeconfig := flag.String("kubeconfig", os.Getenv("KUBECONFIG"), "kubeconfig (vide = in-cluster)")
	refresh := flag.Duration("refresh", envDuration("REFRESH", 10*time.Second), "intervalle de collecte")
	debug := flag.Bool("debug", os.Getenv("DEBUG") != "", "logs de debug")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := kube.Config(*kubeconfig)
	if err != nil {
		log.Error("config Kubernetes", "err", err)
		os.Exit(1)
	}
	kc, err := kube.Start(ctx, cfg)
	if err != nil {
		log.Error("client Kubernetes", "err", err)
		os.Exit(1)
	}
	if err := kc.WaitSynced(ctx, time.Minute); err != nil {
		log.Error("cache Kubernetes", "err", err)
		os.Exit(1)
	}

	col := collect.New(prom.New(*promURL), kc, *refresh, log)
	go col.Run(ctx)

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		log.Error("assets", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/summary", func(w http.ResponseWriter, r *http.Request) {
		s := col.Summary()
		if s == nil {
			http.Error(w, "première collecte en cours", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, s)
	})
	mux.HandleFunc("GET /api/series", func(w http.ResponseWriter, r *http.Request) {
		set, err := col.Series(r.Context(), r.URL.Query().Get("range"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, set)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !kc.Synced() || col.Summary() == nil {
			http.Error(w, "pas prêt", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.Handle("GET /", staticHandler(http.FileServerFS(dist)))

	srv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Info("démarrage", "listen", *listen, "prometheus", *promURL, "refresh", refresh.String())
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("serveur HTTP", "err", err)
		os.Exit(1)
	}
}

// staticHandler : les assets Vite ont un hash dans leur nom → cache long ; index.html
// jamais en cache, pour qu'un nouveau déploiement soit pris au rechargement.
func staticHandler(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return d
	}
	return def
}
