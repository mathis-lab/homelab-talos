# Upgrade Talos OS + Kubernetes (mono-node)

Runbook pour monter la version de **Talos Linux** (patch ou minor, ex.
`v1.13.x → v1.14.2`) puis de **Kubernetes** (`talosctl upgrade-k8s`), en
**mono-node** : ici, **un upgrade Talos = une coupure** (le seul node reboote).

> **Rappel** : Talos est A/B — l'installer écrit la nouvelle version sur la
> partition inactive, le **reboot** bascule dessus, et si le boot échoue le node
> **rollback tout seul** sur l'ancienne version. Modifier `install.image` dans
> `talos/patches/common.yaml` ne déclenche **rien** : ce champ ne sert qu'à
> l'installation initiale. L'upgrade passe par `talosctl upgrade`.

## Versions cibles (2026-11)

| Composant | Version | Pourquoi |
| --------- | ------- | -------- |
| Talos | **v1.14.5** | dernier patch de la 1.14 (Linux 6.18.58 : corrige CVE-2026-98432, UAF TCP IPv4 distant) ; upgrade direct depuis ≥ v1.12.0 |
| Cilium | **1.20.4** | dernier patch de la 1.20 (Go 1.26.10), cf. `kube/cilium/README.md` § Upgrade patch |
| Kubernetes | **1.36.6** | dernier patch de la 1.36 (Go 1.26.10). Talos 1.14 supporte 1.32 → 1.37, mais **Cilium 1.20 n'est testé que jusqu'à 1.36** (1.37 n'arrive qu'avec Cilium 1.21, encore en pre-release au 2026-11-02) ; Longhorn 1.13 exige ≥ 1.34, cert-manager 1.21 couvre 1.33 → 1.36 |

### Ordre de la campagne complète

L'ordre suit les matrices de compatibilité (cf. `kube/README.md` § Versions) :

1. **Talos v1.14.2** (ce runbook, § Procédure).
2. **Cilium 1.19.8** (dernier patch de la 1.19 — obligatoire avant un saut de minor),
   puis **CRDs Gateway API v1.6.3**, puis **Cilium 1.20.2** (`kube/cilium/README.md` §
   Upgrade). Cilium 1.19 n'est testé que jusqu'à K8s 1.34 : on monte le CNI
   **avant** Kubernetes.
3. **Kubernetes 1.36.5** (§ Kubernetes ci-dessous).
4. Les charts, chacun via son README (`--version` épinglée partout) : Longhorn
   (1.11 → 1.12.1 → 1.13.0, une minor à la fois), cert-manager, monitoring (CRDs
   prometheus-operator d'abord), tailscale, metrics-server, mongodb, ollama.

## Talos 1.14 — ce qui nous concerne

- **etcd** : les métriques HTTP quittent `:2379` pour `:2383`… sauf si
  `--listen-metrics-urls` est personnalisé — c'est notre cas (`:2381`,
  `talos/patches/monitoring.yaml`) : rien ne bouge.
- **Workload isolation (sandboxd)** : activée par défaut sur les **nouveaux**
  clusters seulement. Un cluster **upgradé** garde l'ancien comportement (pas de
  document `SecurityProfileConfig`). `README.md` génère la config avec
  `--talos-version v1.13` pour la même raison. À activer plus tard, après test
  avec Longhorn (iSCSI via CSI) et le GPU.
- **`gen config`** (contrat 1.14) émet des documents multi-doc
  (`UnattendedInstallConfig`, `Kube*Config`…) qui remplacent des champs v1alpha1
  utilisés par nos patches → on reste sur `--talos-version v1.13` (cf. README).
- **FilesystemTrimConfig** : trim hebdo des FS **du host**, actif par défaut
  seulement sur les nouveaux clusters. Sans rapport avec le trim des volumes
  Longhorn (`kube/longhorn/recurringjobs.yaml`).
- **TLS 1.3 minimum** sur etcd et kube-apiserver : les clients (kubectl, helm,
  Prometheus) récents le gèrent ; un vieux client TLS 1.2-only échouera.
- Le client `talosctl` doit être en **v1.14.5** aussi.

## Patch v1.14.2 → v1.14.5 (2026-11, sécurité)

