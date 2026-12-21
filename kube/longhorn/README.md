# Longhorn sur Talos

Stockage bloc distribué pour le cluster Talos.
Config pensée pour **démarrer à 1 node et passer à 3 nodes** sans rien recréer :
les volumes ciblent déjà 3 réplicas et Longhorn les reconstruit automatiquement
dès que les nodes 02 et 03 rejoignent le cluster.

Les valeurs Helm sont dans [`longhorn-values.yaml`](./longhorn-values.yaml).

---

## 1. Prérequis Talos (à faire AVANT le helm install)

Talos est immutable : impossible de faire `apt install open-iscsi`. Longhorn a
besoin de `iscsiadm`, du module `iscsi_tcp` et de `nsenter`. Il faut donc baker
deux extensions système dans l'image de l'Image Factory :

- `siderolabs/iscsi-tools`
- `siderolabs/util-linux-tools`

### Vérifier les extensions et le module iSCSI

```bash
talosctl -n 192.168.1.26 get extensions
talosctl -n 192.168.1.26 read /proc/modules | grep iscsi
```

> Le bind mount `/var/mnt/longhorn` est déjà géré dans `talos/patches/common.yaml`,
> et le disque dédié est monté dessus via `talos/patches/node-01.yaml`.

---

## 2. Installer Longhorn (Helm)

```bash
# Repo Helm
helm repo add longhorn https://charts.longhorn.io
helm repo update

# Namespace + label Pod Security (Talos applique le PodSecurity baseline,
# or Longhorn a besoin de pods privilégiés)
kubectl create namespace longhorn-system
kubectl label namespace longhorn-system \
  pod-security.kubernetes.io/enforce=privileged \
  pod-security.kubernetes.io/audit=privileged \
  pod-security.kubernetes.io/warn=privileged \
  --overwrite

# Install
helm upgrade -i longhorn longhorn/longhorn \
  --namespace longhorn-system \
  --version 1.13.0 \
  -f ./kube/longhorn/longhorn-values.yaml
```

### Suivre le déploiement

```bash
kubectl -n longhorn-system get pods -w
kubectl -n longhorn-system get pods   # tout doit être Running/Completed
```

---

## 3. Vérifier / accéder à l'UI

```bash
# StorageClass par défaut
kubectl get storageclass

# Nodes vus par Longhorn (1 aujourd'hui, 3 à terme)
kubectl -n longhorn-system get nodes.longhorn.io

# UI via port-forward -> http://localhost:8080
kubectl -n longhorn-system port-forward svc/longhorn-frontend 8080:80
```

> En mono-node, les volumes apparaissent **Degraded (1/3)** : c'est normal et
> attendu. Ils restent lisibles/écrivables.

---

## 4. Passage de 1 à 3 nodes

1. Pour **chaque nouveau node** (node-02, node-03) :
   - créer un patch `patches/node-02.yaml` (et `node-03.yaml`) sur le modèle de
     `talos/patches/node-01.yaml` : `diskSelector` (serial du disque) + partition
     montée sur `/var/mnt/longhorn`.
   - s'assurer que l'image Talos contient bien les extensions iSCSI (étape 1) —
     `talos/patches/common.yaml` étant partagé, le bind mount est déjà OK.
   - générer/appliquer la config worker et joindre le node au cluster.
2. Vérifier que Longhorn voit les nodes :

```bash
kubectl get nodes
kubectl -n longhorn-system get nodes.longhorn.io
```

