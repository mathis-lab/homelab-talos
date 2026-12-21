# Connecteur Claude navigateur (Playwright)

Un **Chromium headless** dans le cluster, piloté depuis Claude par un serveur MCP distant :
**https://mcp-browser.mathis-garcia.fr/mcp**. Il ouvre les UIs web du cluster (Grafana, Longhorn,
OpenHands…) comme le ferait un humain : navigation, clics, formulaires, captures d'écran.

L'OAuth, la connexion Google, la liste d'accès et la route publique sont dans le Pomerium partagé
([`../mcp-auth`](../mcp-auth/README.md)). **Les UIs ne bougent pas** : elles restent sur le tailnet, le
navigateur les joint par leur **Service interne** (mêmes backends que les Ingress Tailscale).

```
Claude ─OAuth─▶ mcp-browser.mathis-garcia.fr ─▶ Pomerium (mcp-auth) ─▶ playwright-mcp ─HTTP─▶ <svc>.<ns>.svc.cluster.local
```

| Composant        | Image                                      | Rôle                                         |
| ---------------- | ------------------------------------------ | -------------------------------------------- |
| `playwright-mcp` | `mcr.microsoft.com/playwright/mcp:v0.0.83` | serveur MCP Playwright + Chromium headless   |

Namespace `mcp-browser`, aucun objet cluster-scoped, aucun droit Kubernetes (pas de jeton monté).

## URLs à donner à Claude

Le pod n'est **pas sur le tailnet** : les `*.tailnet-xxxx.ts.net` n'y résolvent pas. On utilise l'URL
interne (http, le TLS des `ts.net` est porté par les proxies Tailscale) :

| App (tailnet)                 | URL dans le navigateur                                                      |
| ----------------------------- | --------------------------------------------------------------------------- |
| home                          | `http://homepage.homepage.svc.cluster.local:3000`                           |
| grafana                       | `http://kps-grafana.monitoring.svc.cluster.local`                           |
| prometheus                    | `http://kps-kube-prometheus-stack-prometheus.monitoring.svc.cluster.local:9090` |
| alertmanager                  | `http://kps-kube-prometheus-stack-alertmanager.monitoring.svc.cluster.local:9093` |
| ntfy                          | `http://ntfy.monitoring.svc.cluster.local`                                  |
| longhorn                      | `http://longhorn-frontend.longhorn-system.svc.cluster.local`                |
| hubble                        | `http://hubble-ui.kube-system.svc.cluster.local`                            |
| mongo-express                 | `http://mongo-express.mongodb.svc.cluster.local:8081`                       |
| ollama                        | `http://ollama.ollama.svc.cluster.local:11434`                              |
| openhands                     | `http://openhands.openhands.svc.cluster.local:8000`                         |
| demo                          | `http://web.demo.svc.cluster.local`                                         |
| legidata (API + front)        | `http://legidata-api.legidata.svc.cluster.local`                            |
| portfolio (home)              | `http://home.portfolio.svc.cluster.local`                                   |
| apps de la devbox (SSH seul)  | `http://devbox.dev.svc.cluster.local:<port>`, ports 3000-3009, 5173-5179, 4000-4009 |

Les liens de la home pointent vers les `ts.net` : depuis le navigateur, ils ne mènent nulle part. Une
URL hors de cette liste échoue tout de suite (`--allowed-origins`) ; une redirection hors liste finit en
timeout (CNP).

