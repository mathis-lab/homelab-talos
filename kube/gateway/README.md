# Gateway API (via Cilium) sur Talos

Routage du trafic entrant (north-south) pour le cluster Talos via **Gateway API**,
implémenté nativement par **Cilium** — pas d'ingress controller dédié.

## Pourquoi Gateway API et pas ingress-nginx ?

`ingress-nginx` est **en fin de vie** : maintenance best-effort arrêtée en
**mars 2026**, puis plus aucune release, bugfix ni correctif de sécurité
([annonce officielle](https://kubernetes.io/blog/2025/11/11/ingress-nginx-retirement/)).
Le SIG Network recommande de migrer vers **Gateway API**, le successeur moderne
d'Ingress. Comme Cilium (déjà notre CNI) implémente Gateway API, on l'utilise
directement : zéro composant supplémentaire, et zéro logiciel EOL.

Exposition bare-metal : **mode host network** de Cilium (l'Envoy du Gateway
bind les ports directement sur chaque node). Pas besoin de LoadBalancer cloud,
et ça scale tout seul de 1 à 3 nodes (chaque node sert le trafic).

Les réglages Helm correspondants sont dans
[`../cilium/cilium-values.yaml`](../cilium/cilium-values.yaml) (bloc `gatewayAPI`).

## Pourquoi passer d'Ingress à HTTPRoute ?

`Ingress` et `HTTPRoute` répondent au même besoin (router le trafic externe vers
des Services), mais ce sont deux APIs différentes :

- **Ingress = API figée + annotations propriétaires.** La spec Ingress est
  minimale : tout ce qui dépasse le routing host/path (TLS avancé, timeouts,
  tailles de body, réécritures, CORS...) passe par des **annotations** propres à
  chaque controller (`nginx.ingress.kubernetes.io/...`). Résultat : config non
  portable, et c'est précisément cette surface d'annotations (ex. `snippets`)
  qui a créé la dette technique / les CVE ayant mené au **retrait d'ingress-nginx**.

- **Gateway API = API riche, typée et standard.** Les besoins courants sont des
  **champs natifs** du schéma (TLS, `timeouts`, redirections, filtres, splitting
  de trafic...), validés par le serveur d'API et **portables** entre
  implémentations (Cilium, Envoy Gateway, Istio, NGINX Gateway Fabric...).

- **Séparation des rôles.** Le `Gateway` (qui écoute, quels ports, quel TLS) est
  géré comme de l'infra, par exemple par l'admin cluster ; les `HTTPRoute` (le
  routing applicatif) sont gérés par chaque équipe/app, éventuellement dans leur
  propre namespace. Avec Ingress, tout est mélangé dans un seul objet.

- **Direction officielle du projet.** Gateway API est **GA** et présenté par
  Kubernetes comme **le successeur d'Ingress** ; c'est l'API recommandée pour
  tout nouveau déploiement.

En pratique, ici : un `Ingress` + ses annotations nginx devient un `Gateway`
(TLS/écoute) + un ou plusieurs `HTTPRoute` (host/path/timeouts/redirections).
Voir le tableau de correspondance en section 3.

---

## 1. Prérequis

- **CRDs Gateway API + Cilium avec `gatewayAPI.enabled`** : l'installation des
  CRDs (v1.6.3) **avant Cilium** et l'install de Cilium sont décrites dans
  [`../cilium/README.md`](../cilium/README.md) (étapes 2 et 3). C'est là que
  l'ordre d'install est garanti.
- `kubeProxyReplacement=true` (déjà le cas) et `l7Proxy=true` (défaut).
- **cert-manager** installé avec le support Gateway API + ClusterIssuers
  appliqués (voir [`../cert-manager`](../cert-manager)).

### Vérifier que la base est prête

```bash
export KUBECONFIG=./talos/kubeconfig

kubectl get gatewayclass            # "cilium" doit être Accepted
kubectl get crd | grep gateway.networking.k8s.io
```

---

## 2. Créer le Gateway (+ redirection HTTP->HTTPS)

[`gateway.yaml`](./gateway.yaml) déclare un Gateway avec un listener HTTP/80 et
des listeners HTTPS/443 par hostname (TLS via cert-manager) : `https-demo`, puis
`https-auth` / `https-mcp-*` réservés au namespace `mcp-auth` (connecteurs Claude,
[`../mcp-auth`](../mcp-auth/README.md)). [`https-redirect.yaml`](./https-redirect.yaml)
ajoute la redirection globale HTTP->HTTPS (équivalent du `ssl-redirect` de nginx).

> Prérequis TLS : **cert-manager** installé avec le support Gateway API et les
> ClusterIssuers appliqués (voir `../cert-manager`).

```bash
kubectl apply -f ./kube/gateway/gateway.yaml
kubectl apply -f ./kube/gateway/https-redirect.yaml
kubectl get gateway -A
```

> En host network, le Gateway bind 80/443 sur l'IP de chaque node
> (mono-node aujourd'hui : 192.168.1.26). Pas de Service LoadBalancer requis.

### IPv6

Le cluster est dual-stack ([`talos/README.md`](../../talos/README.md) § Dual-stack IPv6) :
avec `ipv6.enabled` dans Cilium, l'Envoy en host network écoute sur `0.0.0.0` **et** `::`
(80/443). Sans ça, il n'écoute qu'en IPv4 et un enregistrement AAAA ne mène nulle part.

Pour rendre un nom public joignable en IPv6, **dans cet ordre** :

1. **Vérifier que le Gateway répond en IPv6** depuis le LAN :
   `curl -6 -kI --resolve demo.mathis-garcia.fr:443:[<IPv6 du node>] https://demo.mathis-garcia.fr/`
   (IPv6 du node : `talosctl -n 192.168.1.26 get addresses | grep enp42s0`, l'adresse `2a02:…`
   — celle **du node**, ni celle d'un PC ni celle de la box).
2. **Box** : pas de NAT ni de redirection de port en IPv6, mais le pare-feu IPv6 entrant
   bloque par défaut. Autoriser **TCP 80 + 443 vers l'IPv6 du node uniquement** (pas tout le LAN).
3. **DNS OVH** : un `AAAA` par nom public (demo, auth, mcp-*) vers cette IPv6, en plus du `A`.
   ⚠️ En dernier : Let's Encrypt (HTTP-01) **préfère l'IPv6** dès qu'un AAAA existe, un AAAA
   qui pointe vers un port fermé fait échouer les renouvellements.
4. Vérifier depuis l'extérieur (4G, ou un testeur IPv6 en ligne) puis
   `kubectl get certificate -A` après le prochain renouvellement.

> L'IPv6 globale vient du SLAAC de la box : si le FAI change le préfixe délégué, mettre à
> jour les AAAA (et la règle de pare-feu de la box).

---

## 3. Router une application (HTTPRoute)

Exemple complet dans [`example-httproute.yaml`](./example-httproute.yaml) :
c'est la traduction d'un ancien `Deployment` + `Ingress` nginx (2 hosts TLS,
routes `/` et `/nayax`, timeouts 300s).

```bash
kubectl apply -f example-httproute.yaml

# Test (mono-node, une fois le DNS / cert en place)
curl -kIL -H 'Host: demo.mathis-garcia.fr' https://192.168.1.26/
```

### Correspondance Ingress nginx -> Gateway API

| Ingress nginx | Gateway API / Cilium |
| --- | --- |
| `kubernetes.io/ingress.class: nginx` | `gatewayClassName: cilium` (sur le Gateway) |
| `spec.tls` + `secretName` | listener `HTTPS` + `tls.certificateRefs` (sur le Gateway) |
| `cert-manager.io/cluster-issuer` | même annotation, mais posée sur le **Gateway** |
| `rules[].host` | `HTTPRoute.spec.hostnames` |
| `paths[].path` + `pathType` | `rules[].matches[].path` |
| `backend.service` | `rules[].backendRefs` |
| `proxy-connect/-send/-read-timeout` | `rules[].timeouts.request` / `backendRequest` |
| `proxy-body-size: '0'` | pas d'équivalent standard (Envoy n'impose pas la limite nginx ; voir note plus bas) |

---

## 4. Passage de 1 à 3 nodes

Le mode host network du Gateway s'appuie sur l'agent Cilium (DaemonSet), donc :

1. Joindre node-02 / node-03 (config Talos habituelle).
2. **Rien à faire côté Gateway** : chaque nouveau node bind automatiquement les
   ports du Gateway et sert le trafic.
3. Accès « unique » à plusieurs nodes : mettre un round-robin DNS sur les IPs
   des nodes, ou une VIP (keepalived). Alternative plus tard : repasser le
   Gateway en Service `LoadBalancer` via Cilium LB-IPAM + L2 announcements
   (désactiver `gatewayAPI.hostNetwork.enabled` et activer `l2announcements`).

---

## 5. Notes

- **TLS / cert-manager** : `gateway.yaml` porte déjà 2 listeners HTTPS et
  l'annotation `cert-manager.io/cluster-issuer: letsencrypt-prod`. cert-manager
  doit être installé **avec le support Gateway API activé** (flag
  `--enable-gateway-api` sur le controller). Les 2 listeners pointant vers le
  même Secret `letsencrypt-api`, cert-manager émet un seul certificat multi-SAN.
- **proxy-body-size** : `'0'` (illimité) dans l'ancien Ingress. Pas de champ
  Gateway API standard ; Cilium/Envoy n'applique pas la limite ~1 Mo de nginx,
  donc le défaut équivaut déjà à "illimité". Pour une limite explicite, passer
  par un `CiliumClusterwideEnvoyConfig`.
- **Redirection HTTP -> HTTPS** : fournie par [`https-redirect.yaml`](./https-redirect.yaml)
  (HTTPRoute + filter `RequestRedirect` `scheme: https`, status 301) attachée au
  listener HTTP/80. N'empêche pas les challenges ACME HTTP-01 (chemin plus
  spécifique, donc prioritaire).
- Pour binder 80/443 en host network, Envoy a la capability `NET_BIND_SERVICE`
  (déjà réglé dans les values Cilium).
