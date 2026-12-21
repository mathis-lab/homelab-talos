# CI des connecteurs Claude (MCP) et d'ops-toolbox

Les briques [`mcp-auth`](../mcp-auth/README.md) (Pomerium), [`mcp-kube`](../mcp-kube/README.md),
[`mcp-monitoring`](../mcp-monitoring/README.md), [`mcp-browser`](../mcp-browser/README.md),
[`mcp-dns`](../mcp-dns/README.md) et [`ops-toolbox`](../ops-toolbox/README.md) sont **buildées et déployées par
GitHub Actions** à chaque merge sur `main` ([`kube-deploy.yml`](../../.github/workflows-desactives/kube-deploy.yml)), sur le
modèle de [`kube/systems`](../systems/README.md).

| Fichier | Rôle |
|---------|------|
| [`kustomization.yaml`](kustomization.yaml) | racine : une `kustomization.yaml` par brique (ce que la CI applique) |
| [`deploy.yaml`](deploy.yaml) | descripteur de la brique pour [`kube/deploy`](../deploy/README.md) (kustomize, images, chemins déclencheurs) |
| [`deploy.sh`](deploy.sh) | raccourci de `kube/deploy/deploy.sh` : `images` / `tag` / `render` / `diff` / `apply [brique]` |

## Ce que fait la CI

1. **images** : `talos-mcp-dns` (`kube/mcp-dns/app`) et `talos-ops-toolbox` (`kube/ops-toolbox/image`), tag
   `sha-<12 caractères du dernier commit du contexte>`. Build seulement si le tag manque sur ghcr. `latest` est
   publié aussi, jamais déployé (les manifests portent `set-by-deploy-sh`, remplacé par `deploy.sh`).
2. **render** (job `detect`) : `kubectl kustomize` de la racine ; échec si une image maison sort en `latest` ou
   sans tag, ou si un Secret apparaît.
3. **deploy** (main) : `deploy.sh diff` puis `deploy.sh apply` (`kubectl apply -k` client-side, **sans prune** :
   rien n'est supprimé).

Effets d'un merge :
- **config Pomerium** (`mcp-auth/pomerium-config.yaml`) : ConfigMap générée avec un hash dans le nom → Pomerium
  redémarre tout seul (quelques secondes de coupure de tous les connecteurs) ;
- **config mcp-kube** (TOML dans `kubernetes-mcp-server.yaml`) : bumper l'annotation `mcp-kube/config-rev`,
  sinon le serveur garde l'ancienne ;
- image ou manifest inchangés : aucun redémarrage.

**Règle n°1** ([`CLAUDE.md`](../../CLAUDE.md)) : le merge **est** le déploiement de ces manifests. Le diff et
l'impact se présentent dans la PR, avant le merge (aperçu : `kube/mcp/deploy.sh diff` depuis ops-toolbox ou le PC).

## Hors CI (admin)

- **Secrets** (OAuth Google, clé OVH, jeton Grafana, clé de déploiement, talosconfig, `ghcr-pull`) : READMEs des
  briques.
- **RBAC cluster-wide** : `mcp-kube/rbac.yaml`, `mcp-kube/cluster-admin.yaml`, `ops-toolbox/cluster-admin.yaml`,
  [`../deploy/ci-deployer.yaml`](../deploy/ci-deployer.yaml).
- **Création d'un Namespace** : plus de prérequis, la CI (cluster-admin) applique le `namespace.yaml` listé dans la
  kustomization de la brique.
- **`kube/gateway`** (listeners partagés avec la demo) : CI `kube-deploy` en mode `manual`
  ([`kube/deploy`](../deploy/README.md)) ; les DNS publics restent hors CI.

## Accès de la CI au cluster

`kube/mcp` est une brique de [`kube/deploy`](../deploy/README.md) ([`deploy.yaml`](deploy.yaml) : kustomization
racine, images maison, déclenchée aussi par `kube/mcp-*/` et `kube/ops-toolbox/`). La CI
[`kube-deploy`](../../.github/workflows-desactives/kube-deploy.yml) la déploie avec l'identité **`tag:ci-admin`** (identité
fédérée OIDC bornée à `main` de ce repo, secrets `TS_MCP_OAUTH_CLIENT_ID` / `TS_MCP_AUDIENCE`), groupe
`talos-infra-deployers` = cluster-admin ([`../deploy/ci-deployer.yaml`](../deploy/ci-deployer.yaml)). L'ancien groupe
borné `talos-mcp-deployers` a été retiré (RBAC et ACL) le 2026-12-21. Jamais le `tag:ci` partagé avec
legidata / portfolio.

## Vérifier

```bash
kube/mcp/deploy.sh diff            # ce que la CI appliquerait (vide si aligné)
kube/mcp/deploy.sh diff mcp-auth   # une brique
```

Puis Actions → **kube-deploy** → *Run workflow* → `mcp`.

