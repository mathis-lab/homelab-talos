package collect

import "time"

// Liste blanche des requêtes PromQL. Le navigateur n'envoie jamais de PromQL : il ne
// reçoit que le résultat de ces requêtes, calculées côté serveur.
//
// node-exporter étiquette ses séries par `instance` (IP:9100) : la jointure sur
// node_uname_info ajoute `nodename`, le nom du node Kubernetes.
const (
	qNodeCPU = `(1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))
  * on (instance) group_left (nodename) node_uname_info`
	qNodeMem = `(1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes)
  * on (instance) group_left (nodename) node_uname_info`
	qNodeLoad = `node_load1 * on (instance) group_left (nodename) node_uname_info`
	qNodeBoot = `node_boot_time_seconds * on (instance) group_left (nodename) node_uname_info`

	// Utilisation cluster : cœurs CPU occupés et octets de RAM occupés.
	qCPUUsed = `sum(rate(node_cpu_seconds_total{mode!~"idle|iowait|steal"}[5m]))`
	qMemUsed = `sum(node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes)`

	qRestarts = `topk(5, sum by (namespace, pod) (increase(kube_pod_container_status_restarts_total[1h])) > 0.5)`

	// Longhorn : une série par état, valeur 1 pour l'état courant du volume.
	qVolumes  = `longhorn_volume_robustness == 1`
	qDiskUsed = `longhorn_node_storage_usage_bytes`
	qDiskCap  = `longhorn_node_storage_capacity_bytes`
	qPVCUsed  = `kubelet_volume_stats_used_bytes`
	qPVCCap   = `kubelet_volume_stats_capacity_bytes`

	// Interfaces physiques du node uniquement (pas lo, lxc*, cilium_*).
	qNetRx    = `sum(rate(node_network_receive_bytes_total{device=~"en.*|eth.*|wl.*"}[5m]))`
	qNetTx    = `sum(rate(node_network_transmit_bytes_total{device=~"en.*|eth.*|wl.*"}[5m]))`
	qDrops    = `sum(rate(cilium_drop_count_total[5m]))`
	qDropsTop = `topk(3, sum by (reason) (rate(cilium_drop_count_total[5m])) > 0)`

	qCerts = `certmanager_certificate_expiration_timestamp_seconds`
)

// Courbes des sparklines (cluster entier).
var seriesQueries = map[string]string{
	"cpu": `1 - avg(rate(node_cpu_seconds_total{mode="idle"}[5m]))`,
	"mem": `1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes)`,
	"rx":  qNetRx,
	"tx":  qNetTx,
}

type window struct {
	span, step time.Duration
}

// Fenêtres autorisées pour /api/series?range=…
var windows = map[string]window{
	"1h":  {time.Hour, 30 * time.Second},
	"24h": {24 * time.Hour, 10 * time.Minute},
}

// Alertes ignorées pour le bandeau de santé : présentes en permanence par conception.
var ignoredAlerts = map[string]bool{
	"Watchdog":      true,
	"InfoInhibitor": true,
}
