# Redis — cache / pub-sub (single-instance)

Redis pour les apps du cluster et le **dev** (devbox, PC via le tailnet),
dimensionné homelab.

- [`redis.yaml`](./redis.yaml) : Namespace `redis`, ConfigMap (`redis.conf`),
  StatefulSet (Redis + exporter Prometheus en sidecar), Services, ServiceMonitor.
- Exposition **tailnet** (TCP/L4) : Service `redis-ext` dans
  [`../../tailscale/expose-tcp.yaml`](../../tailscale/expose-tcp.yaml) →
  `redis.<tailnet>.ts.net:6379`. **Aucune** autre exposition.

| Choix | Pourquoi |
| ----- | -------- |
| Single-instance (pas de Sentinel/cluster) | Cache + bus reconstructibles ; un reschedule (secondes) est absorbé par les retries clients |
| Image officielle `redis:8.10.2-alpine` | Bitnami figé en `bitnamilegacy` (cf. `lesson.md` #1) ; tag épinglé |
| AOF `everysec`, pas de RDB | Redémarrage « à chaud » sans double fork de dump |
| `maxmemory 768mb` + `volatile-lru`, conteneur 128Mi request / 1Gi limit | 75 % de la limite (marge fork AOF) ; n'évince que les clés à TTL |
| `requirepass` depuis un Secret | Le mot de passe n'est jamais dans la ConfigMap ni dans git |
| Pas de TLS | Hors cluster, seul le tailnet (WireGuard) y mène |

## Prérequis

- **Longhorn** (PVC `data-redis-0`, 4Gi) et **priorityclasses** (`systems-important`).
- **kube-prometheus-stack** pour la CRD `ServiceMonitor` (sinon retirer ce document).
- **Operator Tailscale** + ACL `tcp:6379` vers `tag:k8s-systems`
  ([`../../tailscale/acl-policy.jsonc`](../../tailscale/acl-policy.jsonc)).

## Déployer

```bash
export KUBECONFIG=./talos/kubeconfig

kubectl create namespace redis --dry-run=client -o yaml | kubectl apply -f -
# Mot de passe (HORS git). Hex = URL-safe (il finit dans des URIs redis://).
kubectl -n redis create secret generic redis-password \
  --from-literal=password="$(openssl rand -hex 24)"

kubectl apply -f kube/systems/redis/redis.yaml
kubectl -n redis rollout status statefulset/redis

# Exposition tailnet (Service redis-ext) — contient aussi devbox + MongoDB
kubectl apply -f kube/tailscale/expose-tcp.yaml
```

## Vérifier

```bash
kubectl -n redis get pods,svc,pvc        # redis-0 2/2 Running
REDIS_PASSWORD=$(kubectl -n redis get secret redis-password -o jsonpath='{.data.password}' | base64 -d)

# In-cluster
kubectl -n redis exec redis-0 -c redis -- \
  sh -c 'redis-cli -a "$REDIS_PASSWORD" --no-auth-warning info server | head -5'

# Depuis le PC (membre du tailnet)
redis-cli -h redis.<tailnet>.ts.net -a "$REDIS_PASSWORD" --no-auth-warning ping   # PONG

# Métriques (cible "redis" UP dans Prometheus, dashboard « Redis » dans Grafana)
kubectl -n redis get servicemonitor redis
```

URIs :

- in-cluster : `redis://:<mdp>@redis.redis.svc.cluster.local:6379/0`
- tailnet : `redis://:<mdp>@redis.<tailnet>.ts.net:6379/0`

> Le warning `Memory overcommit must be enabled!` au démarrage concerne le **node**
> (`vm.overcommit_memory=1`). Sans lui, le fork du rewrite AOF peut échouer sous
> pression mémoire. Optionnel sur le homelab (dataset petit) ; si besoin, sysctl dans
> `talos/patches/common.yaml` (`machine.sysctls`) — changement node-wide.

## Désinstaller

```bash
kubectl -n redis delete svc redis-ext      # device tailnet
kubectl delete -f kube/systems/redis/redis.yaml
kubectl -n redis delete pvc data-redis-0   # ⚠️ données (cache) perdues
kubectl delete namespace redis
```
