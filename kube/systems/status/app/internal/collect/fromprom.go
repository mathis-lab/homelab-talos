package collect

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/prom"
)

// promResults : résultats bruts de Prometheus d'une collecte, avant fusion dans le Summary.
type promResults struct {
	nodeCPU, nodeMem, nodeLoad, nodeBoot map[string]float64 // par nom de node

	cpuUsed, memUsed    *float64
	netRx, netTx, drops *float64
	dropsTop            []DropReason
	restarts            []PodRestarts
	volumes             []Volume
	disks               []Disk
	pvcs                []PVCUsage
	certs               []Cert
	alerts              []prom.Alert
	alertsErr           bool
}

func (r *promResults) fetch(ctx context.Context, p *prom.Client, fail func(string, error)) {
	var wg sync.WaitGroup
	run := func(what string, f func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(); err != nil {
				fail("Prometheus "+what, err)
			}
		}()
	}
	// Chaque goroutine n'écrit que son propre champ : pas de verrou nécessaire.
	byNode := func(dst *map[string]float64, q string) func() error {
		return func() error {
			res, err := p.Query(ctx, q)
			if err != nil {
				return err
			}
			m := map[string]float64{}
			for _, s := range res {
				m[s.Labels["nodename"]] = s.Value
			}
			*dst = m
			return nil
		}
	}
	scalar := func(dst **float64, q string) func() error {
		return func() error {
			res, err := p.Query(ctx, q)
			if err != nil {
				return err
			}
			if len(res) > 0 && !math.IsNaN(res[0].Value) {
				v := res[0].Value
				*dst = &v
			}
			return nil
		}
	}

	run("CPU des nodes", byNode(&r.nodeCPU, qNodeCPU))
	run("RAM des nodes", byNode(&r.nodeMem, qNodeMem))
	run("load des nodes", byNode(&r.nodeLoad, qNodeLoad))
	run("boot des nodes", byNode(&r.nodeBoot, qNodeBoot))
	run("CPU utilisé", scalar(&r.cpuUsed, qCPUUsed))
	run("RAM utilisée", scalar(&r.memUsed, qMemUsed))
	run("réseau rx", scalar(&r.netRx, qNetRx))
	run("réseau tx", scalar(&r.netTx, qNetTx))
	run("drops Cilium", scalar(&r.drops, qDrops))

	run("drops Cilium par raison", func() error {
		res, err := p.Query(ctx, qDropsTop)
		if err != nil {
			return err
		}
		for _, s := range res {
			r.dropsTop = append(r.dropsTop, DropReason{Reason: s.Labels["reason"], Pps: s.Value})
		}
		sort.Slice(r.dropsTop, func(i, j int) bool { return r.dropsTop[i].Pps > r.dropsTop[j].Pps })
		return nil
	})
	run("restarts", func() error {
		res, err := p.Query(ctx, qRestarts)
		if err != nil {
			return err
		}
		for _, s := range res {
			r.restarts = append(r.restarts, PodRestarts{
				Namespace: s.Labels["namespace"], Pod: s.Labels["pod"], Restarts: math.Round(s.Value),
			})
		}
		sort.Slice(r.restarts, func(i, j int) bool { return r.restarts[i].Restarts > r.restarts[j].Restarts })
		return nil
	})
	run("volumes Longhorn", func() error {
		res, err := p.Query(ctx, qVolumes)
		if err != nil {
			return err
		}
		for _, s := range res {
			r.volumes = append(r.volumes, Volume{
				Namespace: s.Labels["pvc_namespace"], PVC: s.Labels["pvc"], State: s.Labels["state"],
			})
		}
		sort.Slice(r.volumes, func(i, j int) bool {
			if a, b := volumeRank(r.volumes[i].State), volumeRank(r.volumes[j].State); a != b {
				return a > b
			}
			return r.volumes[i].Namespace+"/"+r.volumes[i].PVC < r.volumes[j].Namespace+"/"+r.volumes[j].PVC
		})
		return nil
	})
	run("disques Longhorn", func() error {
		used, err := p.Query(ctx, qDiskUsed)
		if err != nil {
			return err
		}
		capa, err := p.Query(ctx, qDiskCap)
		if err != nil {
			return err
		}
		caps := map[string]float64{}
		for _, s := range capa {
			caps[s.Labels["node"]] = s.Value
		}
		for _, s := range used {
			n := s.Labels["node"]
			r.disks = append(r.disks, Disk{Node: n, Used: s.Value, Capacity: caps[n]})
		}
		sort.Slice(r.disks, func(i, j int) bool { return r.disks[i].Node < r.disks[j].Node })
		return nil
	})
	run("PVC", func() error {
		used, err := p.Query(ctx, qPVCUsed)
		if err != nil {
			return err
		}
		capa, err := p.Query(ctx, qPVCCap)
		if err != nil {
			return err
		}
		key := func(l map[string]string) string { return l["namespace"] + "/" + l["persistentvolumeclaim"] }
		caps := map[string]float64{}
		for _, s := range capa {
			caps[key(s.Labels)] = s.Value
		}
		for _, s := range used {
			c := caps[key(s.Labels)]
			if c <= 0 {
				continue
			}
			r.pvcs = append(r.pvcs, PVCUsage{
				Namespace: s.Labels["namespace"], PVC: s.Labels["persistentvolumeclaim"], Used: s.Value, Capacity: c,
			})
		}
		// Les plus pleins d'abord, en proportion.
		sort.Slice(r.pvcs, func(i, j int) bool {
			return r.pvcs[i].Used/r.pvcs[i].Capacity > r.pvcs[j].Used/r.pvcs[j].Capacity
		})
		if len(r.pvcs) > 6 {
			r.pvcs = r.pvcs[:6]
		}
		return nil
	})
	run("certificats", func() error {
		res, err := p.Query(ctx, qCerts)
		if err != nil {
			return err
		}
		for _, s := range res {
			r.certs = append(r.certs, Cert{
				Name: s.Labels["name"], Namespace: s.Labels["exported_namespace"], Issuer: s.Labels["issuer_name"],
				ExpiresAt: time.Unix(int64(s.Value), 0).UTC(),
			})
		}
		sort.Slice(r.certs, func(i, j int) bool { return r.certs[i].ExpiresAt.Before(r.certs[j].ExpiresAt) })
		return nil
	})
	run("alertes", func() error {
		a, err := p.Alerts(ctx)
		if err != nil {
			r.alertsErr = true
			return err
		}
		r.alerts = a
		return nil
	})
	wg.Wait()
}

// apply recopie dans le Summary ce qui ne dépend pas de Kubernetes.
func (r *promResults) apply(s *Summary) {
	s.Pods.Restarts = r.restarts
	s.Storage = Storage{Volumes: r.volumes, Disks: r.disks, PVCs: r.pvcs}
	s.Network = Network{RxBps: r.netRx, TxBps: r.netTx, DropsPps: r.drops, Drops: r.dropsTop}
	s.Certs = r.certs
	s.Capacity.CPU.Used = r.cpuUsed
	s.Capacity.Mem.Used = r.memUsed
}

func volumeRank(state string) int {
	switch strings.ToLower(state) {
	case "faulted":
		return 3
	case "degraded":
		return 2
	case "unknown":
		return 1
	}
	return 0
}

func ptr[T any](v T) *T { return &v }
