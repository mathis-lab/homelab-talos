# Status — dashboard one-page du cluster

Page web maison qui montre **l'état du cluster en un coup d'œil** : santé globale,
nodes, capacité, pods, workloads, stockage Longhorn, réseau, certificats, events
Warning. Grafana reste l'outil d'investigation ; ici, c'est la vue « tout va bien ? ».

```
https://status.tailnet-xxxx.ts.net        (tailnet uniquement, tag:k8s → admins)
```

| Fichier | Rôle |
|---------|------|
| [`app/`](app/) | code : backend **Go** + front **Preact / uPlot** (TypeScript, Vite), `Dockerfile` |
| [`status.yaml`](status.yaml) | Namespace (PSA `restricted`), ServiceAccount + ClusterRole **lecture seule**, Deployment, Service |
| [`networkpolicy.yaml`](networkpolicy.yaml) | CNP : entrée proxy Tailscale + sondes ; sortie DNS, API server, Prometheus |
| [`../../../.github/workflows-desactives/kube-deploy.yml`](../../../.github/workflows-desactives/kube-deploy.yml) | build de l'image → `ghcr.io/mathis-lab/talos-status:sha-<commit>` puis déploiement, au merge ([`../README.md`](../README.md)) |
| Ingress `status` | [`../../tailscale/ingress-dashboards.yaml`](../../tailscale/ingress-dashboards.yaml) |

## Fonctionnement

```
navigateur ──(tailnet)──▶ proxy Tailscale ──▶ status:8080
                                                │  GET /api/summary   (JSON de toute la page)
                                                │  GET /api/series?range=1h|24h  (sparklines)
                                                │  /  (front embarqué dans le binaire)
                                                ├──▶ Prometheus kps :9090  (requêtes en liste blanche)
                                                └──▶ kube-apiserver :6443  (informers : LIST puis WATCH)
```

- **Un seul binaire Go** (~29 Mo, image distroless ~31 Mo), le build Vite est embarqué
  avec `go:embed`.
- **Cache serveur** : une collecte toutes les `REFRESH` (10 s) quel que soit le nombre
  d'onglets ouverts ; les courbes sont recalculées au plus une fois par minute. Le front
  interroge `/api/summary` toutes les 15 s.
- **Le navigateur n'envoie jamais de PromQL** : les requêtes sont des constantes dans
  [`app/internal/collect/queries.go`](app/internal/collect/queries.go).
- **Kubernetes via informers** (client-go) : copie locale des nodes, pods, workloads et
  events Warning, mise à jour en continu par WATCH — pas de LIST à chaque
  rafraîchissement.
- **Dégradation propre** : si une source tombe, les autres sections restent affichées
  et le bandeau passe en « À surveiller » avec la liste des erreurs.

### Bandeau de santé

Le pire de : alertes Prometheus `firing` (`critical` → rouge, `warning` → orange ;
`Watchdog` / `InfoInhibitor` ignorées), node NotReady (rouge), volume Longhorn `faulted`
(rouge) / `degraded` (orange), disque Longhorn ≥ 85 % / 95 %, conteneur bloqué
(CrashLoopBackOff, ImagePullBackOff…) ou OOMKilled < 24 h, workload pas prêt,
certificat à < 21 j / < 7 j de l'expiration, source de données injoignable. Les seuils
sont dans [`app/internal/collect/health.go`](app/internal/collect/health.go).

> Volumes Longhorn `unknown` = **détachés** (ex. réplicas MongoDB 1 et 2 à l'arrêt) :
> affichés en gris, sans dégrader le bandeau.

## Prérequis

- **monitoring** (kps) : Prometheus + node-exporter + kube-state-metrics, ServiceMonitors
  Longhorn et cert-manager ([`../../monitoring/`](../../monitoring/README.md)). Sans
  eux, les sections concernées sont vides, le reste fonctionne.
- **Tailscale operator** (Ingress) et **Cilium** (CNP).
- L'**image** buildée sur ghcr : automatique au merge sur `main` (workflow
  `kube-deploy`, tag `sha-<commit>` du dernier commit touchant `app/`).