**Devbox** : seules les plages **3000-3009**, **5173-5179** (Vite) et **4000-4009** (API) sont ouvertes (pas sshd),
soit jusqu'à 27 apps en parallèle. Les origines sont listées port par port dans `--allowed-origins` (la forme `:*` n'est pas
documentée pour v0.0.83) : changer une plage = CNP des deux côtés + origines. L'app doit écouter sur
`0.0.0.0` et accepter le Host `devbox.dev.svc.cluster.local` (détails dans
[`../systems/devbox/README.md`](../systems/devbox/README.md#voir-une-app-depuis-claude-navigateur-mcp)).
Ce que sert l'app part dans la conversation : du code tiers (`npm install`) qui afficherait des
consignes dans la page devient une **injection de prompt** possible. Le navigateur ne voit que ces
plages, pas le reste de la devbox ni ses identifiants.

**Logins** : profil en mémoire (`--isolated`), rien n'est gardé au redémarrage du pod. Grafana et Mongo
Express demandent leurs identifiants : les donner à Claude dans la conversation au besoin, en sachant
qu'ils partent chez Anthropic avec elle.

## Accès

- **Qui :** `admin@example.com` (`policy` de la route dans
  [`../mcp-auth/pomerium-config.yaml`](../mcp-auth/pomerium-config.yaml)).
- **Ce qu'on voit :** tout ce qu'affichent ces UIs, sans l'ACL Tailscale (Prometheus, Longhorn, Hubble
  n'ont pas d'auth propre). Longhorn et OpenHands sont **en écriture** dans leur UI (supprimer un volume,
  lancer l'agent) : le connecteur hérite de ce pouvoir. **Ce que la page affiche (snapshots, captures)
  part chez Anthropic avec la conversation.**
- **Outils coupés** dans Pomerium : `browser_run_code_unsafe` (JavaScript arbitraire dans le process Node du
  serveur, RCE dans le pod) et `browser_file_upload`. `browser_evaluate` (JS dans la page) reste permis.
- **Réseau** ([`networkpolicy.yaml`](./networkpolicy.yaml)) : n'accepte que Pomerium (8000) ; ne joint que le
  DNS et les UIs ci-dessus. **Pas d'internet, pas du LAN**, ni kube-apiserver, ni bases en TCP brut, ni les
  autres serveurs MCP. C'est la vraie frontière : Playwright MCP *n'en est pas une* (doc Microsoft).
- **Pod** : PSA `restricted`, non-root, FS racine en lecture seule, Chromium en `--no-sandbox` (le bac à
  sable de Chromium demande des user namespaces, refusés en `restricted` ; l'isolation est celle du pod).

### Ajouter une UI

1. Un bloc de sortie dans [`networkpolicy.yaml`](./networkpolicy.yaml) (labels + port du **pod**).
2. Son origine dans `--allowed-origins` de [`playwright-mcp.yaml`](./playwright-mcp.yaml), une ligne dans la
   table ci-dessus.
3. Si l'UI a sa propre CNP (ex. [`../systems/openhands/networkpolicy.yaml`](../systems/openhands/networkpolicy.yaml)) :
   y accepter `mcp-browser` / `app.kubernetes.io/name: playwright-mcp`. Si elle valide le `Host` (ex. la
   home, `HOMEPAGE_ALLOWED_HOSTS`) : y ajouter le nom interne.

## Prérequis (une fois)

[`../mcp-auth`](../mcp-auth/README.md) : DNS A `mcp-browser.mathis-garcia.fr` (même IP que `demo`),
listener `https-mcp-browser` et certificat, route Pomerium.

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/mcp-browser/namespace.yaml -f kube/mcp-browser/networkpolicy.yaml
kubectl apply -f kube/mcp-browser/playwright-mcp.yaml
kubectl -n mcp-browser rollout status deployment/playwright-mcp

# Côté UIs : OpenHands et la devbox acceptent le navigateur, la home accepte le Host interne
kubectl apply -f kube/systems/openhands/networkpolicy.yaml
kubectl apply -f kube/systems/devbox/networkpolicy.yaml
kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage
```

## Vérifier

```bash
kubectl -n mcp-browser get pods
kubectl -n mcp-browser logs deploy/playwright-mcp | tail
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-browser.mathis-garcia.fr/mcp   # 401
kubectl -n kube-system exec ds/cilium -- hubble observe --namespace mcp-browser --verdict DROPPED --last 50
```

Puis dans Claude : « ouvre http://longhorn-frontend.longhorn-system.svc.cluster.local et fais une capture
de l'état des volumes ».

| Symptôme | Piste |
|----------|-------|
| `Access to origin … is blocked` | origine hors `--allowed-origins` (URL `ts.net`, nom court, port oublié) |
| Navigation en timeout | CNP (bloc de sortie manquant, CNP propre à l'UI) : `hubble observe` ci-dessus |
| Home en 400 / « Host validation failed » | `HOMEPAGE_ALLOWED_HOSTS` sans le nom interne |
| Onglet qui crashe | `/dev/shm` ou limite mémoire (2 Gi) : `kubectl -n mcp-browser describe pod` (OOMKilled) |

## Désinstaller

Retirer la route `mcp-browser` de `../mcp-auth` (config, `httproute.yaml`, `networkpolicy.yaml`, listener
dans `../gateway/gateway.yaml`), l'entrée `mcp-browser` des CNP OpenHands et devbox et le Host interne de la home,
puis :

```bash
kubectl delete -f kube/mcp-browser/playwright-mcp.yaml
kubectl delete namespace mcp-browser
```
