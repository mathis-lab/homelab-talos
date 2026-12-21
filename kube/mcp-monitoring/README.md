# Connecteur Claude Grafana (lecture)

Le Grafana du cluster ([`../monitoring`](../monitoring/README.md) : Prometheus, Loki, Alertmanager) est
interrogeable depuis Claude par un serveur MCP distant : **https://mcp-monitoring.mathis-garcia.fr/mcp**.

L'OAuth, la connexion Google, la liste d'accès et la route publique sont dans le Pomerium partagé
([`../mcp-auth`](../mcp-auth/README.md)). **Grafana ne bouge pas** : il reste sur le tailnet
(`grafana.tailnet-xxxx.ts.net`).

```
Claude ─OAuth─▶ mcp-monitoring.mathis-garcia.fr ─▶ Pomerium (mcp-auth) ─▶ mcp-grafana ─SA Viewer─▶ kps-grafana (monitoring)
```

| Composant     | Image                       | Rôle                                                      |
| ------------- | --------------------------- | --------------------------------------------------------- |
| `mcp-grafana` | `grafana/mcp-grafana:2.0.2` | outils MCP en lecture seule vers Grafana (`kps-grafana`)  |

Namespace `mcp-monitoring`, aucun objet cluster-scoped.

## Accès

- **Qui :** `admin@example.com` (`policy` de la route dans
  [`../mcp-auth/pomerium-config.yaml`](../mcp-auth/pomerium-config.yaml)).
- **Ce qu'on voit :** tout ce que voit un Viewer : métriques, logs Loki de tous les namespaces, règles
  d'alerte et silences, dashboards. **Le contenu lu part chez Anthropic avec la conversation.**
- **Lecture seule :** `--disable-write` + `--enabled-tools=search,datasource,prometheus,loki,alerting,dashboard,navigation`
  + rôle Viewer du compte de service + `deny` Pomerium sur les outils d'écriture. Grafana est 100 %
  provisionné par les values : une écriture via l'agent serait perdue au prochain `helm upgrade`.
  Ni Tempo ni Pyroscope (ajouter `pyroscope` à `--enabled-tools` si besoin des profils).
- **Réseau** ([`networkpolicy.yaml`](./networkpolicy.yaml)) : n'accepte que Pomerium (8000), OpenHands
  (8000, voir ci-dessous) et le node sur `/healthz` ; ne joint que `kps-grafana:3000`.

### Depuis OpenHands

OpenHands tourne dans le cluster mais son client MCP ne sait pas faire l'OAuth des connecteurs Claude
(l'URL publique répond 401). Il joint donc le serveur **en direct**, sans Pomerium (donc hors du journal
Pomerium) — acceptable parce que le serveur est en lecture seule.

*Customize → MCP Servers → Add custom server* : type **SHTTP**, URL
`http://mcp-grafana.mcp-monitoring.svc.cluster.local:8000/mcp`, authentification **None**.

Prérequis : les deux CNP à jour (sortie côté OpenHands, entrée ici) :

```bash
kubectl apply -f kube/systems/openhands/networkpolicy.yaml -f kube/mcp-monitoring/networkpolicy.yaml
```

> Le MCP **kube** n'est volontairement **pas** ouvert à OpenHands : en écriture et sans authentification
> en interne, il serait utilisable par tout le code que l'agent exécute dans son pod (dépendances npm/pip
> comprises).

## Prérequis (une fois)

1. [`../mcp-auth`](../mcp-auth/README.md) : DNS `mcp-monitoring.mathis-garcia.fr`, listener, Pomerium.
2. **Compte de service Grafana** (admin, via le tailnet : *Administration → Users and access → Service
   accounts*) : `mcp-claude`, rôle **Viewer**, un jeton sans expiration (`glsa_…`, dans `secrets.txt`).

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/mcp-monitoring/namespace.yaml -f kube/mcp-monitoring/networkpolicy.yaml
kubectl -n mcp-monitoring create secret generic mcp-monitoring-grafana \
  --from-literal=grafana-token='glsa_CHANGER'
kubectl apply -f kube/mcp-monitoring/mcp-grafana.yaml
kubectl -n mcp-monitoring rollout status deployment/mcp-grafana
```

Rotation du jeton : recréer le Secret (`--dry-run=client -o yaml | kubectl apply -f -`) puis
`kubectl -n mcp-monitoring rollout restart deployment/mcp-grafana`.

## Vérifier

```bash
kubectl -n mcp-monitoring get pods
kubectl -n mcp-monitoring logs deploy/mcp-grafana | grep -iv security | grep -i error   # rien
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-monitoring.mathis-garcia.fr/mcp   # 401
```

Puis dans Claude : « quelles alertes sont actives ? », « pods redémarrés sur 24 h ».

## Désinstaller

Retirer la route `mcp-monitoring` de `../mcp-auth` (config, `httproute.yaml`, `networkpolicy.yaml`,
listener), puis :

```bash
kubectl delete -f kube/mcp-monitoring/mcp-grafana.yaml
kubectl delete namespace mcp-monitoring
```

Puis supprimer le compte de service `mcp-claude` dans Grafana.
