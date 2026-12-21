# Homepage — portail / lanceur de dashboards

Page d'accueil ([gethomepage.dev](https://gethomepage.dev)) qui regroupe des tuiles
vers chaque backoffice. Exposée sur le **tailnet** :

```
https://home.<tailnet>.ts.net
```

Config **statique** dans la ConfigMap `homepage-config` (`services.yaml`). Les
`href` pointent vers les URLs Tailscale (`.ts.net`) pour que les liens fonctionnent
depuis un poste connecté au tailnet.

> Homepage n'a **pas d'auth** : l'accès est limité par Tailscale (ACL tailnet).
> Ne pas exposer publiquement sans reverse proxy + authentification.

## Prérequis

- Operator Tailscale + MagicDNS + HTTPS activés — voir [`../tailscale/README.md`](../tailscale/README.md).
- Ingress `home` dans [`../tailscale/ingress-dashboards.yaml`](../tailscale/ingress-dashboards.yaml).

## Déploiement

```bash
export KUBECONFIG=./talos/kubeconfig

kubectl apply -f kube/homepage/homepage.yaml
kubectl apply -f kube/tailscale/ingress-dashboards.yaml

kubectl -n homepage get pods,ingress
```

Adapter si ton tailnet diffère de `tailnet-xxxx` :

1. `HOMEPAGE_ALLOWED_HOSTS` dans `homepage.yaml` → `home.<ton-tailnet>.ts.net`
2. Tous les `href` dans `services.yaml` → `https://<service>.<ton-tailnet>.ts.net`

## Accès

```
https://home.tailnet-xxxx.ts.net
```

Premier accès : provision du cert Let's Encrypt par l'operator (30–60 s).

## Inventaire — à maintenir à jour

La home doit lister **toutes** les apps accessibles du cluster :

| Source | Groupe | Tuile |
|--------|--------|-------|
| Ingress Tailscale ([`../tailscale/ingress-dashboards.yaml`](../tailscale/ingress-dashboards.yaml)) | Monitoring / Infra / Apps | `href: https://<host>.tailnet-xxxx.ts.net` |
| Service `tailscale.com/expose` ([`../tailscale/expose-tcp.yaml`](../tailscale/expose-tcp.yaml)) | Accès TCP / SSH | pas de `href`, adresse `host:port` dans `description` |
| Route publique ([`../proxy/httproute.yaml`](../proxy/httproute.yaml)) | Apps | `href: https://<domaine>` |

Hors home (pas d'UI propre) : Loki, Tempo, Pyroscope (consultés via Grafana),
l'operator Tailscale, cert-manager, metrics-server.

**Règle PR** : toute PR qui ajoute / renomme / supprime une exposition (Ingress,
Service `tailscale.com/expose`, HTTPRoute) met à jour `services.yaml` dans la
**même PR** (cf. [`CLAUDE.md`](../../CLAUDE.md) et le template de PR). Contrôle rapide :

```bash
# Hosts exposés dans le repo…
grep -hE '^\s+- [a-z0-9-]+$' kube/tailscale/ingress-dashboards.yaml | sort -u
grep -h 'tailscale.com/hostname' kube/tailscale/expose-tcp.yaml | grep -v '^#'
# …à comparer avec les tuiles
grep -oE '[a-z0-9-]+\.tailnet-xxxx\.ts\.net' kube/homepage/homepage.yaml | sort -u

# Côté cluster (lecture seule)
kubectl get ingress -A -o wide
kubectl get svc -A -o jsonpath='{range .items[?(@.metadata.annotations.tailscale\.com/expose=="true")]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}'
```

## Ajouter une tuile

Éditer `services.yaml` dans la ConfigMap (montée en `subPath` : pas de rechargement
à chaud, d'où le restart), puis :

```bash
kubectl apply -f kube/homepage/homepage.yaml
kubectl -n homepage rollout restart deploy/homepage
```

Icônes : nom du fichier `dashboard-icons` (ex. `grafana.png`) ou `mdi-<nom>`.

## Dépannage

Erreur « host validation » dans les logs :

```bash
kubectl -n homepage logs deploy/homepage
```

Le host refusé doit être **exactement** celui listé dans `HOMEPAGE_ALLOWED_HOSTS`
(souvent `home.tailnet-xxxx.ts.net`, sans port).

Erreur `mkdir '/app/config/logs'` : ne pas monter toute la ConfigMap sur
`/app/config` (lecture seule). Utiliser des `subPath` par fichier + `emptyDir`
pour `logs` (déjà câblé dans `homepage.yaml`).
