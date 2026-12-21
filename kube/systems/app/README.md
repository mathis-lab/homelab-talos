# App de test (réseau + TLS)

nginx ultra simple (page HTML servie depuis un ConfigMap) pour valider la chaîne
**Cilium (réseau) + Gateway API + cert-manager (TLS)**.

- [`app.yaml`](./app.yaml) : Namespace `demo`, ConfigMap (HTML), Deployment, Service `web`.
- [`httproute.yaml`](./httproute.yaml) : `demo.mathis-garcia.fr` → `web.demo:80`,
  attachée au seul listener `https-demo` (HTTP/80 → redirection HTTPS globale).
- Le listener HTTPS (Secret `demo-homelab-tls`) est dans
  [`../../gateway/gateway.yaml`](../../gateway/gateway.yaml).

> Chaîne publique : Internet → Gateway Cilium (TLS) → HTTPRoute `demo/web` → `web`.
> **Aucune authentification** : la page est publique. Ne servir ici que du
> contenu statique sans donnée sensible (pas de formulaire, pas d'API, pas de
> backend). Pour remettre une protection : basic auth via un proxy nginx
> (supprimé en 2026-10, cf. historique git `kube/proxy/`) ou derrière Pomerium
> ([`../../mcp-auth`](../../mcp-auth/README.md)).

> C'est la **seule** app exposée sur Internet du homelab hors connecteurs MCP (tout
> le reste : tailnet uniquement, cf. [`../../README.md`](../../README.md) § Exposition).

> **DNS** : enregistrement A `demo.mathis-garcia.fr` → IP du node (192.168.1.26)
> pour le challenge ACME HTTP-01 et l'accès public.

---

## Déployer

```bash
export KUBECONFIG=./talos/kubeconfig

kubectl apply -f kube/gateway/gateway.yaml
kubectl apply -f kube/systems/app/app.yaml
kubectl apply -f kube/systems/app/httproute.yaml

kubectl -n demo get pods,svc,httproute
```

### Migration depuis l'ancien proxy basic auth (cluster existant, 2026-10)

À faire **une fois**. La nouvelle route est appliquée d'abord ; tant que l'ancienne
`proxy/proxy` (plus ancienne) existe, elle reste prioritaire sur le même hostname —
la bascule a lieu à la suppression du namespace `proxy`.

```bash
kubectl apply -f kube/systems/app/httproute.yaml
kubectl -n demo get httproute web -o jsonpath='{.status.parents[0].conditions}'   # Accepted=True
kubectl delete namespace proxy     # route proxy/proxy + nginx + Secret proxy-htpasswd
```

---

## Tester

Réseau pur (sans dépendre du DNS/cert), depuis le LAN :

```bash
# Page « It works » sans identifiants -> 200
curl -k --resolve demo.mathis-garcia.fr:443:192.168.1.26 https://demo.mathis-garcia.fr/

# HTTP -> 301 vers HTTPS
curl -I --resolve demo.mathis-garcia.fr:80:192.168.1.26 http://demo.mathis-garcia.fr/
```

TLS (cert-manager) :

```bash
kubectl -n kube-system get certificate demo-homelab-tls   # Ready=True attendu
```

---

## Nettoyer

```bash
kubectl delete -f kube/systems/app/httproute.yaml -f kube/systems/app/app.yaml
# + retirer le listener https-demo de ../../gateway/gateway.yaml, puis le réappliquer.
kubectl -n kube-system delete certificate demo-homelab-tls 2>/dev/null
```
