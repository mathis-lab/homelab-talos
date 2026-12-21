# Kube

> Briques **Kubernetes** du homelab. Toutes les commandes se lancent **depuis la
> racine du repo** (`export KUBECONFIG=./talos/kubeconfig`). Chaque brique a son propre
> `README.md` (**prérequis → déployer → vérifier → désinstaller**) : ce fichier ne
> donne que **l'ordre** et les **dépendances** entre briques.

## Prérequis

Le **cluster Talos doit être bootstrappé** (etcd + control plane `Running`) →
[`../talos/README.md`](../talos/README.md) (`gen` → `apply-config` → `bootstrap`). Tant que
**Cilium** n'est pas installé, le node reste `NotReady` et CoreDNS `Pending` —
c'est normal, c'est la 1ʳᵉ étape.

> ⚠️ Avant TOUT `apply`, vérifier la cible : `kubectl config current-context`
> (cf. `lesson.md` #16). Pour savoir si un objet sera créé ou modifié :
> `--dry-run=server`, jamais `client`.

## Versions (2026-10)

Toutes les commandes `helm` des README sont épinglées sur ces versions. Pour une brique déployée par la CI
([`deploy/`](deploy/README.md)), la version **appliquée** est celle de son `deploy.yaml` : un bump change le
`deploy.yaml`, le README de la brique et cette table dans la même PR. Pour une
montée de version : un changement dédié, et le README de la brique (CRDs, sauts
de minor, notes de rupture). Campagne complète et ordre : [`../talos/UPGRADE.md`](../talos/UPGRADE.md).

| Brique | Chart / artefact | Version | Contrainte notable |
| ------ | ---------------- | ------- | ------------------ |
| Talos | factory installer | v1.14.5 | upgrade direct depuis ≥ 1.12 ; ≥ 1.14.5 pour CVE-2026-98432 (noyau ≥ 6.18.56) |
| Kubernetes | `talosctl upgrade-k8s` | 1.36.6 | 1.37 attend Cilium 1.21 (encore en pre-release au 2026-11-02) ; 1.36.6 = Go 1.26.10 (CVE-2026-111943) |
| Cilium | `cilium/cilium` | 1.20.4 | K8s ≤ 1.36 ; via 1.19.8 ; Gateway API ≥ 1.6.1 ; 1.20.4 = Go 1.26.10 (CVE-2026-111943) |
| Gateway API CRDs | `standard-install.yaml` | v1.6.3 | avant Cilium 1.20 (Gateway de la demo) |
| cert-manager | `jetstack/cert-manager` | v1.21.2 | K8s 1.33 → 1.36 |
| Longhorn | `longhorn/longhorn` | 1.13.0 | K8s ≥ 1.34 ; via 1.12.1 |
| metrics-server | `metrics-server/metrics-server` | 3.14.0 (app 0.9.0) | |
| kubelet-serving-cert-approver | manifeste | v0.12.1 | |
| kube-prometheus-stack | `prometheus-community/kube-prometheus-stack` | 92.3.0 | CRDs operator v0.94.1 à la main |
| Loki | `grafana-community/loki` | 18.15.1 (Loki 3.7.8) | ex-`grafana/loki` (GEL-only) |
| Tempo | `grafana-community/tempo` | 2.4.0 (Tempo 2.10.8) | reste en 2.x (Tempo 3 = chantier) |
| Alloy | `grafana/alloy` | 1.13.1 (Alloy 1.20.1) | |
| Pyroscope *(opt.)* | `grafana/pyroscope` | 1.21.0 | reste en 1.x (2.x = nouveau moteur) |
| Tailscale operator | `tailscale/tailscale-operator` | 1.102.4 | ≥ 1.102.4 (TS-2026-007/008) |
| MongoDB operator | `mongodb/community-operator` | 0.13.0 | |
| CloudNativePG | `cnpg/cloudnative-pg` | 0.29.0 (opérateur 1.30.0) | 1.30 = 1er support K8s 1.36 ; chart = dernier patch seulement |
| ClickHouse operator | `oci://ghcr.io/clickhouse/clickhouse-operator-helm` | 0.0.8 | API `v1alpha1` ; requis par Langfuse 2.x |
| Langfuse | `langfuse/langfuse` | 2.1.5 (Langfuse 4.56.0) | Helm ≥ 3.17 ; ClickHouse via l'opérateur, Postgres CNPG `langfuse-pg` (18.4), S3 SeaweedFS 4.23 |
| NVIDIA device plugin | `nvdp/nvidia-device-plugin` | 0.20.1 | time-slicing : 2 `nvidia.com/gpu` (Ollama + Jellyfin) |
| Samba (drive HDD) | image `dockurr/samba` | 4.23.10 (épinglée par digest) | |
| Jellyfin | `jellyfin/jellyfin` | 3.7.0 (Jellyfin 12.4) | médias = PVC `jellyfin-media` du drive HDD ; Gateway Cilium dédié `jellyfin-lan` :8096 (LAN) |
| Redis | image `redis` | 8.10.2-alpine (+ `redis_exporter` v1.93.0) | |
| OpenHands | chart `helm/agent-canvas` (repo git `OpenHands/OpenHands`, tag `v1.57.0`) | image `1.57.0` (épinglée par digest) | chart hors repo Helm : pin = tag git ; 1.27.0 cassée (`lesson.md` #39) |
| opencode | image `ghcr.io/anomalyco/opencode` (base de `talos-opencode`) | 1.19.6 (épinglée par digest) | bump = `FROM` de `systems/opencode/image/Dockerfile` |
| n8n | `community-charts/n8n` | 1.24.43 (n8n 2.41.6) | post-renderer Kustomize (`priorityClassName`) |
| Pomerium (connecteurs MCP) | image `pomerium/pomerium` | nonroot-v0.33.4 | |
| kubernetes-mcp-server | image `quay.io/containers/kubernetes_mcp_server` | v0.0.67 | |
| mcp-grafana | image `grafana/mcp-grafana` | 2.0.2 | |
| playwright-mcp | image `mcr.microsoft.com/playwright/mcp` | v0.0.83 | Chromium embarqué dans l'image |
| mcp-dns (DNS OVH) | image `ghcr.io/mathis-lab/talos-mcp-dns` | `sha-<commit>` figé par `kube/mcp/deploy.sh` (Go 1.27.3, go-sdk MCP v1.8.0, go-ovh v1.9.0) | buildée par GitHub Actions |
| ops-toolbox (shell Claude) | image `ghcr.io/mathis-lab/talos-ops-toolbox` | `sha-<commit>` figé par `kube/mcp/deploy.sh` (Alpine 3.25, kubectl v1.36.6, talosctl v1.14.5, helm v4.3.3 + diff v3.15.16, hubble v1.20.5) | buildée par GitHub Actions ; kubectl/talosctl suivent le cluster |
| Status (dashboard) | image `ghcr.io/mathis-lab/talos-status` | `sha-<commit>` figé par `kube/systems/deploy.sh` (Go 1.27.3, client-go v0.36.5, Preact 11) | buildée par GitHub Actions |
| Devbox | image `ghcr.io/mathis-lab/talos-devbox` | `sha-<commit>` figé par `kube/systems/deploy.sh` (Ubuntu 26.04, Node 24.21.0 + 20.20.2/22.23.4, Python 3.10→3.14 via uv 0.13.5) | buildée par GitHub Actions |
| Postgres devbox | `ghcr.io/cloudnative-pg/postgresql` | 18.4 | `Cluster` CNPG `devbox-pg` (ns dev), bump = changement dédié |

## Exposition : tailnet, sauf la demo et les connecteurs MCP

**Deux** choses sont exposées sur Internet, via le Gateway Cilium (`box 80/443`, TLS Let's Encrypt) :

- l'app **demo** (`demo.mathis-garcia.fr`), page statique **sans auth** :
  `Gateway → HTTPRoute demo/web → web.demo`
  ([`gateway/`](gateway/README.md), [`systems/app/`](systems/app/README.md)) ;
- les **connecteurs Claude** (`auth.`, `mcp-kube.`, `mcp-monitoring.`, `mcp-browser.`, `mcp-n8n.`, `mcp-dns.`, `mcp-fuel.`, `mcp-legidata.`, `mcp-legidata-sql.mathis-garcia.fr`),
  derrière OAuth Google (`admin@example.com` seul) :
  `Gateway → Pomerium → serveur MCP` ([`mcp-auth/`](mcp-auth/README.md)).

**Tout le reste** passe par **Tailscale** — pas de NodePort, pas de LoadBalancer,
aucune autre route publique :

| Besoin | Mécanisme | Où |
| ------ | --------- | -- |
| UIs (Grafana, Longhorn, Hubble, ntfy, home, status, mongo-express, ollama, openhands, opencode, n8n, langfuse…) | Ingress Tailscale (HTTPS `*.ts.net`) | [`tailscale/ingress-dashboards.yaml`](tailscale/ingress-dashboards.yaml) |
| Jellyfin pour la télé (pas de Tailscale sur Tizen) | Gateway Cilium dédié HTTP :8096, LAN seul (box : pas de redirection) | [`jellyfin/README.md`](jellyfin/README.md) |
| TCP (SSH devbox, MongoDB, Redis) | Service `tailscale.com/expose` (proxy L4) | [`tailscale/expose-tcp.yaml`](tailscale/expose-tcp.yaml) |
| `kubectl` | API server proxy de l'operator (identité tailnet + RBAC) | [`tailscale/README.md`](tailscale/README.md) |

Contrôles :

```bash
kubectl get svc -A | grep -E 'NodePort|LoadBalancer'   # → vide
kubectl get httproute -A                               # → uniquement demo/web + mcp-auth/pomerium (+ kube-system/https-redirect)
```

### Fermeture des autres expositions (cluster existant, 2026-10)

À faire **une fois** sur un cluster déployé avant ce changement :

```bash
export KUBECONFIG=./talos/kubeconfig
# NodePorts LAN : MongoDB (horizon lan) et SSH devbox → cf. systems/mongodb et systems/devbox
kubectl -n mongodb delete svc mongodb-0-lan mongodb-1-lan mongodb-2-lan --ignore-not-found
kubectl -n dev delete svc devbox-ssh --ignore-not-found
# (Le proxy basic auth de la demo a depuis été retiré : cf. systems/app/README.md § Migration)
kubectl -n dev delete deploy/devbox-proxy svc/devbox-proxy --ignore-not-found
```

Hors cluster (à faire toi-même) : sur la box, **ne garder que 80/443** vers le node
(supprimer 30022/30880 et toute autre redirection). DNS public : seuls
`demo.`, `auth.`, `mcp-kube.`, `mcp-monitoring.`, `mcp-browser.`, `mcp-n8n.`, `mcp-dns.`, `mcp-fuel.`, `mcp-legidata.` et
`mcp-legidata-sql.mathis-garcia.fr` doivent pointer vers la box.

## Ordre d'installation

> Règle : valider chaque étape avant la suivante (`kubectl get pods -A`,
> `cilium status`, `kubectl get nodes`). L'ordre suit les dépendances :
> **réseau → base → TLS/expo → observabilité → workloads**.

### 1. Réseau (CNI) — obligatoire en premier

1. **[Cilium](cilium/README.md)** — CNI + remplacement kube-proxy + Gateway API
   (demo). Installer **les CRDs Gateway API d'abord**, puis le chart.
   → le node passe `Ready`, CoreDNS démarre.

### 2. Base cluster

2. **[priorityclasses](priorityclasses/README.md)** — hiérarchie de survie des
   pods. Aucune dépendance ; **requis avant** MongoDB, le monitoring et tailscale
   (pods rejetés si la classe référencée n'existe pas).
3. **[metrics-server](metrics-server/README.md)** — `kubectl top` / k9s. Déployer
   d'abord le **kubelet-serving-cert-approver** (documenté dans son README).
4. **[longhorn](longhorn/README.md)** — stockage bloc (StorageClass `longhorn`
   par défaut) + snapshots/TRIM planifiés. Prérequis Talos : extensions iscsi +
   disque dédié monté sur `/var/mnt/longhorn` (cf. [`../talos/patches/`](../talos/patches/)).

### 3. TLS & accès

5. **[cert-manager](cert-manager/README.md)** — TLS : Let's Encrypt HTTP-01 (demo)
   + CA self-signed internes (MongoDB). Dép : **CRDs Gateway API**.
6. **[gateway](gateway/README.md)** — expo publique de la **demo** (sans auth,
   route dans [`systems/app/`](systems/app/README.md)) et des connecteurs MCP.
   Dép : **cert-manager** (ClusterIssuers).
7. **[tailscale](tailscale/README.md)** — accès à **tout le reste** (UI, bases, SSH,
   kubectl). Appliquer le namespace en PSA `privileged` **avant** l'operator.

### 4. Observabilité & portail

8. **[monitoring](monitoring/README.md)** — kube-prometheus-stack + Loki + Tempo +
   Alloy (+ Pyroscope optionnel) + alerting ntfy. Dép : **Longhorn** (PVC),
   **priorityclasses**, **tailscale** (Ingress Grafana).
   Ensuite seulement : ServiceMonitors de Cilium / cert-manager / Longhorn.
9. **[homepage](homepage/README.md)** — portail / lanceur de dashboards.
    Dép : **tailscale** (Ingress).

### 5. Workloads (`kube/systems/`)

Une fois installées, leurs manifests sont **réappliqués à chaque merge sur `main`**
(`kubectl apply -k kube/systems`, sans prune) : cf. [`systems/README.md`](systems/README.md).

10. **[mongodb](systems/mongodb/README.md)** — replica set via l'opérateur
   Community. Dép : **Longhorn**, **monitoring** (CRD `ServiceMonitor`),
   **cert-manager**, **tailscale**, **priorityclasses**.
11. **[redis](systems/redis/README.md)** — cache / pub-sub single-instance.
    Dép : **Longhorn**, **monitoring**, **tailscale**.
12. **[ollama](systems/ollama/README.md)** — LLM local (GPU : patch `nvdia.yaml` +
    device plugin).
13. **[app demo](systems/app/README.md)** — la page publique (sans auth, HTTPRoute `demo/web`).
14. **[devbox](systems/devbox/README.md)** — machine de dev en SSH (tailnet), avec
    Claude Code. Dép : **mongodb** (user `dev`) + **redis** (URIs injectées),
    **cilium** (CNP), **tailscale** (proxy L4, `tag:k8s-devbox`), **cloudnative-pg**
    (Postgres de dev `devbox-pg`).
15. **[openhands](systems/openhands/README.md)** — agent de code autonome (UI tailnet).
    Dép : **ollama** (passerelle `ollama-pc-http` vers le GPU du PC), **cilium** (CNP),
    **Longhorn**, **tailscale** (Ingress, `tag:k8s`).
    Variante : **[opencode](systems/opencode/README.md)** (agent de code open source, UI web
    tailnet), mêmes dépendances + image ghcr (Secret `ghcr-pull`).
16. **[n8n](systems/n8n/README.md)** — automatisation de workflows (UI tailnet).
    Dép : **Longhorn**, **cilium** (CNP), **tailscale** (Ingress, `tag:k8s`),
    **priorityclasses**.
17. **[status](systems/status/README.md)** — dashboard one-page du cluster (app Go maison,
    lecture seule). Dép : **monitoring** (Prometheus), **cilium** (CNP), **tailscale**
    (Ingress, `tag:k8s`), image ghcr (Secret `ghcr-pull`).
18. **[mcp-auth](mcp-auth/README.md)** — connecteurs Claude (MCP distants) : Pomerium
    (`auth.mathis-garcia.fr`, OAuth Google) devant **[mcp-kube](mcp-kube/README.md)**
    (kubectl, écriture), **[mcp-monitoring](mcp-monitoring/README.md)** (Grafana, lecture),
    **[mcp-browser](mcp-browser/README.md)** (Chromium headless vers les UIs du cluster) et
    **[mcp-dns](mcp-dns/README.md)** (zone DNS OVH, serveur maison, image ghcr), plus le MCP
    natif de **[n8n](systems/n8n/README.md)** (passerelle `n8n-mcp`).
    Dép : **gateway** + **cert-manager** (6 DNS A), **Longhorn**, **cilium** (CNP),
    **monitoring** (Grafana), les ns applicatifs (RoleBindings d'écriture).
    Build + déploiement par GitHub Actions à chaque merge : **[mcp](mcp/README.md)** (CI `kube-deploy`,
    tag tailnet dédié `tag:ci-admin`). **[ops-toolbox](ops-toolbox/README.md)** — shell d'exploitation (kubectl, helm + diff,
    talosctl, hubble) que Claude joint par le `pods_exec` de mcp-kube. Dép : **mcp-kube**,
    **cilium** (CNP `toFQDNs`), **priorityclasses**, image ghcr (Secret `ghcr-pull`).

19. **[cloudnative-pg](cloudnative-pg/README.md)** — opérateur PostgreSQL (CRD `Cluster`) ;
    les bases vivent dans le ns de chaque app. Dép : **priorityclasses**, **monitoring**
    (PodMonitor, dashboard), **Longhorn** (PVC des bases).
20. **[clickhouse-operator](clickhouse-operator/README.md)** — opérateur ClickHouse (CRD
    `ClickHouseCluster` / `KeeperCluster`). Dép : **cert-manager**, **priorityclasses**.
21. **[langfuse](langfuse/README.md)** — traces des agents LLM (premier client : l'agent de la
    home du portfolio). Dép : **clickhouse-operator**, **cloudnative-pg**, **Longhorn**,
    **cilium** (CNP), **tailscale** (Ingress, `tag:k8s`), **priorityclasses**.

### 6. Projets dédiés (config dans leur propre repo)

Un projet à part entière garde **ses manifests dans son repo** (même convention
`kube/systems/<app>/`) et se déploie par sa CI GitHub, via le tailnet (`tag:ci`, droits
bornés à son ns). Ici ne restent que les briques partagées (opérateurs, ACL, home).

- **legidata** ([`mathis-lab/legidata-opendata`](https://github.com/mathis-lab/legidata-opendata)) — base du
  parcours parlementaire et des versions des lois (Postgres CNPG, pipeline, API + front).
  Dép : **cloudnative-pg**, **tailscale** (grant `tag:ci`), **Longhorn**, **cilium**.

## Déploiement continu

Une seule CI GitHub, `kube-deploy.yml`, applique le code au merge sur `main` (le merge **est** le déploiement,
règle n°1 avant), brique par brique (`deploy.yaml`) : [`deploy/README.md`](deploy/README.md).

| Brique | Périmètre | Doc |
|--------|-----------|-----|
| `systems` | `kube/systems/*` (images maison + kustomize + charts MongoDB operator / NVIDIA) | [`systems/README.md`](systems/README.md) |
| `mcp` | `kube/mcp-*`, `kube/ops-toolbox` (images maison + kustomize) | [`mcp/README.md`](mcp/README.md) |
| infra | briques avec un `deploy.yaml` (manifests + charts Helm) | [`deploy/README.md`](deploy/README.md) |

## Maintenance

- **Upgrade Talos OS** : [`../talos/UPGRADE.md`](../talos/UPGRADE.md).
- **Upgrade operator Tailscale** : [`tailscale/UPGRADE.md`](tailscale/UPGRADE.md).
- **Charts Helm** : toujours `--version` (cf. `lesson.md` #18) et comparer
  `helm get values` au repo avant d'upgrader (#19).

Nettoyer les pods `Failed` / `Succeeded` qui s'accumulent (souvent après un
redémarrage du cluster) :

```bash
kubectl delete pods -A --field-selector status.phase=Failed
kubectl delete pods -A --field-selector status.phase=Succeeded
```
