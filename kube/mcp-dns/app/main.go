// mcp-dns : serveur MCP (streamable HTTP) qui gère les zones DNS d'un compte OVH (kube/mcp-dns).
// Joint uniquement par le Pomerium des connecteurs Claude (kube/mcp-auth), qui porte l'OAuth.
//
//	mcp-dns              sert /mcp sur LISTEN (défaut :8000)
//	mcp-dns healthcheck  sonde exec (l'image distroless n'a ni shell ni curl)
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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ovh/go-ovh/ovh"
)

const version = "0.1.0"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	listen := env("LISTEN", ":8000")

	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		c, err := net.DialTimeout("tcp", "127.0.0.1"+listen[strings.LastIndex(listen, ":"):], 3*time.Second)
		if err != nil {
			os.Exit(1)
		}
		c.Close()
		return
	}

	if err := run(listen); err != nil {
		slog.Error("arrêt", "error", err)
		os.Exit(1)
	}
}

func run(listen string) error {
	// DNS_ZONES : zones séparées par des virgules, la première est la zone par défaut ; "*" = toutes les zones
	// du compte OVH (la clé API doit alors couvrir GET /domain/zone et /domain/zone/*). DNS_ZONE accepté seul.
	zs := Zones{}
	for _, n := range strings.Split(env("DNS_ZONES", os.Getenv("DNS_ZONE")), ",") {
		switch n = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), "."); {
		case n == "*":
			zs.all = true
		case n != "" && !slices.Contains(zs.fixed, n):
			zs.fixed = append(zs.fixed, n)
		}
	}
	if len(zs.fixed) == 0 {
		return errors.New("DNS_ZONES : au moins une zone nommée (la zone par défaut) est requise")
	}
	zs.def = zs.fixed[0]
	// Clé API (application key/secret + consumer key) bornée à /domain/zone/<zone>/* pour chaque zone : cf. README.
	client, err := ovh.NewClient(env("OVH_ENDPOINT", "ovh-eu"),
		os.Getenv("OVH_APPLICATION_KEY"), os.Getenv("OVH_APPLICATION_SECRET"), os.Getenv("OVH_CONSUMER_KEY"))
	if err != nil {
		return fmt.Errorf("client OVH : %w", err)
	}
	client.Timeout = 30 * time.Second

	zs.api = client
	s := mcp.NewServer(&mcp.Implementation{Name: "mcp-dns", Version: version}, &mcp.ServerOptions{
		Instructions: "Zones DNS chez OVH : " + zs.names() + " (paramètre zone des outils). Tous droits (tous types, tous sous-domaines, apex " +
			"compris). Lister avant de modifier ; chaque écriture est appliquée (refresh) immédiatement, la " +
			"propagation prend quelques minutes (TTL).",
	})
	addTools(s, zs)

	mux := http.NewServeMux()
	// Sans session : chaque POST est autonome (pas d'état perdu au redémarrage du pod).
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, MaxRequestBodyBytes: 1 << 20}))
	srv := &http.Server{Addr: listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()

	slog.Info("mcp-dns démarré", "listen", listen, "zones", zs.names(), "version", version)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