## Déployer

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl config current-context   # vérifier la cible

# 1) Namespace, RBAC, Deployment, Service + CNP
kube/systems/deploy.sh apply status     # status.yaml (+ RBAC cluster-wide) + CNP, tag d'image figé

# 2) Pull de l'image ghcr PRIVÉE (HORS git) — même PAT read:packages que la devbox.
#    Le plus simple : recopier le secret de la devbox (le PAT ne passe ni par le terminal ni par le disque)
kubectl -n status create secret generic ghcr-pull --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=<(kubectl -n dev get secret ghcr-pull \
    -o go-template='{{index .data ".dockerconfigjson" | base64decode}}')
#    Sinon, à partir du PAT :
# kubectl -n status create secret docker-registry ghcr-pull \
#   --docker-server=ghcr.io --docker-username='<user GitHub>' --docker-password='<PAT read:packages>'
#   (le pod reste en ImagePullBackOff tant que le secret manque, puis repart tout seul)

# 3) Exposition tailnet + tuile sur la home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage
```

Nouvelle image : rien à faire, un merge qui touche `app/` construit `sha-<commit>` et la CI
déploie ce tag (le Deployment change → rollout). Jamais de `latest`.

Rollback : revert du commit fautif dans `app/` puis merge (nouveau tag, déployé par la CI).

## Vérifier

```bash
kubectl -n status get pods,svc,ingress
kubectl -n status logs deploy/status            # {"msg":"démarrage", ...} sans erreur ensuite
```

Puis ouvrir `https://status.tailnet-xxxx.ts.net` (cert Let's Encrypt au premier accès :
30–60 s). Le pied du bandeau liste les sources en erreur s'il y en a.

Le RBAC est bien en lecture seule :

```bash
kubectl auth can-i list pods   --as=system:serviceaccount:status:status -A   # yes
kubectl auth can-i get secrets --as=system:serviceaccount:status:status -A   # no
kubectl auth can-i delete pods --as=system:serviceaccount:status:status -A   # no
```

Flux bloqué inattendu → Hubble :
`kubectl -n kube-system exec ds/cilium -- hubble observe --namespace status --verdict DROPPED --last 50`

## Développer en local

```bash
cd kube/systems/status/app
# Prometheus du cluster sur localhost:9090 (tailnet : https://prometheus.tailnet-xxxx.ts.net marche aussi)
go run . -kubeconfig ../../../../talos/kubeconfig -prometheus https://prometheus.tailnet-xxxx.ts.net
# Front avec rechargement à chaud (proxy /api → :8080) :
cd web && npm install && npm run dev
go test ./...                  # tests du calcul de santé et des helpers
```

Ajouter une métrique : une constante PromQL dans `queries.go`, un champ dans
`types.go` (et son miroir dans `web/src/types.ts`), le remplissage dans `fromprom.go`,
l'affichage dans `web/src/sections.tsx`. Tester la requête dans Prometheus d'abord.

## Dépannage

| Symptôme | Cause probable |
|----------|----------------|
| `ImagePullBackOff` | Secret `ghcr-pull` absent du ns `status`, PAT expiré, ou image jamais buildée (job `images` du workflow `kube-deploy`) |
| Pod qui redémarre, log « cache Kubernetes non synchronisé » | CNP vers l'API server (6443) ou ClusterRole/Binding non appliqués |
| Bandeau « données partielles » + « Prometheus … » | Prometheus down, ou CNP vers `monitoring` |
| Section Stockage / Certificats vide | ServiceMonitor Longhorn / cert-manager absent (cf. monitoring) |
| 502 sur l'URL tailnet | Pod pas `Ready` (`/readyz` attend le cache + la première collecte) |

## Désinstaller

```bash
kubectl delete ingress -n status status
kubectl delete -f kube/systems/status/networkpolicy.yaml -f kube/systems/status/status.yaml
```

Puis retirer l'Ingress de `ingress-dashboards.yaml` et la tuile de `homepage.yaml`
(même PR), et supprimer le device `status` dans la console Tailscale (Machines).
