# Talos — OS & cluster

OS **Talos Linux** du node, génération/application de la config machine,
bootstrap etcd, upgrades. Les briques Kubernetes sont dans [`../kube/`](../kube/README.md).

> Commandes lancées **depuis la racine du repo**. Les fichiers générés
> (`secrets.yaml`, `controlplane.yaml`, `worker.yaml`, `talosconfig`, `kubeconfig`)
> vivent dans **`talos/`** et sont **hors git** (`.gitignore`).

## Analyse Talos Available disk
```
talosctl get disks --insecure --nodes 192.168.1.26
talosctl get disks --insecure --nodes 192.168.1.26 -o yaml
```

## Generate talos config
Versions : Talos **v1.14.5** (client `talosctl` à la même version), Kubernetes
**1.36.6** (cf. [`UPGRADE.md`](UPGRADE.md) pour le choix de 1.36 et pas 1.37).

```
talosctl gen secrets -o talos/secrets.yaml

# --talos-version v1.13 : garde le format de config v1alpha1 « classique » que
# nos patches utilisent. Avec le contrat 1.14, gen config émet en plus des
# documents multi-doc (UnattendedInstallConfig, SecurityProfileConfig avec
# workloadIsolation: true, Kube*Config…) dont certains sont mutuellement exclusifs
# avec les champs v1alpha1 de nos patches (machine.install, cluster.network…).
# Migration vers le format multi-doc = chantier dédié.
talosctl gen config homelab https://192.168.1.26:6443 \
  --talos-version v1.13 \
  --kubernetes-version 1.36.6 \
  --with-secrets talos/secrets.yaml \
  --config-patch @talos/patches/common.yaml \
  --config-patch @talos/patches/monitoring.yaml \
  --config-patch @talos/patches/metrics-server.yaml \
  --config-patch @talos/patches/cilium.yaml \
  --config-patch @talos/patches/dual-stack.yaml \
  --config-patch @talos/patches/nvdia.yaml \
  --config-patch-control-plane @talos/patches/node-01.yaml \
  --config-patch-control-plane @talos/patches/node-01-hdd.yaml \
  --config-patch-control-plane @talos/patches/node-01-volumes.yaml \
  --output-types controlplane,worker,talosconfig \
  --output talos \
  --force

talosctl validate --config talos/controlplane.yaml --mode metal
# gen config réécrit talos/talosconfig SANS endpoint : le remettre avant tout talosctl
talosctl --talosconfig talos/talosconfig config endpoint 192.168.1.26
talosctl --talosconfig talos/talosconfig config node 192.168.1.26
```

## Apply & Re-apply config
```
talosctl apply-config --insecure --nodes 192.168.1.26 --file talos/controlplane.yaml

talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml
```

## HDD de données (`/var/mnt/hdd`)
[`patches/node-01-hdd.yaml`](patches/node-01-hdd.yaml) déclare le HDD 8 To (serial `ZR169LGN`)
(WWN `naa.5000c500ea8fb770`) comme user volume Talos `hdd` : une partition xfs sur tout le disque, montée sur
`/var/mnt/hdd`. Usage côté Kubernetes : [`../kube/hdd/README.md`](../kube/hdd/README.md).

Pas de reboot ni de coupure : le disque est vu à chaud, l'apply ne fait que créer la
partition et la monter. Le disque système et le NVMe Longhorn ne sont pas touchés.

```
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig

# 0. Repérer le disque (les sd* changent au boot et Longhorn en crée des dizaines) :
#    modèle ST8000DM004, puis WWN (Talos laisse disk.serial vide pour ce disque)
talosctl -n 192.168.1.26 get disks | grep -i ST8000DM004        # → sdX
talosctl -n 192.168.1.26 get disk sdX -o yaml | grep wwid       # naa.5000c500ea8fb770
talosctl -n 192.168.1.26 get discoveredvolumes | grep sdX      # partitions existantes

# 1. Talos ne provisionne que de l'espace LIBRE : si le disque a déjà des partitions
#    (ex. NTFS Windows), les effacer. ⚠️ IRRÉVERSIBLE : toutes les données du disque.
talosctl -n 192.168.1.26 wipe disk sdX     # disque entier (table de partitions comprise)

# 2. Config : regénérer controlplane.yaml (« Generate talos config » ci-dessus) puis appliquer
talosctl validate --config talos/controlplane.yaml --mode metal
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml --dry-run   # + UserVolumeConfig hdd seul
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml

# 3. Vérifier
talosctl -n 192.168.1.26 get volumestatus u-hdd                 # ready, ~7,3 TiB
talosctl -n 192.168.1.26 get mountstatus u-hdd                  # /var/mnt/hdd, xfs
```

