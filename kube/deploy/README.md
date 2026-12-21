# CI de déploiement des briques infra (`kube-deploy`)

Chaque brique de `kube/` qui a un **`deploy.yaml`** est redéployée par GitHub Actions
([`kube-deploy.yml`](../../.github/workflows-desactives/kube-deploy.yml), seule CI de déploiement du repo) au merge sur `main`,
**si un de ses fichiers a changé** : briques infra, [`kube/systems`](../systems/README.md) (petites apps) et
[`kube/mcp`](../mcp/README.md) (connecteurs MCP + ops-toolbox), ces deux dernières en kustomize avec images maison.

| Fichier | Rôle |
|---------|------|
| [`deploy.sh`](deploy.sh) | `modules` / `changed` / `render` / `diff` / `apply`, ordre de déploiement (`ORDER`) |
| [`ci-deployer.yaml`](ci-deployer.yaml) | groupe `talos-infra-deployers` → `cluster-admin` (appliqué par un admin) |
| `kube/<brique>/deploy.yaml` | descripteur de la brique : `mode`, `manifests`, `restart` |

## Descripteur

```yaml
# kube/monitoring/deploy.yaml (extrait)
mode: auto              # auto = au merge ; manual = workflow_dispatch ; local = PC admin seulement
pre:                    # manifests AVANT les charts (Namespace, Cluster CNPG…)
  - namespace.yaml
helm:                   # releases, dans l'ordre ; --version obligatoire, jamais de --set
  - release: kps
    namespace: monitoring
    chart: prometheus-community/kube-prometheus-stack   # <repo>/<chart> ou oci://…
    repo: https://prometheus-community.github.io/helm-charts
    version: 92.3.0
    values: [kube-prometheus-stack-values.yaml]
    # mode: manual      # optionnel, par chart : manual | local
manifests:              # manifests APRÈS les charts (objets de leurs CRDs)
  - alert-rules
kustomize: .            # (systems, mcp) kubectl apply -k via un overlay qui injecte les tags d'image
paths: [kube/mcp-]      # (mcp) préfixes qui déclenchent aussi la brique
images:                 # images maison ghcr.io/mathis-lab/talos-<app>, tag sha-<commit du contexte>
  - app: ops-toolbox
    context: kube/ops-toolbox/image
restart:                # ns/kind/nom : rollout restart si le diff des `manifests` n'est pas vide
  - monitoring/deployment/ntfy-alertmanager
```

| Brique | Mode | Charts (auto) | Manifests | Restent à la main |
|--------|------|---------------|-----------|-------------------|
| `priorityclasses` | auto | | `priorityclasses.yaml` | |
| `cert-manager` | auto | `cert-manager` v1.21.2 | `clusterissuer.yaml` | |
| `gateway` | **manual** | | `gateway.yaml`, `https-redirect.yaml` | (porte la demo et les connecteurs MCP) |
| `jellyfin` | auto | `jellyfin` 3.7.0 | `namespace`, `networkpolicy` (pre), `gateway` (dédié, LAN :8096), `httproute` | PV/PVC `jellyfin-media` (`kube/hdd`) |
| `tailscale` | auto | operator 1.102.4 en **local** | `namespace`, `rbac-tailnet-users`, `ingress-dashboards`, `expose-tcp` | policy tailnet (`acl.sh`) |
| `longhorn` | auto | `longhorn` 1.13.0 en **manual** | `recurringjobs.yaml` | étapes de montée de version du README |
| `metrics-server` | auto | `metrics-server` 3.14.0 | | kubelet-serving-cert-approver |
| `cloudnative-pg` | auto | `cnpg` 0.29.0 | `namespace.yaml` (pre) | |
| `clickhouse-operator` | auto | `clickhouse-operator` 0.0.8 (OCI) | `namespace.yaml` (pre) | |
| `monitoring` | auto | `kps` 92.3.0, `loki` 18.15.1, `tempo` 2.4.0, `alloy` 1.13.1 | `alert-rules/`, ServiceMonitor Longhorn, ntfy (+ restart) | CRDs prometheus-operator, pyroscope (non installé) |
| `langfuse` | auto | `langfuse` 2.1.5 | `namespace`, `networkpolicy`, `postgres` (pre) | Secrets |
| `homepage` | auto | | `homepage.yaml` (+ restart) | |
| `mcp` | auto | | kustomize `kube/mcp` (connecteurs + ops-toolbox), images `mcp-dns`, `ops-toolbox` ; déclenchée aussi par `kube/mcp-*/`, `kube/ops-toolbox/` | Secrets, RBAC cluster-wide |
| `systems` | auto | `community-operator` 0.13.0, `nvidia-device-plugin` 0.20.1 | kustomize `kube/systems`, images `devbox`, `opencode`, `status` | charts n8n, OpenHands ; one-shot |
| `cilium` | **local** | `cilium` 1.20.4 | | CRDs Gateway API, pré-vol de minor |

Trois modes, par brique ou par chart :

| Mode | Au merge | `workflow_dispatch` | À la main (`DEPLOY_ALL=1`) | Pour |
|------|----------|---------------------|----------------------------|------|
| `auto` | oui | oui | oui | tout ce qui se réapplique sans risque |
| `manual` | non (signalé) | oui | oui | gateway (demo + MCP), chart Longhorn (stockage) |
| `local` | non (signalé) | **refusé** (run rouge si brique entière, warning si chart) | oui, **depuis le PC admin** | ce dont la CI dépend : Cilium (CNI), operator Tailscale (son accès au cluster) |

