// Package collect assemble le Summary du dashboard à partir de Prometheus et du cache
// Kubernetes, et le garde en mémoire : quel que soit le nombre d'onglets ouverts, les
// sources ne voient qu'une collecte toutes les `interval`.
package collect

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/kube"
	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/prom"
)

type Collector struct {
	prom     *prom.Client
	kube     *kube.Cache
	interval time.Duration
	log      *slog.Logger

	summary atomic.Pointer[Summary]

	seriesMu sync.Mutex
	series   map[string]cachedSeries
}

type cachedSeries struct {
	set *SeriesSet
	at  time.Time
}

func New(p *prom.Client, k *kube.Cache, interval time.Duration, log *slog.Logger) *Collector {
	return &Collector{prom: p, kube: k, interval: interval, log: log, series: map[string]cachedSeries{}}
}

// Run collecte immédiatement puis à chaque intervalle, jusqu'à l'annulation de ctx.
func (c *Collector) Run(ctx context.Context) {
	t := time.NewTicker(c.interval)
	defer t.Stop()
	for {
		c.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Summary renvoie la dernière collecte (nil avant la première).
func (c *Collector) Summary() *Summary { return c.summary.Load() }

func (c *Collector) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, c.interval)
	defer cancel()
	start := time.Now()

	s := &Summary{GeneratedAt: start.UTC()}
	var mu sync.Mutex
	fail := func(what string, err error) {
		mu.Lock()
		defer mu.Unlock()
		s.Errors = append(s.Errors, fmt.Sprintf("%s : %v", what, err))
	}

	// Prometheus : toutes les requêtes en parallèle, chacune remplit sa section.
	pr := &promResults{}
	pr.fetch(ctx, c.prom, fail)

	// Kubernetes : lecture du cache local, pas d'appel réseau.
	c.fromKube(s, pr, fail)
	pr.apply(s)
	s.Health = health(s, pr.alerts)

	c.summary.Store(s)
	c.log.Debug("collecte", "durée", time.Since(start), "erreurs", len(s.Errors))
}

// Series renvoie les courbes d'une fenêtre autorisée, recalculées au plus toutes les 60 s.
func (c *Collector) Series(ctx context.Context, rng string) (*SeriesSet, error) {
	w, ok := windows[rng]
	if !ok {
		return nil, fmt.Errorf("fenêtre inconnue %q", rng)
	}
	c.seriesMu.Lock()
	defer c.seriesMu.Unlock()
	if cs, ok := c.series[rng]; ok && time.Since(cs.at) < time.Minute {
		return cs.set, nil
	}

	end := time.Now().Truncate(w.step)
	startT := end.Add(-w.span)
	n := int(w.span/w.step) + 1
	set := &SeriesSet{Range: rng, T: make([]int64, n), Lines: map[string][]*float64{}}
	for i := range set.T {
		set.T[i] = startT.Add(time.Duration(i) * w.step).Unix()
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for name, q := range seriesQueries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := c.prom.QueryRange(ctx, q, startT, end, w.step)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", name, err)
				}
				return
			}
			set.Lines[name] = align(set.T, res)
		}()
	}
	wg.Wait()
	if firstErr != nil && len(set.Lines) == 0 {
		return nil, firstErr
	}
	c.series[rng] = cachedSeries{set: set, at: time.Now()}
	return set, nil
}

// align place les points de la (seule) série sur la grille T ; les trous restent nil.
func align(grid []int64, res []prom.Series) []*float64 {
	out := make([]*float64, len(grid))
	if len(res) == 0 {
		return out
	}
	idx := make(map[int64]int, len(grid))
	for i, t := range grid {
		idx[t] = i
	}
	s := res[0]
	for i, t := range s.T {
		if j, ok := idx[t]; ok {
			v := s.V[i]
			out[j] = &v
		}
	}
	return out
}