Si le volume reste en attente (`waiting`) : le sélecteur ne voit pas le disque (WWN) ou il
reste des partitions (refaire l'étape 1).

## Partage du disque système (50 % /var, 50 % Longhorn)
[`patches/node-01-volumes.yaml`](patches/node-01-volumes.yaml) borne EPHEMERAL (`/var`) à
**50 %** du disque (~500 GB) et donne le reste du disque système (~499 GB) à un user volume Talos
`longhorn-system` (`/var/mnt/longhorn-system`), ajouté comme **2e disque** Longhorn
([`../kube/longhorn/README.md`](../kube/longhorn/README.md) § 9). Le NVMe dédié Longhorn
(`/var/mnt/longhorn`, autre disque physique) n'est **pas touché**.

Une install neuve partitionne directement ainsi (le patch est dans le `gen config`).

### Bascule d'un node existant (one-shot, déjà faite si `talosctl -n 192.168.1.26 get volumestatus u-longhorn-system` est `ready`)
Talos n'applique un `VolumeConfig` EPHEMERAL qu'au **provisionnement** et ne réduit jamais
une partition : il faut **wiper EPHEMERAL**. Ce qui est perdu / ce qui reste :

| Perdu (wipe de `/var`) | Conservé |
|---|---|
| **etcd** (tout l'état Kubernetes) → **restauré depuis un snapshot** (étape 3) | STATE : config machine, secrets PKI, `talosconfig`/`kubeconfig` valides |
| images containerd → **re-pull** de toutes les images (bande passante, rate-limit registries) | NVMe dédié Longhorn : données de **tous les PVC** (disque physique distinct) |
| logs, `emptyDir`, cache kubelet, binaires engine Longhorn (re-déployés seuls) | extensions système (dans l'image Talos) |
| tout ce qui change dans etcd **après** le snapshot (merge CI, PVC créé…) | |

⚠️ **Coupure totale du cluster** (demo publique, MCP, tailnet) : ~30-60 min selon le re-pull
des images. Ne rien merger sur `main` pendant la fenêtre (la CI déploie à chaque merge).

**Où lancer** : sur un poste **hors cluster** avec `talosctl` (même version que le node) et le
`talosconfig` **admin** (MathisPC). Jamais depuis `ops-toolbox` ni par les connecteurs MCP : ce
sont des pods du cluster (ils meurent au reset, le snapshot écrit dans le pod serait perdu) et
`ops-toolbox` n'a que `os:reader`.

```
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig

# 0. Pré-vol (lecture seule), la veille ou juste avant
talosctl version --nodes 192.168.1.26               # client = serveur (v1.14.x)
talosctl -n 192.168.1.26 get volumestatus           # EPHEMERAL ~998 GB ; autres user volumes (u-hdd…) ready
kubectl -n longhorn-system get volumes.longhorn.io \
  -o custom-columns=NAME:.metadata.name,STATE:.status.state,ROBUSTNESS:.status.robustness
#    → aucun volume faulted/degraded (unknown = volume détaché, OK)
#    Sauvegardes HORS NODE (le snapshot etcd est LA pièce critique : sans lui, cluster à refaire) :
#    - mongodump de la base (ceinture + bretelles : ses PVC sont sur le NVMe dédié, non wipé),
#      copié sur le PC — accès tailnet : kube/systems/mongodb/README.md
#    - copie de talos/{secrets.yaml,talosconfig,kubeconfig} hors du repo (déjà hors git)
#    - config machine courante (rollback de config, contient des secrets : hors git) :
talosctl -n 192.168.1.26 get mc v1alpha1 -o yaml > talos/mc-pre-volumes.yaml

# 1. Config : regénérer controlplane.yaml (commande « Generate talos config » ci-dessus).
#    Le dry-run ne doit montrer QUE les ajouts de node-01-volumes.yaml (extraMount + 2 documents) :
#    tout autre écart = la config du node a dérivé du repo → s'arrêter et corriger le code d'abord.
talosctl validate --config talos/controlplane.yaml --mode metal
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml --dry-run

# ---- début de la fenêtre de coupure ----
# 2. Appliquer la config JUSTE avant le wipe : sans effet sur les partitions (EPHEMERAL déjà
#    provisionné, pas de place pour le user volume, qui reste en attente) ; l'extraMount redémarre
#    le kubelet (pods conservés).
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml
talosctl -n 192.168.1.26 service kubelet            # Running / Healthy avant de continuer
talosctl -n 192.168.1.26 get volumestatus u-longhorn-system   # failed « not enough space » (normal, v1.14.5)

# 3. Snapshot etcd JUSTE avant le wipe (rien ne doit changer entre les deux), écrit sur le poste
talosctl -n 192.168.1.26 etcd snapshot talos/etcd-pre-volumes.db
ls -lh talos/etcd-pre-volumes.db                    # quelques dizaines de Mo, pas 0
sha256sum talos/etcd-pre-volumes.db > talos/etcd-pre-volumes.db.sha256
#    + une 2e copie hors du repo (autre dossier / clé USB)

# 4. Wipe EPHEMERAL + reboot (procédure disaster recovery Talos, control plane unique)
#    --graceful=false : un reset gracieux tenterait de quitter etcd (dernier membre).
#    Seule la partition EPHEMERAL est effacée : STATE, NVMe Longhorn et HDD ne sont pas touchés.
talosctl -n 192.168.1.26 reset --graceful=false --reboot --system-labels-to-wipe=EPHEMERAL
talosctl -n 192.168.1.26 service etcd               # attendre STATE Preparing (« waiting for bootstrap »)
talosctl -n 192.168.1.26 bootstrap --recover-from=./talos/etcd-pre-volumes.db

# 5. Vérifier
talosctl -n 192.168.1.26 get volumestatus           # EPHEMERAL ~500 GB, u-longhorn-system ready ~499 GB
talosctl -n 192.168.1.26 get mountstatus | grep -E 'longhorn|hdd'
kubectl get nodes                                   # Ready (cf. lesson.md #31 si un uncordon bloque)
kubectl get pods -A | grep -vE 'Running|Completed'  # tout finit Running (re-pull en cours au début)
kubectl -n longhorn-system get volumes.longhorn.io \
  -o custom-columns=NAME:.metadata.name,STATE:.status.state,ROBUSTNESS:.status.robustness
# ---- fin de la coupure ----
# 6. Enregistrer le 2e disque Longhorn : kube/longhorn/README.md § 9
```

Rollback : avant l'étape 4, ré-appliquer l'ancienne config (`talos/mc-pre-volumes.yaml`) suffit.
Après l'étape 4, il n'y a pas de retour arrière vers l'ancienne taille sans refaire un wipe
d'EPHEMERAL (retirer les documents `VolumeConfig`/`UserVolumeConfig`, `talosctl wipe disk
<partition u-longhorn-system> --drop-partition`, puis même procédure). Si `bootstrap
--recover-from` échoue : les données des PVC restent sur le NVMe dédié, mais il faut
reconstruire le cluster depuis le repo et ré-adopter les volumes Longhorn à la main.

Les fichiers `talos/etcd-*.db*` et `talos/mc-*.yaml` contiennent tous les Secrets du cluster :
ignorés par git (`.gitignore`), à supprimer du poste une fois le cluster vérifié sain.

Bascule faite le 2026-12-20 (Talos v1.14.5) : ~19 min de coupure (reset 23:00 UTC, etcd restauré 23:10,
tous les pods Running 23:19). Seul écart : le user volume passe en `failed` (et non `waiting`) avant le wipe.

## Purge des images (`/var`)
Le kubelet supprime seul les images **inutilisées depuis 7 jours** (`imageMaximumGCAge: 168h`,
[`patches/common.yaml`](patches/common.yaml)). Avant ce réglage, il ne purgeait qu'à 85 % du
disque : les anciennes versions (`ollama:latest` re-pull, `sha-…` de la CI, Jobs) restaient.

Appliquer le réglage (redémarre le **kubelet** seul, pas de reboot, pods conservés) :
```
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
# regénérer controlplane.yaml (« Generate talos config » ci-dessus), puis
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml --dry-run   # diff : extraConfig seul
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml
kubectl get node talos-xb1-ib5                                                   # Ready
```

Vérifier (le GC tourne toutes les ~5 min ; une image n'a un « dernier usage » connu du kubelet
qu'à partir de son redémarrage → la 1re purge arrive ~7 jours après l'apply) :
```
talosctl -n 192.168.1.26 image list | wc -l
talosctl -n 192.168.1.26 usage /var/lib/containerd -d 1
talosctl -n 192.168.1.26 logs kubelet | grep -i 'image_gc\|Removing image'
```

Purge immédiate ponctuelle (optionnelle) : une image retirée par erreur est re-pull au
prochain démarrage de pod.
```
talosctl -n 192.168.1.26 image list                      # repérer les versions qui ne tournent plus
talosctl -n 192.168.1.26 image remove <image@sha256:…>
```

## Upgrade Talos
Changer `install.image` dans `talos/patches/common.yaml` n'upgrade **rien** (champ lu à
l'installation seulement). Procédure (drain, piège Longhorn, rollback A/B) :
[`UPGRADE.md`](UPGRADE.md).

## Dual-stack IPv6
Le cluster est **dual-stack** ([`patches/dual-stack.yaml`](patches/dual-stack.yaml) +
`ipv6.enabled` dans [`../kube/cilium/cilium-values.yaml`](../kube/cilium/cilium-values.yaml)) :
l'expo publique (Gateway Cilium) écoute en IPv4 **et** IPv6. Box + DNS :
[`../kube/gateway/README.md`](../kube/gateway/README.md) § IPv6.

Une install neuve est dual-stack d'office (le patch est dans le `gen config`). Un nouveau
node (node-02/03) reçoit tout seul un podCIDR IPv4 + IPv6.

> IPv6 publique du node (SLAAC de la box) : Talos pose par défaut
> `net.ipv6.conf.default.forwarding=1` **et** `accept_ra=2` (RA acceptées malgré le
> forwarding), donc l'adresse reste renouvelée sans sysctl à nous. Contrôle :
> `talosctl -n 192.168.1.26 read /proc/sys/net/ipv6/conf/enp42s0/accept_ra` → `2`.

### Bascule d'un cluster existant (one-shot, déjà faite si `kubectl get node -o jsonpath='{.items[*].spec.podCIDRs}'` montre une IPv6)
⚠️ **Coupure de quelques minutes, tous les pods redémarrent** : `spec.podCIDRs` d'un node
est immuable, le seul moyen de lui donner un podCIDR IPv6 est de le réenregistrer.

```
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig

# 0. Le node a une IPv6 globale (enp42s0, 2a02:…) + snapshot etcd de sécurité
talosctl -n 192.168.1.26 get addresses | grep enp42s0
talosctl -n 192.168.1.26 etcd snapshot talos/etcd-pre-dualstack.db

# 1. Config Talos (podSubnets/serviceSubnets IPv6, nodeIP IPv4)
#    -> regénérer controlplane.yaml avec la commande « Generate talos config » ci-dessus
grep -A3 -E 'podSubnets|serviceSubnets' talos/controlplane.yaml   # 2 entrées chacun, pas de doublon
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml --dry-run
talosctl -n 192.168.1.26 apply-config --file talos/controlplane.yaml   # redémarre apiserver/controller-manager (~1 min d'API)
kubectl -n kube-system get pod -l k8s-app=kube-controller-manager -o yaml | grep -E 'cluster-cidr|service-cluster-ip-range'

# 2. Cilium ipv6.enabled : ne change que le ConfigMap cilium-config (agents NON redémarrés,
#    rollOutCiliumPods=false) -> pris en compte au redémarrage de l'étape 3
helm diff upgrade cilium cilium/cilium -n kube-system --version 1.20.4 -f ./kube/cilium/cilium-values.yaml   # cilium-config + hubble-ui seulement
helm upgrade cilium cilium/cilium -n kube-system --version 1.20.4 -f ./kube/cilium/cilium-values.yaml
kubectl -n kube-system get cm cilium-config -o jsonpath='{.data.enable-ipv6}'   # true

# 3. Réenregistrer le node -> podCIDR IPv4 + IPv6 (TOUS les pods redémarrent)
kubectl delete node talos-xb1-ib5
talosctl -n 192.168.1.26 reboot

# 4. Vérifier
kubectl get node talos-xb1-ib5 -o jsonpath='{.spec.podCIDRs}'   # 10.244.x.0/24 + fd00:10:244:…/64
cilium status --wait
kubectl -n kube-system get cec cilium-gateway-cilium-gateway \
  -o jsonpath='{.spec.resources[0].additionalAddresses}'          # doit contenir "::" (80 et 443)
kubectl get pods -A -o wide | grep -v Running                    # rien de bloqué
curl -6 -kI --resolve demo.mathis-garcia.fr:443:[2a02:842a:4a3:f501:2ef0:5dff:fe8a:e1de] https://demo.mathis-garcia.fr/   # depuis le LAN
```

Node réenregistré **sans** podCIDR IPv6 (étape 1 pas appliquée) : l'agent Cilium ne démarre
pas. Refaire l'étape 1, vérifier les flags du controller-manager, puis
`kubectl delete node talos-xb1-ib5 && talosctl -n 192.168.1.26 service kubelet restart`.

Rollback si l'agent Cilium ne démarre pas (pas de podCIDR IPv6) :
`helm rollback cilium -n kube-system` puis
`kubectl -n kube-system rollout restart ds/cilium ds/cilium-envoy deploy/cilium-operator`.

# Bootstrap etcd à l'installation uniquement
Ne JAMAIS relancer le bootstrap

```
export TALOSCONFIG=./talos/talosconfig
talosctl config endpoint 192.168.1.26
talosctl config node 192.168.1.26
talosctl bootstrap
```

# Kubernetes
Generate and download kube certificate

```
talosctl kubeconfig talos/
export KUBECONFIG=./talos/kubeconfig
kubectl get nodes
```

# Cleaning
Nettoyer les résidus du CNI par défaut (flannel) et de kube-proxy après bascule
vers Cilium. Talos ne les supprime pas tout seul quand on passe `cni.name: none`
+ `proxy.disabled: true` sur un cluster déjà bootstrap : ils restent en place.

⚠️ Vérifier d'abord que Cilium est sain, sinon plus aucun CNI fonctionnel :
```
export KUBECONFIG=./talos/kubeconfig
cilium status --wait
kubectl -n kube-system get ds   # repérer kube-flannel / kube-proxy résiduels
```

Supprimer les DaemonSets résiduels :
```
kubectl -n kube-system delete daemonset kube-flannel kube-proxy

# reliquats flannel éventuels
kubectl -n kube-system delete cm kube-flannel-cfg 2>/dev/null
kubectl -n kube-system delete sa flannel 2>/dev/null
```

Purger les règles iptables laissées par kube-proxy (le plus simple sur Talos
immutable = reboot du node) :
```
talosctl -n 192.168.1.26 reboot
```

Vérifier l'état final :
```
kubectl -n kube-system get ds   # ne doit rester que cilium / cilium-envoy
cilium status --wait            # KubeProxyReplacement: True
kubectl get nodes               # Ready
```

# Additional
Reset Talos Complet : EFFACE TOUT RESET FACTORY

```
talosctl -n 192.168.1.26 reset \
  --graceful=false \
  --reboot \
  --system-labels-to-wipe STATE \
  --system-labels-to-wipe EPHEMERAL
```
