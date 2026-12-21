# CLAUDE.md — guide de travail sur ce repo

Cluster **Talos Kubernetes** homelab, géré en **déclaratif**.
Chaque composant = un dossier avec son `README.md` + ses manifests / values Helm.

## Règle n°1 — code d'abord, déploiement validé (NON négociable)

L'assistant **peut déployer** (`kubectl`, `helm`, `talosctl`), sous deux conditions :

1. **Rien en prod qui ne soit dans le code.** Tout ce qui est appliqué au cluster
   doit exister dans le repo : manifeste / values versionnés et/ou commande
   documentée dans le README concerné, **appliqués tels quels** depuis ces
   fichiers. Pas de `kubectl edit/patch/label/annotate` ni de `--set` ad hoc
   qui ne soient pas écrits dans le code. À la fin, code et cluster sont alignés —
   a minima, **aucune config en prod absente du code** (l'inverse, du code pas
   encore déployé, est OK).
2. **Pause entre code et déploiement.** Sauf instruction explicite contraire
   (« déploie directement »), une fois le code écrit : **présenter** à
   l'utilisateur le diff + les commandes exactes qui vont être lancées (et leur
   impact : restart, downtime, migration…), puis **attendre sa validation**
   avant toute commande qui modifie l'état du cluster. Une validation vaut pour
   le changement présenté, pas pour les suivants.

Les commandes **lecture seule** (`get`, `describe`, `logs`, `events`, `helm diff`,
`kubectl diff`, `--dry-run`) pour diagnostiquer ou prévisualiser sont OK sans validation.
Si un déploiement échoue ou qu'un correctif s'impose en cours de route : on corrige
**le code d'abord**, on représente, puis on redéploie — jamais de rustine directe
sur le cluster.

**Exception : connecteur MCP `mcp-kube`** (`kube/mcp-kube/`) — il a des droits d'écriture
(**`cluster-admin`** via `kube/mcp-kube/cluster-admin.yaml`, **`pods_exec` compris** ; RBAC borné de repli dans `rbac.yaml`). Une mutation par ses outils n'est permise que
sur **demande explicite** de l'utilisateur dans la conversation, et le changement doit
être **reporté dans le manifeste/values versionné** dans la foulée. Le connecteur
Grafana (`mcp-monitoring`) est en lecture seule. Le connecteur **n8n** (`mcp-n8n`, compte owner n8n) peut créer,
modifier, publier et exécuter des workflows : même règle que `mcp-kube` (demande explicite, puis report dans le code
si ça touche la config du cluster). Le connecteur **DNS** (`mcp-dns`, clé API OVH bornée aux zones DNS
du compte : `mathis-garcia.fr` par défaut, et les autres zones du compte) crée, modifie et supprime des enregistrements : même règle que `mcp-kube` (demande
explicite) ; il a tous les droits sur ces zones (apex, `demo`, `auth`, `mcp-*`, MX compris). Le connecteur **navigateur** (`mcp-browser`) ouvre les
UIs du cluster : consultation libre, mais **aucune action qui modifie l'état** dans une UI (Longhorn,
OpenHands, Mongo Express…) sans demande explicite — et une config changée par une UI doit finir dans le code.

**Shell d'exploitation `ops-toolbox`** (`kube/ops-toolbox/`) : pod avec `kubectl`, `helm` (+ `diff`), `talosctl`
(`os:reader`), `hubble` et le repo cloné dans `/repo`. Pour toute commande qui demanderait plusieurs outils MCP,
**préférer** `pods_exec` de mcp-kube dans ce pod (`command=["sh","-c","…"]`), sortie **filtrée à la source**
(`grep`, `jq`, `custom-columns`, `tail`). Aperçu de la règle n°2 : `kubectl diff -f /repo/…` / `helm diff upgrade …`
depuis la branche de la PR (`git -C /repo checkout --detach origin/<branche>`). Il est `cluster-admin`, Secrets
lisibles : n'en afficher **jamais** les valeurs (clés seulement). Même règle d'écriture que `mcp-kube`.

## Topologie

- **Mono-node aujourd'hui** (`192.168.1.26`, node `talos-xb1-ib5`), **prêt 3 nodes**.
  Beaucoup de réglages sont à `1` réplica / anti-affinité `soft` avec une note
  « passer à 3 / `hard` une fois multi-node ». Garder ce double discours.
