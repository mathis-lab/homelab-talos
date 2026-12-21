package collect

import (
	"fmt"
	"sort"
	"time"

	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/prom"
)

// Seuils du bandeau de santé.
const (
	certWarn = 21 * 24 * time.Hour // cert-manager renouvelle à J-30 : à J-21, le renouvellement a échoué
	certCrit = 7 * 24 * time.Hour
	diskWarn = 0.85
	diskCrit = 0.95
)

// health calcule le niveau global : le pire de ce qui suit, avec la raison de chaque
// dégradation. Les alertes Prometheus sont la source principale ; le reste couvre ce
// qu'aucune règle n'alerte (ou une alerte en pending depuis peu).
func health(s *Summary, alerts []prom.Alert) Health {
	h := Health{Level: LevelOK, Alerts: []Alert{}, Reasons: []string{}}
	raise := func(l Level, reason string) {
		if rank(l) > rank(h.Level) {
			h.Level = l
		}
		h.Reasons = append(h.Reasons, reason)
	}

	for _, a := range alerts {
		name := a.Labels["alertname"]
		if a.State != "firing" || ignoredAlerts[name] {
			continue
		}
		h.Alerts = append(h.Alerts, Alert{
			Name:      name,
			Severity:  a.Labels["severity"],
			Namespace: a.Labels["namespace"],
			Summary:   firstNonEmpty(a.Annotations["summary"], a.Annotations["description"], a.Annotations["message"]),
			Since:     a.ActiveAt.UTC(),
		})
	}
	sort.Slice(h.Alerts, func(i, j int) bool {
		a, b := h.Alerts[i], h.Alerts[j]
		if ra, rb := severityRank(a.Severity), severityRank(b.Severity); ra != rb {
			return ra > rb
		}
		return a.Since.After(b.Since)
	})
	var crit, warn int
	for _, a := range h.Alerts {
		switch a.Severity {
		case "critical":
			crit++
		case "warning":
			warn++
		}
	}
	if crit > 0 {
		raise(LevelCrit, fmt.Sprintf("%d alerte(s) critique(s)", crit))
	}
	if warn > 0 {
		raise(LevelWarn, fmt.Sprintf("%d alerte(s) warning", warn))
	}

	for _, n := range s.Nodes {
		if !n.Ready {
			raise(LevelCrit, "node "+n.Name+" NotReady")
		}
	}
	for _, v := range s.Storage.Volumes {
		switch v.State {
		case "faulted":
			raise(LevelCrit, "volume "+v.Namespace+"/"+v.PVC+" faulted")
		case "degraded":
			raise(LevelWarn, "volume "+v.Namespace+"/"+v.PVC+" dégradé")
		}
	}
	for _, d := range s.Storage.Disks {
		if d.Capacity <= 0 {
			continue
		}
		switch r := d.Used / d.Capacity; {
		case r >= diskCrit:
			raise(LevelCrit, fmt.Sprintf("disque Longhorn %s plein à %.0f %%", d.Node, r*100))
		case r >= diskWarn:
			raise(LevelWarn, fmt.Sprintf("disque Longhorn %s plein à %.0f %%", d.Node, r*100))
		}
	}
	if n := len(s.Pods.Problems); n > 0 {
		raise(LevelWarn, fmt.Sprintf("%d conteneur(s) en difficulté", n))
	}
	notReady := 0
	for _, w := range s.Workloads {
		if w.Ready < w.Desired {
			notReady++
		}
	}
	if notReady > 0 {
		raise(LevelWarn, fmt.Sprintf("%d workload(s) pas prêt(s)", notReady))
	}
	for _, c := range s.Certs {
		left := time.Until(c.ExpiresAt)
		switch {
		case left < certCrit:
			raise(LevelCrit, fmt.Sprintf("certificat %s expire dans %.0f j", c.Name, left.Hours()/24))
		case left < certWarn:
			raise(LevelWarn, fmt.Sprintf("certificat %s expire dans %.0f j", c.Name, left.Hours()/24))
		}
	}
	if len(s.Errors) > 0 {
		raise(LevelWarn, "données partielles (source injoignable)")
	}
	return h
}

func rank(l Level) int {
	switch l {
	case LevelCrit:
		return 2
	case LevelWarn:
		return 1
	}
	return 0
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 2
	case "warning":
		return 1
	}
	return 0
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