3. Passer `defaultReplicaCount` / `defaultClassReplicaCount` à **3** et les
   `csi.*ReplicaCount` à 3 dans `longhorn-values.yaml`, puis `helm upgrade` :
   Longhorn reconstruit automatiquement les réplicas manquants sur les nouveaux
   nodes. Les volumes repassent de `Degraded` à `Healthy (3/3)`.
   `replicaZoneSoftAntiAffinity: true` est **déjà** en place : sans label de zone
   sur les nodes, la valeur hard bloquerait le 2e réplica (cf. `lesson.md` #21).

> Volumes déjà créés : si certains avaient été forcés à 1 réplica, ajuster le
> nombre de réplicas par volume dans l'UI (Volume -> Update Replica Count).

---

## 5. Snapshots & TRIM planifiés (RecurringJob)

`recurringjobs.yaml` déclare deux jobs dans le groupe **`default`** : Longhorn les
attache automatiquement à **tout volume sans label recurring-job** (existants et
futurs), sans câblage par volume.

| Job | Planning | Rôle |
|-----|----------|------|
| `snapshot-periodic` | toutes les 6 h, 4 conservés | points de restauration **locaux** (~24 h) — rollback rapide |
| `filesystem-trim` | dimanche 03:00 UTC | `fstrim` → rend à Longhorn les blocs morts (thin-provisioning) |

> ⚠️ **Un snapshot n'est PAS une sauvegarde** : il vit sur le même disque et ne
> survit pas à sa perte. Une vraie sauvegarde = backup target off-site (S3) + job
> `task: backup` — pas encore en place ici.
>
> **Pourquoi le TRIM** : MongoDB/WiredTiger réécrit ses fichiers en
> permanence ; ext4 libère les blocs *logiquement* sans les rendre à la couche bloc →
> l'`actualSize` des volumes gonfle bien au-delà des données réelles. Les volumes du
> homelab ne sont **pas chiffrés**, donc le trim fonctionne (sur un volume LUKS ouvert
> sans `--allow-discards`, il échoue avec « discard operation is not supported »).
> Ne **pas** combiner avec l'option de montage `discard` en continu.

```bash
kubectl apply -f kube/longhorn/recurringjobs.yaml

# Vérifier
kubectl -n longhorn-system get recurringjobs.longhorn.io
# Un volume a bien hérité du groupe default (label posé par Longhorn) :
kubectl -n longhorn-system get volumes.longhorn.io --show-labels | grep recurring-job-group
```

---

## 6. Upgrade / désinstallation

Longhorn ne supporte que les upgrades **d'une minor à la fois** (1.11 → 1.12 →
1.13), et `preUpgradeChecker.jobEnabled: false` (values) désactive le garde-fou
qui l'imposerait : **respecter l'ordre à la main**.

