package collect

import (
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// Raisons d'attente d'un conteneur qui signalent un pod bloqué (pas un démarrage normal).
var stuckReasons = map[string]bool{
	"CrashLoopBackOff":           true,
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"InvalidImageName":           true,
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
	"RunContainerError":          true,
}

const (
	oomWindow    = 24 * time.Hour
	maxEvents    = 12
	pendingGrace = 5 * time.Minute
)

func (c *Collector) fromKube(s *Summary, pr *promResults, fail func(string, error)) {
	now := time.Now()

	pods, err := c.kube.AllPods()
	if err != nil {
		fail("Kubernetes pods", err)
	}
	podsByNode := map[string]int{}
	for _, p := range pods {
		countPod(&s.Pods, p)
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		podsByNode[p.Spec.NodeName]++
		cpuReq, cpuLim, memReq, memLim := podResources(p)
		s.Capacity.CPU.Requests += cpuReq
		s.Capacity.CPU.Limits += cpuLim
		s.Capacity.Mem.Requests += memReq
		s.Capacity.Mem.Limits += memLim
		s.Pods.Problems = append(s.Pods.Problems, podProblems(p, now)...)
	}
	sort.Slice(s.Pods.Problems, func(i, j int) bool {
		a, b := s.Pods.Problems[i], s.Pods.Problems[j]
		return a.Namespace+"/"+a.Pod < b.Namespace+"/"+b.Pod
	})

	nodes, err := c.kube.AllNodes()
	if err != nil {
		fail("Kubernetes nodes", err)
	}
	for _, n := range nodes {
		nd := Node{
			Name:     n.Name,
			Ready:    nodeReady(n),
			Roles:    nodeRoles(n),
			OS:       n.Status.NodeInfo.OSImage,
			Kubelet:  n.Status.NodeInfo.KubeletVersion,
			Kernel:   n.Status.NodeInfo.KernelVersion,
			Runtime:  n.Status.NodeInfo.ContainerRuntimeVersion,
			CPUCores: float64(n.Status.Allocatable.Cpu().MilliValue()) / 1000,
			MemBytes: float64(n.Status.Allocatable.Memory().Value()),
			Pods:     podsByNode[n.Name],
			PodsMax:  n.Status.Allocatable.Pods().Value(),
		}
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				nd.InternalIP = a.Address
			}
		}
		if v, ok := pr.nodeCPU[n.Name]; ok {
			nd.CPUPct = ptr(v)
		}
		if v, ok := pr.nodeMem[n.Name]; ok {
			nd.MemPct = ptr(v)
		}
		if v, ok := pr.nodeLoad[n.Name]; ok {
			nd.Load1 = ptr(v)
		}
		if v, ok := pr.nodeBoot[n.Name]; ok {
			nd.BootAt = ptr(time.Unix(int64(v), 0).UTC())
		}
		s.Capacity.CPU.Allocatable += nd.CPUCores
		s.Capacity.Mem.Allocatable += nd.MemBytes
		s.Nodes = append(s.Nodes, nd)
	}
	sort.Slice(s.Nodes, func(i, j int) bool { return s.Nodes[i].Name < s.Nodes[j].Name })

	s.Workloads = c.workloads(fail)
	s.Events = c.events(fail)
}

func countPod(p *Pods, pod *corev1.Pod) {
	p.Total++
	switch pod.Status.Phase {
	case corev1.PodRunning:
		p.Running++
	case corev1.PodPending:
		p.Pending++
	case corev1.PodFailed:
		p.Failed++
	case corev1.PodSucceeded:
		p.Succeeded++
	}
}

// podResources : requests/limits du pod (conteneurs principaux + overhead). Les init
// containers sont ignorés : ils ne tournent pas en même temps que les autres.
func podResources(p *corev1.Pod) (cpuReq, cpuLim, memReq, memLim float64) {
	for _, c := range p.Spec.Containers {
		cpuReq += float64(c.Resources.Requests.Cpu().MilliValue()) / 1000
		cpuLim += float64(c.Resources.Limits.Cpu().MilliValue()) / 1000
		memReq += float64(c.Resources.Requests.Memory().Value())
		memLim += float64(c.Resources.Limits.Memory().Value())
	}
	if p.Spec.Overhead != nil {
		cpuReq += float64(p.Spec.Overhead.Cpu().MilliValue()) / 1000
		memReq += float64(p.Spec.Overhead.Memory().Value())
	}
	return
}

