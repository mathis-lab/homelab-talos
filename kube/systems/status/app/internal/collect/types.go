package collect

import "time"

// Summary = tout ce qu'affiche la page, servi en un seul JSON par /api/summary.
// Chaque section est indépendante : si une source tombe (Prometheus, API), les autres
// restent affichées et l'erreur est listée dans Errors.
type Summary struct {
	GeneratedAt time.Time  `json:"generatedAt"`
	Health      Health     `json:"health"`
	Nodes       []Node     `json:"nodes"`
	Capacity    Capacity   `json:"capacity"`
	Pods        Pods       `json:"pods"`
	Workloads   []Workload `json:"workloads"`
	Storage     Storage    `json:"storage"`
	Network     Network    `json:"network"`
	Certs       []Cert     `json:"certs"`
	Events      []Event    `json:"events"`
	Errors      []string   `json:"errors"`
}

// Level : ok < warn < crit.
type Level string

const (
	LevelOK   Level = "ok"
	LevelWarn Level = "warn"
	LevelCrit Level = "crit"
)

type Health struct {
	Level   Level    `json:"level"`
	Reasons []string `json:"reasons"`
	Alerts  []Alert  `json:"alerts"`
}

type Alert struct {
	Name      string    `json:"name"`
	Severity  string    `json:"severity"`
	Namespace string    `json:"namespace,omitempty"`
	Summary   string    `json:"summary,omitempty"`
	Since     time.Time `json:"since"`
}

type Node struct {
	Name       string   `json:"name"`
	Ready      bool     `json:"ready"`
	Roles      []string `json:"roles"`
	InternalIP string   `json:"internalIP"`
	OS         string   `json:"os"`
	Kubelet    string   `json:"kubelet"`
	Kernel     string   `json:"kernel"`
	Runtime    string   `json:"runtime"`
	CPUCores   float64  `json:"cpuCores"`
	MemBytes   float64  `json:"memBytes"`
	// Valeurs Prometheus : nil si indisponibles.
	CPUPct  *float64   `json:"cpuPct"`
	MemPct  *float64   `json:"memPct"`
	Load1   *float64   `json:"load1"`
	BootAt  *time.Time `json:"bootAt"`
	Pods    int        `json:"pods"`
	PodsMax int64      `json:"podsMax"`
}

// Capacity : utilisé (Prometheus) vs réservé (requests des pods) vs allouable (nodes).
type Capacity struct {
	CPU Resource `json:"cpu"`
	Mem Resource `json:"mem"`
}

type Resource struct {
	Used        *float64 `json:"used"`
	Requests    float64  `json:"requests"`
	Limits      float64  `json:"limits"`
	Allocatable float64  `json:"allocatable"`
}

type Pods struct {
	Total     int           `json:"total"`
	Running   int           `json:"running"`
	Pending   int           `json:"pending"`
	Failed    int           `json:"failed"`
	Succeeded int           `json:"succeeded"`
	Problems  []PodProblem  `json:"problems"`
	Restarts  []PodRestarts `json:"restarts"`
}

// PodProblem : conteneur bloqué (CrashLoopBackOff, ImagePullBackOff…) ou OOMKilled récent.
type PodProblem struct {
	Namespace string     `json:"namespace"`
	Pod       string     `json:"pod"`
	Container string     `json:"container"`
	Reason    string     `json:"reason"`
	At        *time.Time `json:"at,omitempty"`
}

type PodRestarts struct {
	Namespace string  `json:"namespace"`
	Pod       string  `json:"pod"`
	Restarts  float64 `json:"restarts"`
}

type Workload struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Ready     int32  `json:"ready"`
	Desired   int32  `json:"desired"`
}

type Storage struct {
	Volumes []Volume   `json:"volumes"`
	Disks   []Disk     `json:"disks"`
	PVCs    []PVCUsage `json:"pvcs"`
}

// Volume Longhorn. State : healthy | degraded | faulted | unknown (unknown = volume
// détaché, ex. réplica MongoDB à l'arrêt).
type Volume struct {
	Namespace string `json:"namespace"`
	PVC       string `json:"pvc"`
	State     string `json:"state"`
}

type Disk struct {
	Node     string  `json:"node"`
	Used     float64 `json:"used"`
	Capacity float64 `json:"capacity"`
}

type PVCUsage struct {
	Namespace string  `json:"namespace"`
	PVC       string  `json:"pvc"`
	Used      float64 `json:"used"`
	Capacity  float64 `json:"capacity"`
}

type Network struct {
	RxBps    *float64     `json:"rxBps"`
	TxBps    *float64     `json:"txBps"`
	DropsPps *float64     `json:"dropsPps"`
	Drops    []DropReason `json:"drops"`
}

type DropReason struct {
	Reason string  `json:"reason"`
	Pps    float64 `json:"pps"`
}

type Cert struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Issuer    string    `json:"issuer"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Event struct {
	At        time.Time `json:"at"`
	Namespace string    `json:"namespace"`
	Object    string    `json:"object"`
	Reason    string    `json:"reason"`
	Message   string    `json:"message"`
	Count     int32     `json:"count"`
}

// SeriesSet : courbes des sparklines, une fenêtre (1h ou 24h).
type SeriesSet struct {
	Range string                `json:"range"`
	T     []int64               `json:"t"`
	Lines map[string][]*float64 `json:"lines"` // nom → valeurs alignées sur T (null = trou)
}
