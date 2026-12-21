# CloudNativePG — opérateur PostgreSQL

Opérateur **PostgreSQL** du cluster : on décrit une base dans une ressource `Cluster`
(versionnée dans le dossier de l'app), l'opérateur crée les pods, les PVC Longhorn,
les Services `-rw` / `-ro` / `-r`, les Secrets d'accès, gère le failover et les
montées de version mineures de Postgres.

- [`namespace.yaml`](./namespace.yaml) : ns `cnpg-system`, PSA `restricted`.
- [`cloudnative-pg-values.yaml`](./cloudnative-pg-values.yaml) : values Helm de
  l'opérateur (priorité `cluster-infra`, PodMonitor, dashboard Grafana).
- **Aucune base ici** : chaque `Cluster` vit dans le ns de son app, versionné avec
  l'app (premier usage : `kube/systems/postgres/cluster.yaml` du repo
  [`mathis-lab/legidata-opendata`](https://github.com/mathis-lab/legidata-opendata)).

## Pourquoi CloudNativePG

- **Officiel / maintenu** : projet CNCF, chart `cloudnative-pg/charts` maintenu par
  l'équipe de l'opérateur (même logique que l'opérateur MongoDB plutôt que Bitnami,
  cf. `lesson.md` #1).
- **Pas de StatefulSet** : l'opérateur gère directement pods et PVC → failover,
  switchover et rolling update pilotés par lui, prêt pour 3 nodes (`instances: 3`).
- Monitoring natif (exporter intégré à chaque instance), sauvegardes via le plugin
  Barman Cloud quand on aura un object store.

> ℹ️ **Mono-node aujourd'hui** : les bases démarreront à `instances: 1`. Passer à
> `instances: 3` (+ anti-affinité) une fois multi-node.

## Prérequis

- **priorityclasses** appliquées (`cluster-infra` référencée par les values) — cf.
  [`../priorityclasses`](../priorityclasses/README.md).
- **kube-prometheus-stack** installé (CRD `PodMonitor`, sidecar dashboards Grafana) —
  cf. [`../monitoring`](../monitoring/README.md). Sans lui : passer
  `monitoring.podMonitorEnabled: false` dans les values.
- **Longhorn** (StorageClass `longhorn`) pour les PVC des futures bases.
- **Helm** (repo `cnpg`).

## Déployer

> À lancer depuis la **racine du repo**.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl config current-context   # vérifier la cible

# 1. Namespace (labels PSA) AVANT le chart
kubectl apply -f kube/cloudnative-pg/namespace.yaml

# 2. Opérateur + CRD. Version épinglée : le chart ne supporte que le dernier
#    patch de chaque opérateur (0.29.0 = opérateur 1.30.0, qui ajoute K8s 1.36).
helm repo add cnpg https://cloudnative-pg.github.io/charts
helm repo update
helm upgrade --install cnpg cnpg/cloudnative-pg --version 0.29.0 \
  -n cnpg-system -f kube/cloudnative-pg/cloudnative-pg-values.yaml
kubectl -n cnpg-system rollout status deploy/cnpg-cloudnative-pg
```

Aucun redémarrage ni impact sur l'existant : l'install ajoute des CRD `*.cnpg.io`, un
Deployment, deux webhooks (qui ne portent **que** sur les ressources `cnpg.io`) et un
PodMonitor.

> Webhooks en `failurePolicy: Fail` (défaut du chart) : si l'opérateur est
> arrêté, on ne peut plus **créer ni modifier** de `Cluster` — les bases déjà
> lancées continuent de tourner. Rien à voir avec le deadlock Longhorn de
> `lesson.md` #31 (ces webhooks ne touchent ni nodes ni pods).

## Vérifier

```bash
kubectl -n cnpg-system get pods,deploy                       # 1/1 Running
kubectl get crd | grep cnpg.io                               # clusters, databases, poolers, scheduledbackups…
kubectl get mutatingwebhookconfigurations,validatingwebhookconfigurations | grep cnpg
kubectl -n cnpg-system get podmonitor                        # scrapé par kps
kubectl -n cnpg-system logs deploy/cnpg-cloudnative-pg | tail
```

Dans Grafana : dashboard **CloudNativePG** (vide tant qu'aucune base n'existe).

## Créer une base (modèle pour les apps)

Une ressource `Cluster` dans le ns de l'app, par exemple :

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: <app>-pg
  namespace: <app>
spec:
  instances: 1                      # → 3 une fois multi-node
  imageName: ghcr.io/cloudnative-pg/postgresql:18.4   # épingler le tag
  priorityClassName: systems-important
  storage:
    storageClass: longhorn
    size: 20Gi
  bootstrap:
    initdb:
      database: <app>
      owner: <app>                  # Secret <app>-pg-app généré (user, password, uri)
```

Services créés : `<app>-pg-rw` (primaire), `-ro` (réplicas), `-r` (toutes instances).
Métriques des instances : un `PodMonitor` dans le dossier de l'app (sélecteur
`cnpg.io/cluster: <app>-pg`, port `metrics`). CiliumNetworkPolicy de l'app : autoriser
l'opérateur (`cnpg-system`) vers les instances (ports 5432 et 8000).

## Upgrade

Un bump = un changement dédié : lire les notes de version de l'opérateur (une
mineure à la fois), mettre à jour `--version` ici et la table de `kube/README.md`.
L'opérateur fait ensuite un rolling update des instances (redémarrage court des pods
Postgres, switchover si `instances > 1`).

```bash
helm search repo cnpg/cloudnative-pg --versions | head    # versions disponibles
```

## Désinstaller

> ⚠️ Supprimer les CRD **supprime toutes les bases** (`Cluster`) du cluster. Supprimer
> d'abord les `Cluster` des apps (et leurs PVC si on ne garde rien).

```bash
kubectl get clusters.postgresql.cnpg.io -A        # doit être vide
helm -n cnpg-system uninstall cnpg
kubectl get crd -o name | grep cnpg.io | xargs kubectl delete
kubectl delete -f kube/cloudnative-pg/namespace.yaml
```