- **Cilium** en kube-proxy replacement (pas de kube-proxy/flannel). socketLB désactivé.
- **Dual-stack IPv4 + IPv6** (`talos/patches/dual-stack.yaml` + `ipv6.enabled` Cilium) : le
  Gateway écoute aussi sur `::`. Pods en ULA `fd00:10:244::/56`, node IP = IPv4 LAN seule.
- **Longhorn** = StorageClass par défaut `longhorn` (replicaCount 1 en mono-node).
- **Exposition internet : la demo + les connecteurs Claude MCP** — `demo.mathis-garcia.fr`
  (Gateway Cilium hostNetwork → `web.demo` en direct, **sans auth**) et
  `auth.` / `mcp-kube.` / `mcp-monitoring.` / `mcp-browser.` / `mcp-n8n.` / `mcp-dns.` / `mcp-fuel.` / `mcp-legidata.` / `mcp-legidata-sql.mathis-garcia.fr` (Gateway → **Pomerium**,
  OAuth Google, `admin@example.com` seul, `kube/mcp-auth/`). **Tout le reste** passe
  par le **tailnet** (Ingress Tailscale pour le web, `tailscale.com/expose` pour le
  TCP, API server proxy pour kubectl). Pas de NodePort ni LoadBalancer. **Exception LAN
  seule** (choix de Mathis, 2026-12) : Jellyfin sur un Gateway Cilium dédié HTTP :8096 pour
  la télé (sans Tailscale), hors internet car la box ne redirige pas ce port (`kube/jellyfin/`).
- **cert-manager** : ClusterIssuers Let's Encrypt **HTTP-01** pour les noms publics (demo, MCP) ;
  pour les noms internes, **CA self-signed** dédiée (ex. MongoDB). Les `*.ts.net` ont
  leur cert fourni par l'operator Tailscale.
- **kube-prometheus-stack** (ns `monitoring`, release `kps`) découvre TOUS les
  ServiceMonitor/PodMonitor (`serviceMonitorSelectorNilUsesHelmValues: false`).
- **Tailscale** = accès privé (tailnet `tailnet-xxxx.ts.net`). Dashboards web via
  **Ingress** (L7, userspace). TCP brut (DB…) via **`tailscale.com/expose`** (L4, kernel).
- **PSA cluster = `baseline` par défaut.** Les pods privilégiés (proxies Tailscale
  L4) exigent un ns labellé `pod-security.kubernetes.io/enforce: privileged`.

## Structure

| Dossier | Rôle |
|---------|------|
Deux mondes séparés : **`talos/`** = l'OS et le cluster (ce qu'on pilote avec
`talosctl`), **`kube/`** = tout ce qui tourne dans Kubernetes (`kubectl`/`helm`).

