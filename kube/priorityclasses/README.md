# priorityclasses — hiérarchie de survie des pods

Définit les **PriorityClass** du cluster : qui survit / qui est schedulé en
priorité quand les ressources manquent. Cluster-scoped (pas de namespace).

## Pourquoi

Deux mécanismes Kubernetes se combinent (à ne pas confondre) :

| Mécanisme | Niveau | Déclencheur | Effet |
|-----------|--------|-------------|-------|
| **PriorityClass + preemption** | scheduler / cluster | « plus de place pour scheduler un pod prioritaire » | évince (preempt) des pods moins prioritaires pour lui faire de la place |
| **QoS** (déduite de requests/limits) | kubelet / node | « ce node manque de RAM *maintenant* » | tue `BestEffort` → `Burstable` (au-delà des requests) → `Guaranteed` ; à QoS égale, la **priorité** départage |

La PriorityClass est le levier propre pour dire « ce service est plus important
que celui-là ». La QoS se règle, elle, dans chaque manifest via `requests/limits`.

## Hiérarchie

```
system-node-critical      2000001000   built-in K8s — vital node (CNI, kubelet…)
system-cluster-critical   2000000000   built-in K8s — vital cluster (CoreDNS…)
longhorn-critical         1000000000   shippé par le chart Longhorn
mongodb-critical               100000   ← défini ici : la base de données
devbox-critical                 50000   ← défini ici : la devbox (cœur du repo)
systems-important               10000   ← défini ici : workloads systems/* (redis, ollama, demo, postgres)
cluster-infra                    5000   ← défini ici : infra ops (monitoring, ntfy, tailscale)
(aucune classe = 0)                 0   homepage, mongo-express… — sacrifiés en premier
```

> **mongodb est volontairement SOUS `longhorn-critical`** : mongod dépend des
> volumes Longhorn. Le stockage doit survivre à la base, sinon on lui coupe le
> disque sous les pieds.

> **`devbox-critical` juste SOUS `mongodb-critical`** : la devbox est le poste de
> travail (sessions Claude Code, builds) — la perdre coûte du contexte, pas juste un
> redémarrage. Mais elle **dépend** de mongod (DB de dev) : l'inverse n'aurait pas
> de sens. Les autres apps `systems/*` (redis, ollama, demo) passent après.

> **`cluster-infra` est SOUS `systems-important`** : sur le homelab, ce sont les
> apps qu'on veut garder. Le monitoring et l'accès tailnet passent quand même
> **avant** le vrac jetable. Pour faire primer l'accès/les yeux sur les apps,
> remonter sa valeur entre `10000` et `50000`.

Pas de `globalDefault` : tout workload sans `priorityClassName` reste à `0`
(candidat à l'eviction en premier) — comportement voulu pour le jetable
(homepage, mongo-express).

## Qui utilise quoi

- `mongodb-critical` → `kube/systems/mongodb/mongodb.yaml` (override StatefulSet).
- `devbox-critical` → `kube/systems/devbox`.
- `systems-important` → `kube/systems/redis`, `kube/systems/app`,
  `kube/systems/ollama`, `kube/systems/n8n` (via post-renderer Helm : le chart
  n'expose pas `priorityClassName`). À poser sur chaque `Cluster` CloudNativePG (`spec.priorityClassName`, cf. `kube/cloudnative-pg/`).
- `cluster-infra` → values Helm de `kube/monitoring/` (kps : operator, Prometheus,
  Alertmanager, Grafana, kube-state-metrics, node-exporter ; Loki, Tempo, Alloy,
  Pyroscope), `kube/monitoring/ntfy-*.yaml`, l'opérateur `kube/cloudnative-pg/`, et l'operator `kube/tailscale/` (les proxies
  générés par l'operator ne sont PAS couverts : le chart ne l'expose pas).
- `longhorn-critical` / `system-*` → posées par leurs charts respectifs, rien à faire.
  **metrics-server** garde `system-cluster-critical` (défaut du chart) : c'est une
  APIService agrégée, la rétrograder casserait `kubectl top`/HPA sous pression.

## Déployer

> Depuis la racine du repo (`/home/ubuntu/talos`).

```bash
kubectl apply -f kube/priorityclasses/priorityclasses.yaml
```

Les workloads référençant ces classes doivent ensuite être (ré)appliqués pour
prendre le `priorityClassName` (cf. README de chaque dossier `systems/*`).

> ⚠️ À appliquer **avant** les `helm upgrade` de `kube/monitoring/` et `kube/tailscale/` :
> un pod qui référence une PriorityClass inexistante est **rejeté** à l'admission.

## Vérifier

```bash
kubectl get priorityclasses
# mongodb-critical (100000), devbox-critical (50000), systems-important (10000)
# et cluster-infra (5000)
# doivent apparaître.

# Quels pods portent quelle priorité :
kubectl get pods -A -o custom-columns=\
NS:.metadata.namespace,POD:.metadata.name,PRIO:.spec.priorityClassName | sort
```

## Désinstaller

```bash
# Retirer d'abord les références priorityClassName des workloads, sinon la
# suppression de la classe est refusée tant qu'un pod l'utilise.
kubectl delete -f kube/priorityclasses/priorityclasses.yaml
```