Notes 1.12 / 1.13 (aucune action requise chez nous, volumes V1 uniquement) :
- 1.12 : suppression des backing images **V2** ; CSI snapshotter v8.2.
- 1.13 : exige **Kubernetes ≥ 1.34** ; nouveau Deployment `longhorn-global-manager`
  (mis à 1 réplica dans les values) ; le SA CSI obtient un `get` cluster-wide sur
  les Secrets (désactivable via `csi.allowControllerSecretAccess=false`, on ne
  chiffre pas → sans impact) ; NetworkPolicies internes **actives par défaut**
  (`networkPolicies.restrictInternalTraffic: true`, indépendant de `enabled`) : elles
  coupent le scrape Prometheus de `longhorn-manager:9500`. Cilium/Talos n'est pas dans la
  liste validée → `restrictInternalTraffic: false` dans les values (cf. `lesson.md` #36).

```bash
# Pré-vol : aucun volume Faulted, tous attachés/sains (cf. talos/UPGRADE.md)
kubectl -n longhorn-system get volumes.longhorn.io \
  -o custom-columns=NAME:.metadata.name,STATE:.status.state,ROBUSTNESS:.status.robustness
helm list -n longhorn-system                 # version courante
helm repo update longhorn

# Une minor à la fois, en attendant que tout soit Running entre deux :
helm upgrade longhorn longhorn/longhorn --namespace longhorn-system \
  --version 1.12.1 -f ./kube/longhorn/longhorn-values.yaml
kubectl -n longhorn-system rollout status ds/longhorn-manager
kubectl -n longhorn-system get pods | grep -vE 'Running|Completed'

helm upgrade longhorn longhorn/longhorn --namespace longhorn-system \
  --version 1.13.0 -f ./kube/longhorn/longhorn-values.yaml
kubectl -n longhorn-system rollout status ds/longhorn-manager
kubectl -n longhorn-system get deploy longhorn-global-manager   # 1/1

# Moteur des volumes : passer chaque volume sur la nouvelle engine image
# (UI : Volume → Upgrade Engine, live upgrade si attaché). Sinon ils restent sur
# l'ancien moteur — ou poser le setting concurrentAutomaticEngineUpgradePerNodeLimit.
kubectl -n longhorn-system get engineimages.longhorn.io

# ⚠️ Le live engine upgrade NE déplace PAS les volumes attachés : ils restent servis
# par l'instance-manager de l'ANCIENNE version tant qu'ils ne sont pas détachés.
# Doit finir avec UN SEUL instance-manager par node, sur l'image de la version
# courante — sinon § 8 (fuite mémoire vécue, lesson.md #40).
kubectl -n longhorn-system get instancemanagers.longhorn.io \
  -o custom-columns=NAME:.metadata.name,IMAGE:.spec.image,STATE:.status.currentState
```

```bash
# Désinstaller (⚠️ supprime les volumes)
kubectl -n longhorn-system patch settings.longhorn.io deleting-confirmation-flag \
  --type=merge -p '{"value":"true"}'
helm uninstall longhorn -n longhorn-system
kubectl delete namespace longhorn-system
```

---

## 7. Capacité — réduire la réserve du disque existant

Longhorn réserve **30 %** de chaque disque par défaut
(`storageReservedPercentageForDefaultDisk`). Sur un disque **dédié** c'est
surdimensionné : **10 %** suffit, le plancher physique réel restant
`storageMinimalAvailablePercentage: 15`. Le réglage des values ne vaut que pour les
disques **futurs** ; pour un disque **déjà enregistré**, la réserve est stockée
**par disque** (en **octets**) dans `spec.disks.<id>.storageReserved` du node
Longhorn → à patcher (action mutante, à lancer soi-même).

```bash
# 1. Id du disque, capacité et réserve actuelle
kubectl -n longhorn-system get nodes.longhorn.io -o json \
  | python3 -c 'import sys,json
for i in json.load(sys.stdin)["items"]:
    for k,v in i["status"]["diskStatus"].items():
        print(i["metadata"]["name"], k, "max=", v["storageMaximum"],
              "reserved=", i["spec"]["disks"][k]["storageReserved"],
              "10%=", v["storageMaximum"] // 10)'

# 2. Poser la valeur "10%=" affichée (remplacer <node>, <disk-id>, <octets>)
kubectl -n longhorn-system patch nodes.longhorn.io <node> --type=merge \
  -p '{"spec":{"disks":{"<disk-id>":{"storageReserved":<octets>}}}}'
```

Effet immédiat, aucun `helm upgrade` requis. Relancer l'étape 1 pour vérifier.

---

## 8. Instance-manager obsolète après upgrade (fuite mémoire)

**Symptôme** (vécu 2026-10, `lesson.md` #40) : un pod `instance-manager-*` grimpe à
**plusieurs Go** de RAM (13 Gi, +1,2 Gi/jour, RSS — pas du cache) jusqu'à étrangler
le node. Il y a **deux** instance-managers sur le node : l'un sur l'image de la
version courante, l'autre sur celle d'une version précédente (ici `v1.11.0` après
1.11 → 1.12 → 1.13). Alertes : `LonghornStaleInstanceManager`,
`LonghornInstanceManagerMemoryHigh` (`kube/monitoring/alert-rules/infra-alert-rules.yaml`).

**Cause** : un upgrade Longhorn crée un nouvel instance-manager, mais les volumes
**restés attachés** pendant l'upgrade continuent de tourner dans l'ancien (le live
engine upgrade change le binaire de l'engine, pas le pod qui l'héberge). L'ancien
n'est supprimé par Longhorn qu'une fois **vide**. En mono-node, rien ne le vide
tout seul.

**Pas de limite mémoire comme parade** : Longhorn ne propose pas de limite pour
l'instance-manager, et un OOM kill couperait d'un coup **tous** les volumes qu'il sert.

### Diagnostiquer

```bash
# Instance-managers et leur image (1 seul attendu par node)
kubectl -n longhorn-system get instancemanagers.longhorn.io \
  -o custom-columns=NAME:.metadata.name,IMAGE:.spec.image,STATE:.status.currentState
kubectl -n longhorn-system top pod -l longhorn.io/component=instance-manager

# Volumes servis par chaque instance-manager → PVC concernés
kubectl -n longhorn-system get engines.longhorn.io \
  -o custom-columns=VOLUME:.metadata.labels.longhornvolume,IM:.status.instanceManagerName,STATE:.status.currentState
kubectl get pv -o custom-columns=PV:.metadata.name,NS:.spec.claimRef.namespace,PVC:.spec.claimRef.name
```

### Corriger : détacher / rattacher chaque volume de l'ancien instance-manager

Un volume qui se **ré-attache** démarre son engine dans l'instance-manager **courant**.
Il faut donc un vrai détachement : `scale 0` → attendre `detached` → `scale 1`.
Un simple `rollout restart` / `delete pod` ne suffit **pas** en mono-node (le nouveau
pod arrive sur le même node avant le détachement, le volume reste attaché). Downtime
de chaque appli = ~1 min. Pour chaque workload concerné :

```bash
# Modèle — <ns>, <kind> (sts|deploy), <nom>, <volume> (pvc-…) issus du diagnostic
kubectl -n <ns> scale <kind>/<nom> --replicas=0
kubectl -n longhorn-system wait volumes.longhorn.io/<volume> \
  --for=jsonpath='{.status.state}'=detached --timeout=5m
kubectl -n <ns> scale <kind>/<nom> --replicas=1
```

Cas particuliers :
- **MongoDB** (géré par l'opérateur, qui remettrait `replicas`) : mettre l'opérateur
  en pause d'abord, le relancer après —
  `kubectl -n mongodb scale deploy/mongodb-kubernetes-operator --replicas=0`, **attendre
  que son pod ait disparu** (`kubectl -n mongodb wait pod -l name=mongodb-kubernetes-operator
  --for=delete`, sinon il remet `replicas: 1` aussitôt — vécu), puis le modèle sur `sts/mongodb`, puis `… --replicas=1` sur l'opérateur. Les PVC
  `mongodb-1/2` (membres retirés, volumes détachés) ne sont pas concernés.
- Charts Helm (Grafana `deploy/kps-grafana`, `sts/loki`, `sts/tempo`) : le `scale`
  est transitoire, on revient au nombre de réplicas des values (1) → pas de dérive.

Quand le dernier volume a quitté l'ancien instance-manager, **Longhorn le supprime
seul** (rien à `delete` à la main). Vérifier : le diagnostic ne liste plus qu'un
instance-manager, sur l'image courante, et la RAM du node retombe.

> **Alternative brutale** (non recommandée) : `kubectl -n longhorn-system delete pod
> <ancien-instance-manager>` migre tout d'un coup, mais c'est un crash simultané de
> tous ses volumes (I/O errors, pods recréés par Longhorn, recovery journal MongoDB).

---

## 9. 2e disque : moitié du disque système

Le disque système (~1 To) est partagé 50/50 : EPHEMERAL (`/var`) borné à 50 % (~500 GB), le reste
(~499 GB) en user volume Talos `longhorn-system` monté sur `/var/mnt/longhorn-system`
(`talos/patches/node-01-volumes.yaml`). **Prérequis** : la bascule Talos
(`talos/README.md` § Partage du disque système) est faite et le volume est `ready`.

Longhorn ne crée de disque par défaut qu'au **premier** enregistrement du node : le 2e
disque s'ajoute par merge patch du node Longhorn, versionné dans
[`node-01-disk-system.yaml`](./node-01-disk-system.yaml). Aucun redémarrage, le disque
existant (NVMe dédié) n'est pas modifié. Sans tag de disque, Longhorn place les nouveaux
réplicas sur l'un ou l'autre disque ; les volumes **existants** restent sur le NVMe dédié.

```bash
# Prérequis : volume Talos prêt et monté
talosctl -n 192.168.1.26 get volumestatus u-longhorn-system

# Ajouter le disque
kubectl -n longhorn-system patch nodes.longhorn.io talos-xb1-ib5 --type=merge \
  --patch-file kube/longhorn/node-01-disk-system.yaml

# Vérifier : 2 disques Ready/Schedulable, storageMaximum ~499 GB pour system-disk
kubectl -n longhorn-system get nodes.longhorn.io talos-xb1-ib5 -o json \
  | python3 -c 'import sys,json
n=json.load(sys.stdin)
for k,v in n["status"]["diskStatus"].items():
    print(k, v["diskPath"], "max=", v["storageMaximum"], "avail=", v["storageAvailable"],
          "reserved=", n["spec"]["disks"][k]["storageReserved"], "10%=", v["storageMaximum"] // 10,
          [c["type"]+"="+c["status"] for c in v["conditions"]])'
```

Si `10%=` s'écarte nettement de `storageReserved` (50 GB dans le fichier), corriger la valeur
**dans `node-01-disk-system.yaml`** puis relancer le `patch`.

**Retirer le disque** : `allowScheduling: false` + `evictionRequested: true` dans le fichier,
`patch`, attendre que `scheduledReplica` du disque soit vide, puis
`kubectl -n longhorn-system patch nodes.longhorn.io talos-xb1-ib5 --type=json
-p '[{"op":"remove","path":"/spec/disks/system-disk"}]'`.

## Déploiement par `kube/deploy`

Brique décrite dans [`deploy.yaml`](deploy.yaml) : RecurringJobs en **auto** (au merge), chart en **manual**. La version du chart **appliquée** est celle du
`deploy.yaml` ; un bump la change en même temps que ce README et la table de [`../README.md`](../README.md).
Les commandes `helm` ci-dessus restent valables ; équivalent outillé (helm diff d'abord, rollback si échec) :

```bash
gh workflow run kube-deploy.yml -f module=longhorn   # ou DEPLOY_ALL=1 kube/deploy/deploy.sh apply longhorn
```

Cf. [`../deploy/README.md`](../deploy/README.md).