| Dossier | Rôle |
|---------|------|
| `talos/README.md`, `talos/UPGRADE.md` | gen/apply config, bootstrap, upgrades Talos + Kubernetes |
| `talos/patches/` | patches machine Talos (common, monitoring, metrics-server, cilium, nvidia, node-01, node-01-hdd, node-01-volumes) |
| `talos/*.yaml`, `talos/kubeconfig`, `talos/talosconfig` | **générés, hors git** : `secrets.yaml`, `controlplane.yaml`/`worker.yaml`, accès admin |
| `kube/README.md` | ordre d'installation des briques + **table des versions** + maintenance |
| `kube/cilium/` `kube/cert-manager/` `kube/longhorn/` `kube/monitoring/` `kube/tailscale/` `kube/gateway/` `kube/metrics-server/` `kube/homepage/` `kube/cloudnative-pg/` `kube/clickhouse-operator/` `kube/langfuse/` | briques infra (values Helm + README) |
| `kube/jellyfin/` | serveur multimédia (GPU NVENC partagé), lu par la télé sur le LAN (:8096), admin sur le tailnet |
| `kube/hdd/` | HDD 8 To de données (user volume Talos `/var/mnt/hdd`) : StorageClass `local-hdd` + PV `local` (drive perso Samba, médias Jellyfin) |
| `kube/priorityclasses/` | hiérarchie de survie des pods (`mongodb-critical` > `systems-important` > `cluster-infra` > 0) |
| `kube/tailscale/UPGRADE.md` | runbook de montée de version de l'operator Tailscale |
| `kube/mcp-auth/` `kube/mcp-kube/` `kube/mcp-monitoring/` `kube/mcp-browser/` `kube/mcp-dns/` | connecteurs Claude (MCP distants) : Pomerium + OAuth Google, kubectl (écriture, cluster-admin), Grafana (lecture), navigateur Playwright (UIs du cluster), zones DNS OVH (serveur Go maison, écriture bornée) |
| `kube/mcp/` | **brique kustomize des connecteurs** (`deploy.yaml` de `kube/deploy`) : `kustomization.yaml` racine (mcp-auth, mcp-kube, mcp-monitoring, mcp-browser, mcp-dns, ops-toolbox), images maison en `sha-<commit>` figé, `deploy.sh` = raccourci de `kube/deploy/deploy.sh`. Déployée au merge sur main par `kube-deploy.yml` (`tag:ci-admin`). Le merge **est** le déploiement (règle n°1 avant merge) ; Secrets et RBAC cluster-wide des connecteurs restent admin |
| `kube/deploy/` | **CI unique de déploiement** (briques infra, `systems`, `mcp`) : `deploy.sh` (`changed`/`diff`/`apply`, ordre des briques) + un `deploy.yaml` par brique (`mode: auto` = appliqué au merge si la brique a changé, `manual` = `workflow_dispatch` seul, ex. `gateway`, chart Longhorn ; `local` = jamais en CI, depuis le PC admin : Cilium, operator Tailscale). `.github/workflows-desactives/kube-deploy.yml`, tailnet `tag:ci-admin`, groupe `talos-infra-deployers` = cluster-admin. `kubectl apply` sans prune, charts Helm par `helm diff` puis `helm upgrade --version --rollback-on-failure` (version = `deploy.yaml`) ; Secrets, CRDs et suppressions restent admin. Le merge **est** le déploiement (règle n°1 avant merge) |
| `kube/ops-toolbox/` | shell d'exploitation de Claude (via `pods_exec` de mcp-kube) : kubectl, helm + diff, talosctl `os:reader`, hubble, repo cloné ; image ghcr maison, cluster-admin, aucune exposition |
| `kube/systems/` | `kustomization.yaml` racine + un par app, **images buildées + manifests réappliqués à chaque merge sur main** par `.github/workflows-desactives/kube-deploy.yml` (brique `systems` de `kube/deploy`, `kube/systems/deploy.sh` = raccourci) (déployées en `sha-<commit>` figé, `latest` publié mais jamais déployé ; `kubectl apply -k` sans prune ; tailnet `tag:ci-admin` ; charts MongoDB operator et NVIDIA compris ; cf. `kube/systems/README.md`). Workloads : `devbox` (dev SSH + Claude Code), `mongodb`, `redis`, `ollama`, `openhands` (agent de code), `opencode` (agent de code, UI web), `n8n` (automatisation), `status` (dashboard one-page maison, Go + Preact), `samba` (drive perso SMB sur le HDD), `app` (demo publique) |
| `README.md`, `CLAUDE.md`, `lesson.md` (racine) | index du repo, règles de travail, pièges rencontrés |

## Projets dédiés = config dans leur repo