Lancer une partie `local`, depuis le PC (kubeconfig admin), fenêtre annoncée :

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
kube/deploy/deploy.sh diff cilium                 # brique local : rien sans DEPLOY_ALL
DEPLOY_ALL=1 kube/deploy/deploy.sh diff cilium    # helm diff (lecture seule)
DEPLOY_ALL=1 kube/deploy/deploy.sh apply cilium   # helm upgrade --rollback-on-failure si le diff n'est pas vide
```

Charts Helm : `helm diff upgrade` d'abord ; **diff vide = aucun upgrade** (donc aucun restart). Sinon
`helm upgrade --install --version <v> -f <values> --rollback-on-failure --wait --timeout 10m` (Helm 4 : rollback
automatique si les pods ne passent pas Ready). Un chart installé dans une version **plus récente** que celle du
code est refusé (pas de downgrade subi). Bump de version = `deploy.yaml` + table de [`kube/README.md`](../README.md)
dans la même PR (le job `detect` avertit si la table ne contient pas la version). Les CRDs que le chart ne met pas
à jour (prometheus-operator pour kps) restent une étape manuelle du README, **avant** le merge du bump.
`talos/` reste hors CI (API Talos pas sur le tailnet).

## Ce que fait la CI

0. Images maison (briques `systems` / `mcp` retenues) : tag **immuable** `sha-<12 car.>` du dernier commit qui a
   touché le contexte de build ; build + push seulement si ce tag manque sur ghcr ; `latest` publié aussi, jamais
   déployé (les manifests portent `set-by-deploy-sh`, remplacé par l'overlay). Un merge qui ne touche pas un
   contexte ne rebuild ni ne redémarre rien.
1. **detect** : rendu de toutes les briques (YAML valide, aucun `Secret`), puis
   `deploy.sh changed <before> <sha>` : briques `auto` dont un fichier non `.md` a changé. Une brique `manual`
   touchée est listée dans le résumé du run, pas déployée.
2. **deploy** (main) : helm + helm-diff aux mêmes versions qu'ops-toolbox, puis une brique à la fois, dans l'ordre
   d'`ORDER` : `deploy.sh diff` puis `deploy.sh apply` (`pre` → charts → `manifests` ; `kubectl apply -f`
   client-side, **sans `--prune` ni delete**). Diff vide = rien n'est appliqué ni redémarré.
   `workflow_dispatch` = `DEPLOY_ALL=1` : les parties `manual` (brique ou chart) sont comprises.

Lancer une brique à la main (mode `manual` compris) : Actions → *kube-deploy* → *Run workflow* → brique, ou

```bash
gh workflow run kube-deploy.yml -f module=gateway
```

**Règle n°1** ([`CLAUDE.md`](../../CLAUDE.md)) : le merge **est** le déploiement. Le diff et l'impact se présentent
dans la PR, avant le merge : `kube/deploy/deploy.sh diff <brique>` depuis ops-toolbox (branche de la PR) ou le PC.

Hors CI, toujours admin : Secrets, CRDs non gérées par les charts, suppressions (`kubectl delete` documenté), création des ns `monitoring` /
`longhorn-system` (`kubectl create namespace` des README), changement de hostname / tags d'un proxy Tailscale
(delete + apply, `lesson.md` #10).

## Accès de la CI au cluster

Nœud éphémère **`tag:ci-admin`** (identité fédérée OIDC dédiée, sujet
`repo:mathis-lab/homelab-talos:ref:refs/heads/main`, secrets `TS_MCP_OAUTH_CLIENT_ID` / `TS_MCP_AUDIENCE`), API server proxy
de l'operator, impersonné dans **`talos-infra-deployers`** = `cluster-admin`. Jamais le `tag:ci` partagé avec les
autres repos.

### Prérequis (une fois, par un admin, AVANT le merge de la PR qui crée cette CI)

```bash
export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
# 1. Grant tag:ci-admin → talos-infra-deployers
kube/tailscale/acl.sh diff && kube/tailscale/acl.sh apply
# 2. RBAC
kubectl apply -f kube/deploy/ci-deployer.yaml
# 3. Alignement : chaque diff doit être vide ou attendu, sinon le 1er run appliquera l'écart
for m in $(kube/deploy/deploy.sh modules | awk '$2=="auto"{print $1}'); do kube/deploy/deploy.sh diff "$m"; done
```

## Vérifier

```bash
kubectl auth can-i '*' '*' --as=ci --as-group=talos-infra-deployers   # yes
gh api 'repos/mathis-lab/homelab-talos/actions/workflows/kube-deploy.yml/runs?per_page=3' --jq '.workflow_runs[]|[.conclusion,.head_sha[:7]]|@tsv'
```

## Désinstaller

```bash
kubectl delete -f kube/deploy/ci-deployer.yaml
# retirer "talos-infra-deployers" du grant tag:ci-admin (acl-policy.jsonc) puis acl.sh apply ;
# supprimer .github/workflows-desactives/kube-deploy.yml (les deploy.yaml deviennent inertes)
```
