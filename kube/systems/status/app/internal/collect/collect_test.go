package collect

import (
	"testing"
	"time"

	"github.com/mathis-lab/homelab-talos/kube/systems/status/app/internal/prom"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHealthLevels(t *testing.T) {
	tests := []struct {
		name   string
		s      Summary
		alerts []prom.Alert
		want   Level
	}{
		{"tout va bien", Summary{}, nil, LevelOK},
		{"Watchdog ignoré", Summary{}, []prom.Alert{
			{Labels: map[string]string{"alertname": "Watchdog", "severity": "none"}, State: "firing"},
		}, LevelOK},
		{"pending ignoré", Summary{}, []prom.Alert{
			{Labels: map[string]string{"alertname": "X", "severity": "critical"}, State: "pending"},
		}, LevelOK},
		{"alerte warning", Summary{}, []prom.Alert{
			{Labels: map[string]string{"alertname": "X", "severity": "warning"}, State: "firing"},
		}, LevelWarn},
		{"alerte critique", Summary{}, []prom.Alert{
			{Labels: map[string]string{"alertname": "X", "severity": "warning"}, State: "firing"},
			{Labels: map[string]string{"alertname": "Y", "severity": "critical"}, State: "firing"},
		}, LevelCrit},
		{"node NotReady", Summary{Nodes: []Node{{Name: "n1", Ready: false}}}, nil, LevelCrit},
		{"volume dégradé", Summary{Storage: Storage{Volumes: []Volume{{State: "degraded"}}}}, nil, LevelWarn},
		{"volume détaché OK", Summary{Storage: Storage{Volumes: []Volume{{State: "unknown"}}}}, nil, LevelOK},
		{"disque 90 %", Summary{Storage: Storage{Disks: []Disk{{Used: 90, Capacity: 100}}}}, nil, LevelWarn},
		{"cert J-3", Summary{Certs: []Cert{{Name: "c", ExpiresAt: time.Now().Add(72 * time.Hour)}}}, nil, LevelCrit},
		{"workload pas prêt", Summary{Workloads: []Workload{{Ready: 0, Desired: 1}}}, nil, LevelWarn},
		{"workload à 0 OK", Summary{Workloads: []Workload{{Ready: 0, Desired: 0}}}, nil, LevelOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := health(&tt.s, tt.alerts).Level; got != tt.want {
				t.Errorf("niveau = %s, attendu %s", got, tt.want)
			}
		})
	}
}

func TestAlign(t *testing.T) {
	grid := []int64{0, 30, 60, 90}
	got := align(grid, []prom.Series{{T: []int64{30, 90}, V: []float64{1, 2}}})
	if got[0] != nil || got[2] != nil || *got[1] != 1 || *got[3] != 2 {
		t.Errorf("align = %v", got)
	}
	if out := align(grid, nil); len(out) != 4 || out[0] != nil {
		t.Errorf("align sans série = %v", out)
	}
}

func TestPodProblems(t *testing.T) {
	now := time.Now()
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "p", CreationTimestamp: metav1.NewTime(now.Add(-time.Hour))},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "a", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
				{Name: "b", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}},
				{Name: "c", LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					Reason: "OOMKilled", FinishedAt: metav1.NewTime(now.Add(-time.Hour))}}},
				{Name: "d", LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					Reason: "OOMKilled", FinishedAt: metav1.NewTime(now.Add(-48 * time.Hour))}}},
			},
		},
	}
	got := podProblems(p, now)
	if len(got) != 2 || got[0].Reason != "CrashLoopBackOff" || got[1].Reason != "OOMKilled" || got[1].Container != "c" {
		t.Errorf("podProblems = %+v", got)
	}
}
