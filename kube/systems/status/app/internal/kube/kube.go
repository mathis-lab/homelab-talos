// Package kube tient un cache local (informers client-go) des objets Kubernetes
// affichés par le dashboard. Les informers font un LIST au démarrage puis un WATCH :
// l'API server n'est pas sollicitée à chaque rafraîchissement de la page.
package kube

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	appslisters "k8s.io/client-go/listers/apps/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
)

type Cache struct {
	Nodes        corelisters.NodeLister
	Pods         corelisters.PodLister
	Events       corelisters.EventLister
	Deployments  appslisters.DeploymentLister
	StatefulSets appslisters.StatefulSetLister
	DaemonSets   appslisters.DaemonSetLister

	synced []cache.InformerSynced
}

// Config : in-cluster (ServiceAccount du pod) ou, en dev, le kubeconfig donné.
func Config(kubeconfig string) (*rest.Config, error) {
	if kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	return rest.InClusterConfig()
}

// Start lance les informers ; ils tournent jusqu'à l'annulation de ctx.
func Start(ctx context.Context, cfg *rest.Config) (*Cache, error) {
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	// Resync 0 : on ne reçoit que les vrais changements (pas de rejeu périodique).
	f := informers.NewSharedInformerFactoryWithOptions(cs, 0, informers.WithTransform(stripManagedFields))
	// Events : seuls les Warning intéressent la page, filtrés côté API server.
	ef := informers.NewSharedInformerFactoryWithOptions(cs, 0,
		informers.WithTransform(stripManagedFields),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.FieldSelector = fields.OneTermEqualSelector("type", corev1.EventTypeWarning).String()
		}))

	c := &Cache{}
	nodes := f.Core().V1().Nodes()
	pods := f.Core().V1().Pods()
	deps := f.Apps().V1().Deployments()
	sts := f.Apps().V1().StatefulSets()
	ds := f.Apps().V1().DaemonSets()
	evs := ef.Core().V1().Events()

	c.Nodes, c.Pods, c.Events = nodes.Lister(), pods.Lister(), evs.Lister()
	c.Deployments, c.StatefulSets, c.DaemonSets = deps.Lister(), sts.Lister(), ds.Lister()
	for _, inf := range []cache.SharedIndexInformer{
		nodes.Informer(), pods.Informer(), deps.Informer(), sts.Informer(), ds.Informer(), evs.Informer(),
	} {
		c.synced = append(c.synced, inf.HasSynced)
	}

	f.Start(ctx.Done())
	ef.Start(ctx.Done())
	return c, nil
}

// WaitSynced bloque jusqu'au premier LIST complet de tous les informers.
func (c *Cache) WaitSynced(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if !cache.WaitForCacheSync(ctx.Done(), c.synced...) {
		return fmt.Errorf("cache Kubernetes non synchronisé après %s (RBAC ? CNP vers l'API server ?)", timeout)
	}
	return nil
}

func (c *Cache) Synced() bool {
	for _, s := range c.synced {
		if !s() {
			return false
		}
	}
	return true
}

// Helpers de lecture : tout le cluster, sans filtre de labels.
func (c *Cache) AllNodes() ([]*corev1.Node, error)   { return c.Nodes.List(labels.Everything()) }
func (c *Cache) AllPods() ([]*corev1.Pod, error)     { return c.Pods.List(labels.Everything()) }
func (c *Cache) AllEvents() ([]*corev1.Event, error) { return c.Events.List(labels.Everything()) }
func (c *Cache) AllDeployments() ([]*appsv1.Deployment, error) {
	return c.Deployments.List(labels.Everything())
}
func (c *Cache) AllStatefulSets() ([]*appsv1.StatefulSet, error) {
	return c.StatefulSets.List(labels.Everything())
}
func (c *Cache) AllDaemonSets() ([]*appsv1.DaemonSet, error) {
	return c.DaemonSets.List(labels.Everything())
}

// managedFields = l'historique server-side apply de chaque objet : inutile ici et
// c'est souvent la moitié de la taille d'un objet en mémoire.
func stripManagedFields(obj any) (any, error) {
	if m, ok := obj.(metav1.Object); ok {
		m.SetManagedFields(nil)
	}
	return obj, nil
}
