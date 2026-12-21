# Langfuse — traces des agents LLM

[Langfuse](https://langfuse.com) (v4) via le chart Helm officiel
[`langfuse/langfuse`](https://github.com/langfuse/langfuse-k8s) (`--version 2.1.5`), namespace
`langfuse`. On y lit chaque conversation des agents du homelab : la question, chaque appel au
modèle (prompt, réponse, tokens, coût), chaque appel d'outil MCP et son résultat, la durée de
chaque étape. Premier client : l'agent de la home du portfolio (repo
[`mathis-lab/fuel-watch`](https://github.com/mathis-lab/fuel-watch), `systems/agent`), qui envoie
ses traces en OpenTelemetry. Second client : [OpenHands](../systems/openhands/README.md)
(projet Langfuse « OpenHands », temps par étape de l'agent de code).

```
navigateur (tailnet, group:homelab-admins)
  └─ https://langfuse.<tailnet>.ts.net          Ingress Tailscale (tag:k8s, admins only)
        └─ Service langfuse-web:3000 ─ web (UI + API, ingestion OTLP /api/public/otel)
agent (ns portfolio), openhands ──────────────┘          │ file d'attente
                                                           ▼
                                   worker ─┬─ Postgres CNPG langfuse-pg   (utilisateurs, projets, clés)
                                           ├─ ClickHouse + Keeper          (traces, observations, scores)
                                           ├─ Valkey                       (file d'attente, cache)
                                           └─ SeaweedFS (S3)               (événements bruts avant ClickHouse)
```

| Fichier | Rôle |
| ------- | ---- |
| [`namespace.yaml`](./namespace.yaml) | Namespace `langfuse`, PSA `restricted` |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | CiliumNetworkPolicy : trafic interne, UI (tailnet), ingestion (agents), opérateurs ; aucune sortie hors du ns |
| [`postgres.yaml`](./postgres.yaml) | `Cluster` CNPG `langfuse-pg` (1 instance, 5Gi) |
| [`values.yaml`](./values.yaml) | Values Helm : Postgres externe (CNPG), ClickHouse 1 réplica + Keeper 1, Valkey, SeaweedFS, ressources, contextes de sécurité |
| [`../tailscale/ingress-dashboards.yaml`](../tailscale/ingress-dashboards.yaml) | Ingress `langfuse` |

## Choix

- **Chart officiel 2.x** : depuis la 2.0 il n'embarque plus de sous-chart Bitnami (déprécié,
  `lesson.md` #1). ClickHouse passe par l'**opérateur officiel**
  ([`../clickhouse-operator`](../clickhouse-operator/README.md)).
- **Postgres = CloudNativePG** (convention du cluster) plutôt que le sous-chart
  `groundhog2k/postgres` : failover, monitoring et sauvegardes comme les autres bases.
- **S3 = SeaweedFS** (sous-chart du chart, `allInOne`) : MinIO n'est plus distribué en édition
  communautaire (plus d'images depuis octobre 2025, dépôt archivé en 2026). SeaweedFS est le
  stockage par défaut du chart et l'un des deux que Langfuse supporte officiellement. Seul
  l'**upload des événements** s'en sert : médias et exports par lots sont coupés, si bien
  qu'aucun navigateur n'a besoin de joindre S3.
- **Rien ne sort du namespace** : télémétrie coupée, pas de sortie internet (les traces
  contiennent les questions des visiteurs de la home).
- **Mono-node** : ClickHouse 1 réplica, Keeper 1, Postgres 1 instance, Valkey sans réplique.
  Multi-node : ClickHouse 2-3 réplicas, Keeper 3, CNPG `instances: 3`.

Empreinte : ~1,5 Gio de requests mémoire au total (web 512Mi, worker 512Mi, ClickHouse 1Gi,
Postgres 256Mi, le reste < 150Mi chacun), ~37 Gio de PVC Longhorn (ClickHouse 20, SeaweedFS 10,
Postgres 5, Valkey 2, Keeper 2).

## Prérequis

| Brique | Pourquoi |
| ------ | -------- |
| [clickhouse-operator](../clickhouse-operator/README.md) | CRD `ClickHouseCluster` / `KeeperCluster` : le chart refuse de s'installer sans |
| [cloudnative-pg](../cloudnative-pg/README.md) | `Cluster` `langfuse-pg` |
| [cilium](../cilium/README.md) | CRD `CiliumNetworkPolicy` |
| [longhorn](../longhorn/README.md) | PVC (SC `longhorn`) |
| [tailscale](../tailscale/README.md) | Ingress `langfuse` |
| [priorityclasses](../priorityclasses/README.md) | `cluster-infra` (pods rejetés à l'admission sans elle) |
| Helm ≥ 3.17 | le sous-chart SeaweedFS utilise `fromToml` |

## Secrets

Deux Secrets **créés à la main, jamais dans git**, à reporter dans `secrets.txt`. Les
identifiants internes (ClickHouse, Valkey, SeaweedFS) sont générés par le chart au premier
install et gardés aux upgrades (`helm.sh/resource-policy: keep`) ; Postgres a le sien, généré
par CNPG (`langfuse-pg-app`).

**`langfuse`** : secrets applicatifs. **Ne jamais les régénérer** : changer `salt` invalide
toutes les clés API, changer `encryption-key` rend illisibles les données chiffrées.

```bash
kubectl -n langfuse create secret generic langfuse \
  --from-literal=salt="$(openssl rand -base64 32)" \
  --from-literal=encryption-key="$(openssl rand -hex 32)" \
  --from-literal=nextauth-secret="$(openssl rand -base64 32)"
```

**`langfuse-init`** : initialisation sans interface (variables `LANGFUSE_INIT_*`, cf.
[doc](https://langfuse.com/self-hosting/administration/headless-initialization)). Au démarrage,
Langfuse crée l'organisation, le projet, ses clés API et le compte admin s'ils n'existent pas.
Les clés du projet sont celles que l'agent du portfolio utilise (recopiées dans son Secret
`langfuse-agent`, ns `portfolio`). L'inscription libre est coupée (`signUpDisabled`).

```bash
read -r LF_EMAIL                                   # e-mail du compte admin
read -rs LF_PASSWORD                               # mot de passe du compte admin
kubectl -n langfuse create secret generic langfuse-init \
  --from-literal=LANGFUSE_INIT_ORG_ID=homelab \
  --from-literal=LANGFUSE_INIT_ORG_NAME=Homelab \
  --from-literal=LANGFUSE_INIT_PROJECT_ID=portfolio-agent \
  --from-literal=LANGFUSE_INIT_PROJECT_NAME="Agent de la home" \
  --from-literal=LANGFUSE_INIT_PROJECT_PUBLIC_KEY="pk-lf-$(openssl rand -hex 16)" \
  --from-literal=LANGFUSE_INIT_PROJECT_SECRET_KEY="sk-lf-$(openssl rand -hex 24)" \
  --from-literal=LANGFUSE_INIT_USER_EMAIL="$LF_EMAIL" \
  --from-literal=LANGFUSE_INIT_USER_NAME=Admin \
  --from-literal=LANGFUSE_INIT_USER_PASSWORD="$LF_PASSWORD"
unset LF_EMAIL LF_PASSWORD
```

## Déployer

Depuis la racine du repo, opérateur ClickHouse déjà installé :

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl config current-context   # vérifier la cible

# 1. Namespace + isolation réseau (AVANT les pods : ils démarrent déjà confinés)
kubectl apply -f kube/langfuse/namespace.yaml
kubectl apply -f kube/langfuse/networkpolicy.yaml

# 2. Postgres (CNPG crée le Secret langfuse-pg-app)
kubectl apply -f kube/langfuse/postgres.yaml
kubectl -n langfuse wait cluster/langfuse-pg --for=condition=Ready --timeout=5m

# 3. Secrets langfuse et langfuse-init — cf. § Secrets

# 4. Chart
helm repo add langfuse https://langfuse.github.io/langfuse-k8s
helm repo update langfuse
helm upgrade --install langfuse langfuse/langfuse --version 2.1.5 \
  -n langfuse -f kube/langfuse/values.yaml
kubectl -n langfuse rollout status deploy/langfuse-web --timeout=10m   # migrations au 1er démarrage

# 5. Ingress tailnet + tuile home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml
kubectl -n homepage rollout restart deploy/homepage
```

Le nom de release **doit** rester `langfuse` (le chart en dérive le nom du Secret Valkey).
Premier démarrage : jusqu'à 5 min (migrations Postgres puis ClickHouse).

## Vérifier

```bash
kubectl -n langfuse get pods,pvc,svc,ingress
kubectl -n langfuse get clickhousecluster,keepercluster,cluster   # Ready
kubectl -n langfuse logs deploy/langfuse-web --tail=50            # migrations OK, « Ready »
kubectl -n langfuse logs deploy/langfuse-worker --tail=50
kubectl -n langfuse get ciliumnetworkpolicy

# Santé de l'API depuis la devbox (CNP : la devbox n'entre pas → BLOCKED attendu) ;
# depuis le pod web lui-même :
kubectl -n langfuse exec deploy/langfuse-web -- wget -qO- http://localhost:3000/api/public/health

# Aucune sortie hors du ns → BLOCKED-OK attendu
kubectl -n langfuse exec deploy/langfuse-web -- sh -c 'wget -T3 -qO- https://example.com >/dev/null 2>&1 || echo BLOCKED-OK'

# Flux bloqués (doit rester vide en usage normal)
kubectl -n kube-system exec ds/cilium -- hubble observe --namespace langfuse --verdict DROPPED --last 50
```

Puis ouvrir `https://langfuse.tailnet-xxxx.ts.net`, se connecter avec le compte de
`langfuse-init` : projet « Agent de la home », vide tant que l'agent n'envoie rien.

## Mettre à jour

Bump de chart = changement dédié : lire les notes de version
([releases](https://github.com/langfuse/langfuse-k8s/releases)), changer `--version` ici et
dans [`../README.md`](../README.md#versions-2026-10), puis le même `helm upgrade`. L'image
Langfuse suit l'`appVersion` du chart (2.1.5 = Langfuse 4.56.0). Les migrations tournent au
démarrage du web.

## Dépannage

| Symptôme | Cause probable |
| -------- | -------------- |
| `helm install` : « ClickHouse operator … CRD not found » | opérateur pas installé (cf. [`../clickhouse-operator`](../clickhouse-operator/README.md)) |
| web en `CreateContainerConfigError` | Secret `langfuse`, `langfuse-init` ou `langfuse-pg-app` absent |
| web en crash, `P1001` dans les logs | Postgres pas prêt, ou CNP (`hubble observe`) |
| web en crash, erreurs ClickHouse | `ClickHouseCluster` pas `Ready` : `kubectl -n clickhouse-operator logs deploy/…` |
| Pod rejeté « violates PodSecurity restricted » | un contexte de sécurité manque dans `values.yaml` (cf. message) |
| Connexion impossible avec le compte admin | `langfuse-init` créé après le premier démarrage : `rollout restart deploy/langfuse-web` |
| Pas de traces de l'agent | clés du Secret `langfuse-agent` (ns portfolio) ≠ celles de `langfuse-init`, ou CNP |

## Désinstaller

```bash
helm uninstall langfuse -n langfuse
kubectl delete -f kube/langfuse/postgres.yaml
# Secrets générés gardés par le chart (resource-policy keep) + PVC : supprimés avec le ns
kubectl delete namespace langfuse
```

Retirer aussi l'Ingress `langfuse` de `ingress-dashboards.yaml` et la tuile de la home.