Motif : **CVE-2026-98432**, use-after-free dans le handshake TCP IPv4, déclenchable à
distance sans authentification (CVSS 9.8, PoC public depuis le 27/10/2026). Corrigé en
Linux 6.18.56 ; v1.14.2 embarque 6.18.54, v1.14.5 embarque **6.18.58**. Les ports 80/443 du
Gateway étant publics, le bug est atteignable avant Pomerium. Corrige aussi les advisories
Talos GHSA-vpfm-35qx-jhvw, GHSA-2xm3-8c93-hvwq et GHSA-c3q9-2v4m-q72c (cette dernière sans
objet ici : pas d'`ImageVerificationConfig`).

Ce qui change pour nous (patchs, pas de rupture) :

- **Modules à la demande** (1.14.5) : le chargement par alias de sous-système (`fs-*`,
  `net-pf-*`, `crypto-*`) est refusé, chaque demande est tracée dans `talosctl dmesg`. Nos
  modules explicites (NVIDIA, `talos/patches/nvdia.yaml`) ne sont pas concernés ; vérifier
  après reboot qu'aucun refus ne touche Cilium, Longhorn (iSCSI) ou le GPU.
- containerd 2.3.6 → 2.3.7. Kubernetes reste en 1.36.5 (pas d'`upgrade-k8s`).
- Même schematic factory : les extensions (NVIDIA, iscsi, util-linux, amd-ucode) sont
  rebâties pour v1.14.5.

Vérification spécifique, après le § 1 :

```bash
kubectl get node talos-xb1-ib5 -o jsonpath='{.status.nodeInfo.kernelVersion}'  # → 6.18.58-talos
talosctl -n 192.168.1.26 dmesg | grep -i module | tail -50   # lire : aucun refus attendu
```

## Patch Kubernetes 1.36.5 → 1.36.6 + Cilium 1.20.2 → 1.20.4 (2026-11, sécurité)

Après Talos v1.14.5 (node vérifié le 2026-11-02 : Talos v1.14.5, noyau 6.18.58, kubelet
v1.36.5, node `Ready` et schedulable). Deux **patchs** dans la même minor : ni reboot, ni
drain, donc **pas** les pièges PDB CNPG / Longhorn ci-dessous.

**Pourquoi pas plus haut ?** Kubernetes 1.37.2 existe et Talos 1.14 le supporte, mais
Cilium 1.21 (seul à tester 1.37) n'est qu'en `1.21.0-pre.3` : on reste en 1.36.

### CVE (état au 2026-11-02)

| Composant | Actuel | Cible | Constat |
| --------- | ------ | ----- | ------- |
| Kubernetes | 1.36.5 | **1.36.6** | 1.36.6 = rebuild **Go 1.26.10** : corrige **CVE-2026-111943** (`crypto/x509`, Go cessait de faire confiance aux intermédiaires emSign/eMudhra compromis) + bugfixes (Jobs recréés non réconciliés, anti-affinité). **CVE-2026-2270** (StatefulSet/ControllerRevision → pod cross-namespace, 5.9) déjà corrigée en 1.36.5. CVE-2026-76654 et CVE-2026-19444 : Windows seulement, sans objet. |
| Cilium | 1.20.2 | **1.20.4** | 1.20.4 = release de sécurité hors cycle pour **CVE-2026-111943** (Go 1.26.10) ; retire aussi le binaire `pebble` inutilisé (alertes de scanners). 1.20.3 : bump de dépendances (`x/net`…), fixes Gateway API / conntrack GC / IPv6 dual-stack / xDS Envoy. Aucun advisory Cilium 2026 ne liste la 1.20 (les plus récents, GHSA-33qq / GHSA-xqhm / GHSA-vh48, août : ≤ 1.19.5) ; nos options n'y sont de toute façon pas exposées (pas de mutual auth, pas de VLAN). |
| Gateway API CRDs | v1.6.3 | v1.6.3 | Déjà au niveau de Cilium 1.20.3+ (bundle-version vérifié sur le cluster). |

Non vérifiable d'ici : la sortie de `--dry-run` (APIs dépréciées) et le scan des images.

### Procédure

Ordre : **Cilium d'abord** (1.20.4 couvre 1.36.5 comme 1.36.6), puis Kubernetes.

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
helm repo update cilium

# 0. Pre-flight
talosctl health
kubectl get nodes -o wide            # Ready, pas SchedulingDisabled
cilium status --wait

# 1. Cilium 1.20.4 — redémarre agent, envoy, operator, hubble (rolling, 1 node) :
#    coupure de quelques secondes du Gateway (demo + MCP publics) et du trafic pod.
helm diff upgrade cilium cilium/cilium -n kube-system --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml        # attendu : tags/digests d'images seulement
helm upgrade cilium cilium/cilium -n kube-system --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml
cilium status --wait
kubectl get gatewayclass cilium              # ACCEPTED=True
curl -I https://demo.mathis-garcia.fr

# 2. Kubernetes 1.36.6 — apiserver, controller-manager, scheduler, kubelet (+ CoreDNS si
#    son image change). API indisponible ~1-2 min (mono-node) ; les pods ne sont PAS
#    redémarrés par le restart du kubelet.
talosctl --nodes 192.168.1.26 upgrade-k8s --to 1.36.6 --dry-run
talosctl --nodes 192.168.1.26 upgrade-k8s --to 1.36.6

# 3. Vérifier
kubectl get nodes -o wide                    # VERSION = v1.36.6
kubectl -n kube-system get pods -l tier=control-plane \
  -o custom-columns=NAME:.metadata.name,VERSION:.metadata.labels.app\.kubernetes\.io/version
kubectl get pods -A | grep -vE 'Running|Completed'
```

> **Vécu (2026-11-02) — kubelet bloqué au montage des volumes de l'apiserver.** Après
> le rendu du nouveau pod statique, le kubelet a arrêté l'ancien apiserver puis est resté
> coincé sur `kube-apiserver … mounted volumes=[…]: context deadline exceeded` (logs
> `talosctl logs kubelet`) : plus d'apiserver du tout, `upgrade-k8s` boucle sur
> `config version mismatch: got "1", expected "2"` puis échoue en `context deadline
> exceeded`. Si ça boucle plus de 2 min et que `talosctl containers -k | grep apiserver`
> ne montre ni sandbox ni conteneur : `talosctl -n 192.168.1.26 service kubelet restart`
> (ne redémarre pas les pods), puis relancer `upgrade-k8s` (idempotent, saute les
> composants déjà à jour). Les écarts de patch entre composants pendant ce temps sont
> supportés.

Rollback : `helm rollback cilium -n kube-system` (revient à 1.20.2) ;
`talosctl --nodes 192.168.1.26 upgrade-k8s --to 1.36.5` (downgrade de patch supporté).

## Les pièges

### Piège 1 — le drain bloque sur Longhorn

`kube/longhorn/longhorn-values.yaml` fixe `nodeDrainPolicy: block-if-contains-last-replica` :
Longhorn pose un PDB sur l'`instance-manager` tant que le node porte la **dernière**
réplique d'un volume. En mono-node, **tous** les volumes ont leur dernière (et
unique) réplique sur le node → `kubectl drain` boucle sur `Cannot evict pod …
disruption budget` (pods `instance-manager-xxx`) jusqu'au timeout.

**Parade** : basculer temporairement la policy sur
`allow-if-replica-is-stopped` — une fois les workloads évincés, les volumes se
détachent, leurs répliques s'arrêtent et ne bloquent plus le drain. Remettre la
valeur d'origine en fin de campagne.

### Piège 2 — `talosctl upgrade` draine CÔTÉ CLIENT

Depuis Talos 1.13, `talosctl upgrade` (`--drain`, défaut `true`) fait cordon + drain
**depuis ton poste**, via l'API Kubernetes à l'endpoint du machine config. Si cet endpoint est injoignable depuis le
poste (ex. VIP privée), l'image est installée mais **ni drain ni reboot**. Ici l'endpoint `192.168.1.26:6443` est joignable depuis le LAN, mais on
draine quand même **à la main** (piège 1 oblige) et on lance l'upgrade en
`--drain=false`.

## Procédure

### 0. Pre-flight

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig

talosctl health
talosctl version            # version courante
kubectl get nodes -o wide

# Volumes Longhorn tous Healthy/Degraded(1/1) stables (pas de rebuild en cours)
kubectl -n longhorn-system get volumes.longhorn.io \
  -o custom-columns=NAME:.metadata.name,STATE:.status.state,ROBUSTNESS:.status.robustness

# PDB MongoDB : avec plusieurs membres sur l'unique node, mongodb-pdb
# (maxUnavailable: 1) bloque le drain au 2e pod → le supprimer avant, le ré-appliquer
# après (cf. kube/systems/mongodb/README.md). Sans effet avec members: 1.
kubectl -n mongodb get pods -l app=mongodb-svc

# Policy de drain Longhorn (piège 1) — À REMETTRE en fin de campagne
kubectl -n longhorn-system patch settings.longhorn.io node-drain-policy \
  --type=merge -p '{"value":"allow-if-replica-is-stopped"}'
```

> GPU : les extensions NVIDIA sont liées à la version de Talos — le schematic les
> rebâtit pour la nouvelle version. Vérifier ollama après le reboot (étape 2).

### 1. Drain → upgrade → uncordon

```bash
# 1. Drain manuel (les pods passent Pending : normal en mono-node)
kubectl drain talos-xb1-ib5 --ignore-daemonsets --delete-emptydir-data --timeout=10m

# 2. Upgrade + reboot (--drain=false : le drain est déjà fait)
talosctl upgrade --nodes 192.168.1.26 --drain=false \
  --image factory.talos.dev/installer/f94d6ccfd2bdd87123a1686350355b80fa43cdf73c910d35c0087e0c0e5e9710:v1.14.5

# 3. Suivre le reboot (optionnel)
talosctl --nodes 192.168.1.26 dashboard

# 4. Au retour du node
talosctl --nodes 192.168.1.26 version      # → la nouvelle version
kubectl uncordon talos-xb1-ib5
```

> Le tag d'image = **même schematic ID** que `talos/patches/common.yaml`, seule la version
> change. Si les extensions évoluent, régénérer le schematic sur
> <https://factory.talos.dev> et mettre à jour `common.yaml`.

### 2. Fin de campagne

```bash
# Remettre la policy de drain d'origine
kubectl -n longhorn-system patch settings.longhorn.io node-drain-policy \
  --type=merge -p '{"value":"block-if-contains-last-replica"}'

talosctl health
kubectl get pods -A | grep -vE 'Running|Completed'    # rien d'anormal
kubectl -n ollama logs deploy/ollama --tail=20 | grep -i gpu   # GPU revu
```

Puis côté repo : bump du tag dans `talos/patches/common.yaml` (`install.image: …:vX.Y.Z`)
+ commit — purement déclaratif, aucun `apply-config` nécessaire.

## Kubernetes (`talosctl upgrade-k8s`)

À faire **après** Talos v1.14.2 et Cilium 1.20.2. `upgrade-k8s` met à jour
apiserver, controller-manager, scheduler, kubelet et les manifests bootstrap
(CoreDNS…) node par node, sans reboot. Un seul saut de **minor** à la fois
(skew Kubernetes) : si le cluster est en 1.35, passer d'abord par 1.35.x → 1.36.5.

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
kubectl version                              # version serveur actuelle

# Plan sans rien toucher (liste aussi les APIs dépréciées encore utilisées)
talosctl --nodes 192.168.1.26 upgrade-k8s --to 1.36.6 --dry-run

talosctl --nodes 192.168.1.26 upgrade-k8s --to 1.36.6

kubectl get nodes -o wide                    # VERSION = v1.36.6
kubectl get pods -A | grep -vE 'Running|Completed'
```

> Puis côté repo : `--kubernetes-version` du `gen config` (`talos/README.md`) déjà à
> `1.36.6` — rien à committer.
>
> `upgrade-k8s` peut restaurer les manifests bootstrap par défaut (ex. Deployment
> CoreDNS) : re-vérifier tout patch appliqué à la main sur ces objets.

## Si ça se passe mal

- **« upgrade completed » mais pas de reboot** : l'image est staged ; finir à la
  main : `talosctl reboot --nodes 192.168.1.26` (boote la version staged) → `uncordon`.
- **Le node ne revient pas sur la nouvelle version** : rollback A/B automatique
  après échec de boot. Regarder `talosctl --nodes 192.168.1.26 dmesg` avant de retenter.
- **Drain bloqué sur `instance-manager-xxx`** : piège 1, la policy n'a pas été
  patchée. Les workloads sont déjà évincés : patcher la policy et relancer le drain.