Ce repo porte le **cluster** (talos/, briques infra, opérateurs) et les **petites apps**
(`kube/systems/`). Un **projet dédié** (ex. [`mathis-lab/legidata-opendata`](https://github.com/mathis-lab/legidata-opendata))
garde ses manifests **dans son propre repo**, avec la même convention (`kube/systems/<app>/` si
le projet a plusieurs apps) et la même règle n°1. Il se déploie par **sa CI GitHub** : nœud
tailnet éphémère `tag:ci` → API server proxy, impersonné dans un groupe borné à son ns
(Role versionné dans le repo du projet, appliqué par un admin). Ici ne restent que : le grant
`tag:ci` de `kube/tailscale/acl-policy.jsonc`, la tuile de la home, et les opérateurs partagés.

## Conventions

- Toujours documenter dans le README du dossier : **prérequis → déployer →
  vérifier → désinstaller**, commandes lancées **depuis la racine** du repo
  (chemins préfixés `talos/…` ou `kube/…`, `export TALOSCONFIG=./talos/talosconfig
  KUBECONFIG=./talos/kubeconfig`).
- **Secrets hors git** : créés via `kubectl create secret` documenté dans le
  README du dossier concerné, jamais en clair dans les manifests/values. Valeurs
  locales : `secrets.txt` (gitignore).
- Helm charts : préférer l'**officiel/maintenu**. Vérifier qu'un chart n'est pas
  **déprécié** (ex. Bitnami déprécié depuis 2025 → opérateurs officiels).
- **`--version` sur CHAQUE `helm upgrade`** : sans elle, helm tire la dernière
  version du repo (upgrade majeur subi). Bumper une version = changement dédié.
- `kube/systems/` : tout manifest réappliquable d'une app est listé dans son `kustomization.yaml`
  (sinon la CI ne le déploie pas) ; one-shot (Job de restore…), values helm et RBAC cluster-wide
  en restent hors. Le merge sur `main` **est** le déploiement de ces manifests : la règle n°1
  (présenter diff + impact avant) s'applique donc avant le merge.
- Infra ops (monitoring, alerting, tailscale) : `priorityClassName: cluster-infra`.
  Jamais de PDB `minAvailable: 1` sur un workload à 1 réplica (bloque tout drain).
- Exposition : **tailnet** (`.ts.net`) pour tout, **sauf la demo et les connecteurs MCP**
  (derrière Pomerium, seules routes publiques). Ne JAMAIS ajouter de NodePort / LoadBalancer / route publique / port
  forward sans demande explicite — et jamais pour une base de données. Contrôle :
  `kubectl get svc -A | grep -E 'NodePort|LoadBalancer'` doit être vide.
- Tag tailnet par sensibilité : `tag:k8s` (infra, admins), `tag:k8s-systems`
  (apps/bases, admins + users), `tag:k8s-devbox` (SSH devbox, **admins only**).

## Homepage = inventaire des apps (à tenir à jour dans CHAQUE PR)

`kube/homepage/homepage.yaml` (`services.yaml`) liste **toutes** les apps accessibles
du cluster. Toute PR qui **ajoute, renomme ou supprime** une exposition — Ingress
Tailscale (`kube/tailscale/ingress-dashboards.yaml`), Service `tailscale.com/expose`
(`kube/tailscale/expose-tcp.yaml`) ou route publique (`kube/proxy/httproute.yaml`) —
met à jour la home **dans la même PR** (exposition d'un projet dédié : PR talos dédiée à la
tuile, en parallèle de celle du projet) :

- UI web → tuile avec `href: https://<host>.tailnet-xxxx.ts.net` (groupe Monitoring / Infra / Apps) ;
- TCP / SSH → tuile **sans** `href`, `host:port` (ou commande) dans `description`
  (groupe « Accès TCP / SSH ») ;
- mentionner dans la description de la PR la commande à lancer par l'utilisateur :
  `kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage`.

Une PR sans changement d'exposition le dit explicitement (case « N/A » du template
`.github/pull_request_template.md`).

## Manque d'accès ou de données → proposer un MCP

Quand Claude bute sur un **manque d'accès ou de données** (outil absent, UI ou API injoignable,
info qu'il ne peut pas lire lui-même et qu'il faudrait demander à l'utilisateur), il **propose
systématiquement** d'installer un serveur MCP qui comblerait le manque, plutôt que de s'arrêter ou de
contourner :

- dire ce qui manque et **quel MCP** le couvrirait (de préférence officiel/maintenu, version épinglée) ;
- s'il doit tourner dans le cluster : **même modèle** que les connecteurs existants — brique
  `kube/mcp-<nom>/` derrière le Pomerium de [`kube/mcp-auth/`](kube/mcp-auth/README.md) (OAuth Google,
  route + `deny` d'outils), CNP minimale, lecture seule par défaut, tuile sur la home ;
- sinon (service SaaS) : suggérer le connecteur claude.ai correspondant.

C'est une **proposition** : rien n'est installé sans accord, et la règle n°1 s'applique (code d'abord,
validation avant déploiement).

## Avant de proposer un changement

- Lire le README du dossier concerné + un voisin comme modèle de style.
- Pour les schémas de chart/opérateur incertains : **vérifier la doc** (les noms de
  secrets/champs générés se trompent facilement).
- Signaler explicitement ce qui n'est **pas vérifiable hors cluster** (tags d'image,
  versions supportées, labels de pods, résolution DNS tailnet).

Voir `lesson.md` pour les pièges déjà rencontrés.
