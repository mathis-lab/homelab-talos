# Opérateur ClickHouse

Opérateur **officiel** de ClickHouse Inc.
([`ClickHouse/clickhouse-operator`](https://github.com/ClickHouse/clickhouse-operator)), chart OCI
`oci://ghcr.io/clickhouse/clickhouse-operator-helm` (`--version 0.0.8`), namespace
`clickhouse-operator`. On décrit un ClickHouse dans des ressources `ClickHouseCluster` +
`KeeperCluster` (versionnées avec l'app) ; l'opérateur crée les StatefulSets, PVC, Services et
la configuration.

- [`namespace.yaml`](./namespace.yaml) : ns `clickhouse-operator`, PSA `restricted`.
- [`values.yaml`](./values.yaml) : priorité `cluster-infra`, pas de NetworkPolicy gérée par
  l'opérateur (l'isolation passe par les CNP de chaque app).
- **Aucun ClickHouse ici** : premier usage, celui de [Langfuse](../langfuse/README.md), dont le
  chart rend les deux ressources.

## Pourquoi cet opérateur

- Le chart Langfuse 2.x **exige** ses CRD (il n'embarque plus le sous-chart Bitnami, déprécié,
  `lesson.md` #1).
- Officiel et maintenu par ClickHouse Inc. (l'opérateur Altinity reste une alternative, mais le
  chart Langfuse vise celui-ci).
- API encore en `v1alpha1` (chart 0.0.x) : un bump peut casser le schéma des CR. Lire les notes
  de version avant chaque montée.

## Prérequis

- **cert-manager** ([`../cert-manager`](../cert-manager/README.md)) : le chart crée un `Issuer`
  self-signed et deux `Certificate` (webhooks, métriques).
- **priorityclasses** (`cluster-infra`).
- **Helm** avec support OCI (≥ 3.8 ; Langfuse demande de toute façon ≥ 3.17).

## Déployer

> À lancer depuis la **racine du repo**.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl config current-context   # vérifier la cible

# 1. Namespace (labels PSA) AVANT le chart
kubectl apply -f kube/clickhouse-operator/namespace.yaml

# 2. Opérateur + CRD (chart OCI : pas de `helm repo add`)
helm upgrade --install clickhouse-operator oci://ghcr.io/clickhouse/clickhouse-operator-helm \
  --version 0.0.8 -n clickhouse-operator -f kube/clickhouse-operator/values.yaml
kubectl -n clickhouse-operator rollout status deploy/clickhouse-operator-controller-manager
kubectl wait --for=condition=Established \
  crd/clickhouseclusters.clickhouse.com crd/keeperclusters.clickhouse.com
```

Aucun impact sur l'existant : deux CRD `*.clickhouse.com`, un Deployment, un `Issuer` et deux
`Certificate` dans le ns, deux webhooks qui ne portent **que** sur les ressources
`clickhouse.com` et en `failurePolicy: Ignore` (opérateur arrêté = création de CR sans
validation, rien de bloqué).

## Vérifier

```bash
kubectl -n clickhouse-operator get pods,deploy,certificate     # 1/1 Running, certs Ready
kubectl get crd | grep clickhouse.com                          # clickhouseclusters, keeperclusters
kubectl -n clickhouse-operator logs deploy/clickhouse-operator-controller-manager | tail
kubectl get clickhousecluster,keepercluster -A                 # les CR des apps, Ready
```

## Mettre à jour

Bump = changement dédié : lire les
[releases](https://github.com/ClickHouse/clickhouse-operator/releases) (API `v1alpha1`), changer
`--version` ici et dans [`../README.md`](../README.md#versions-2026-10). Les CRD sont dans le chart
(`crd.enabled`) : `helm upgrade` les met à jour.

## Désinstaller

Supprimer d'abord les ClickHouse des apps (`helm uninstall langfuse -n langfuse`), sinon leurs
pods restent sans opérateur.

```bash
helm uninstall clickhouse-operator -n clickhouse-operator
kubectl delete namespace clickhouse-operator
# CRD gardées par helm (keep) : les supprimer efface toutes les CR
kubectl delete crd clickhouseclusters.clickhouse.com keeperclusters.clickhouse.com
```