func podProblems(p *corev1.Pod, now time.Time) []PodProblem {
	var out []PodProblem
	add := func(container, reason string, at *time.Time) {
		out = append(out, PodProblem{Namespace: p.Namespace, Pod: p.Name, Container: container, Reason: reason, At: at})
	}
	for _, cs := range p.Status.ContainerStatuses {
		if w := cs.State.Waiting; w != nil && stuckReasons[w.Reason] {
			add(cs.Name, w.Reason, nil)
		}
		if t := cs.LastTerminationState.Terminated; t != nil && t.Reason == "OOMKilled" && now.Sub(t.FinishedAt.Time) < oomWindow {
			at := t.FinishedAt.UTC()
			add(cs.Name, "OOMKilled", &at)
		}
	}
	if p.Status.Phase == corev1.PodPending && now.Sub(p.CreationTimestamp.Time) > pendingGrace {
		for _, c := range p.Status.Conditions {
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
				add("", c.Reason, nil) // en général "Unschedulable"
			}
		}
	}
	return out
}

func nodeReady(n *corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func nodeRoles(n *corev1.Node) []string {
	var roles []string
	for k := range n.Labels {
		if r, ok := strings.CutPrefix(k, "node-role.kubernetes.io/"); ok && r != "" {
			roles = append(roles, r)
		}
	}
	sort.Strings(roles)
	return roles
}

func (c *Collector) workloads(fail func(string, error)) []Workload {
	var out []Workload
	if deps, err := c.kube.AllDeployments(); err != nil {
		fail("Kubernetes deployments", err)
	} else {
		for _, d := range deps {
			desired := int32(1)
			if d.Spec.Replicas != nil {
				desired = *d.Spec.Replicas
			}
			out = append(out, Workload{"Deployment", d.Namespace, d.Name, d.Status.ReadyReplicas, desired})
		}
	}
	if stss, err := c.kube.AllStatefulSets(); err != nil {
		fail("Kubernetes statefulsets", err)
	} else {
		for _, st := range stss {
			desired := int32(1)
			if st.Spec.Replicas != nil {
				desired = *st.Spec.Replicas
			}
			out = append(out, Workload{"StatefulSet", st.Namespace, st.Name, st.Status.ReadyReplicas, desired})
		}
	}
	if dss, err := c.kube.AllDaemonSets(); err != nil {
		fail("Kubernetes daemonsets", err)
	} else {
		for _, d := range dss {
			out = append(out, Workload{"DaemonSet", d.Namespace, d.Name, d.Status.NumberReady, d.Status.DesiredNumberScheduled})
		}
	}
	// Ceux qui ne sont pas prêts d'abord, puis par namespace / nom.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ar, br := a.Ready >= a.Desired, b.Ready >= b.Desired; ar != br {
			return !ar
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	return out
}

func (c *Collector) events(fail func(string, error)) []Event {
	evs, err := c.kube.AllEvents()
	if err != nil {
		fail("Kubernetes events", err)
		return nil
	}
	out := make([]Event, 0, len(evs))
	for _, e := range evs {
		out = append(out, Event{
			At:        eventTime(e),
			Namespace: e.Namespace,
			Object:    e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name,
			Reason:    e.Reason,
			Message:   strings.TrimSpace(e.Message),
			Count:     max(e.Count, 1),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if len(out) > maxEvents {
		out = out[:maxEvents]
	}
	return out
}

// eventTime : selon l'émetteur, l'heure est dans series, lastTimestamp, eventTime ou la création.
func eventTime(e *corev1.Event) time.Time {
	switch {
	case e.Series != nil && !e.Series.LastObservedTime.IsZero():
		return e.Series.LastObservedTime.UTC()
	case !e.LastTimestamp.IsZero():
		return e.LastTimestamp.UTC()
	case !e.EventTime.IsZero():
		return e.EventTime.UTC()
	}
	return e.CreationTimestamp.UTC()
}
