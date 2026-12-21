# Tailscale — accès privé au homelab (dashboards + kubectl)

[Tailscale](https://tailscale.com/) = **WireGuard** + gestion d'identité + NAT traversal.
Modernise le VPN perso (pfSense/OpenVPN) sans gérer certs/concentrateurs à la main.

Objectif : **Tailscale est l'accès à tout le cluster** — seuls la demo (Gateway, sans
auth, cf. [`../systems/app`](../systems/app/README.md)) et les connecteurs MCP (Pomerium) restent publics.
Dashboards en HTTPS sur le tailnet (`https://grafana.<tailnet>.ts.net`), TCP brut
(SSH devbox, MongoDB, Redis) via des proxies L4, et **kubectl multi-user** via l'API
server proxy de l'operator (identité tailnet → RBAC Kubernetes).

> Les autres expositions (NodePorts LAN MongoDB / SSH devbox, devbox-proxy) ont été
> **retirées** (2026-10) : procédure dans [`../README.md`](../README.md) § Exposition.

---

## Budget (plan gratuit)

Grille à jour (refonte avril 2026, vérifier [pricing Tailscale](https://tailscale.com/pricing)) :


| Inclus gratuit                          | Limite                                                              |
| --------------------------------------- | ------------------------------------------------------------------- |
| **6 utilisateurs**                      | suffisant petite équipe                                             |
| Appareils illimités / user              | —                                                                   |
| **50 ressources taguées**               | largement OK pour quelques Ingress                                  |
| **1 000 min/mois** ressources éphémères | pods/proxies courts (CI) — pas un souci pour dashboards persistants |


**0 €** pour ton usage actuel. Payant si > 6 users, SSO/SCIM entreprise, audit avancé, ou **Tailscale SSH** (tier Premium).

Alternative self-hosted du control plane : [Headscale](https://github.com/juanfont/headscale) (gratuit, tu opères).

---

## Architecture

```
Membre tailnet (laptop)
  ├─ https://home.<tailnet>.ts.net           → Homepage
  ├─ https://grafana.<tailnet>.ts.net        → Grafana
  ├─ https://prometheus.<tailnet>.ts.net     → Prometheus UI
  ├─ https://alertmanager.<tailnet>.ts.net   → Alertmanager UI
  ├─ https://hubble.<tailnet>.ts.net         → Hubble UI (Cilium)
  ├─ https://longhorn.<tailnet>.ts.net       → Longhorn UI
  ├─ https://mongo-express.<tailnet>.ts.net  → UI MongoDB
  ├─ https://ollama.<tailnet>.ts.net         → Ollama API (si déployé)
  ├─ ssh dev@devbox.<tailnet>.ts.net         → devbox (proxy L4, tag:k8s-devbox)
  ├─ mongodb-0.<tailnet>.ts.net:27017        → MongoDB (proxy L4, TLS + split-horizon)
  ├─ redis.<tailnet>.ts.net:6379             → Redis (proxy L4)
  └─ kubectl (tailscale configure kubeconfig)
        └─ API server proxy (operator, mode auth)
              └─ impersonation identité tailnet → RBAC K8s
```

**Deux briques distinctes** (ne pas confondre) :


| Brique                  | Rôle                                                            |
| ----------------------- | --------------------------------------------------------------- |
| **Ingress `tailscale`** | Exposer une app web en HTTPS privé (.ts.net, cert LE)           |
| **API server proxy**    | `kubectl` sans apiserver public ni kubeconfig cert longue durée |


Le contrôle d'accès réseau = **ACL/grants tailnet**. Le contrôle kubectl = **RBAC Kubernetes** (+ grants tailnet pour l'impersonation).

---

## Prérequis cluster

### Cilium + operator Tailscale

Tu utilises Cilium en **kube-proxy replacement** avec **socket LB désactivé**
(`bpf-lb-sock=false`, défaut du chart). Dans cette config, le trafic
pod→ClusterIP passe déjà par le datapath eBPF — **aucune modif Cilium requise**
pour l'operator Tailscale.

> Si un jour tu actives `socketLB.enabled: true` (perf), ajoute **en même temps**
> `socketLB.hostNamespaceOnly: true` (requis Tailscale). Voir commentaire dans
> `kube/cilium/cilium-values.yaml`. Tester les proxies tailnet après.

### HTTPS + MagicDNS sur le tailnet

Admin console → **DNS** :

- MagicDNS : **activé** ✅ (tu l'as)
- **HTTPS : activé** ⚠️ **OBLIGATOIRE** — sans ça les Ingress tailscale ne servent rien

> Symptôme si HTTPS manque (confirmé sur ton cluster) :
> ```
> kubectl describe ingress -n monitoring grafana
> Warning  HTTPSNotEnabled  tailscale-operator  HTTPS is not enabled on the tailnet; ingress may not work
> ```
> Logs proxy : `connection refused` sur `127.0.0.1:443`

**Activer HTTPS** : DNS → section **HTTPS certificates** → **Enable HTTPS** → Save.

Puis redémarrer les proxies Ingress :

```bash
kubectl -n tailscale delete pod -l tailscale.com/parent-resource-type=ingress
# ou : kubectl -n tailscale rollout restart statefulset --all
```

Attendre 1–2 min, puis retester `https://grafana.tailnet-xxxx.ts.net` (1er hit = provision cert LE, peut être lent).

> L'accès par **IP Tailscale** (`100.86.62.39`) ne marche pas : l'Ingress tailscale
> écoute en **HTTPS sur le hostname MagicDNS** (SNI `grafana`), pas sur l'IP brute.

---

## Policy tailnet : depuis le repo, par `acl.sh`

[`acl-policy.jsonc`](acl-policy.jsonc) est **la** policy du tailnet. On ne la colle plus dans la console : le
PC admin la pousse par l'API avec [`acl.sh`](acl.sh) (pas de CI : la policy ouvre tout le tailnet).

```bash
export TS_OAUTH_ID=… TS_OAUTH_SECRET=…      # secrets.txt (client OAuth, scope policy_file seul)
kube/tailscale/acl.sh diff                  # en ligne ↔ repo : à présenter (règle n°1)
kube/tailscale/acl.sh test                  # validation par l'API, rien d'appliqué
kube/tailscale/acl.sh apply                 # après validation : pousse le fichier tel quel
```

- **Prérequis (une fois)** : admin console → **Settings → Trust credentials → Add credential → OAuth** :
  scope **Policy File** en *Write*, rien d'autre, sans tag. Noter Client ID / Secret dans `secrets.txt`.
- `apply` lit l'ETag de la policy en ligne au début du run et l'envoie en `If-Match` : une modif console faite
  entre-temps donne un `412`, rien n'est écrasé. Une modif console plus ancienne apparaît dans `diff` : la
  reporter dans le fichier (ou l'écraser en connaissance de cause).
- Recommandé : admin console → **Access controls → Policy file management → bloquer les modifications dans la
  console**, pour que le repo reste la seule source.

## Étape 1 — Console Tailscale (avant le cluster)

### Tags ACL

Admin console → **Access controls** :

```jsonc
"tagOwners": {
  "tag:k8s-operator": [],
  "tag:k8s": ["tag:k8s-operator"],          // proxies INFRA → admins only
  "tag:k8s-systems": ["tag:k8s-operator"],  // proxies ns systems → admins + users
  "tag:k8s-devbox": ["tag:k8s-operator"],   // SSH devbox → admins only
  "tag:ollama-pc": ["group:homelab-admins"] // Ollama du PC (hors cluster)
}
```

Trois tags pour les proxies, afin de cloisonner les users (les grants filtrent par
**tag**, pas par namespace) :

- `tag:k8s` = dashboards **infra** (Grafana, Prometheus, Alertmanager, ntfy, Longhorn,
  Hubble, Homepage) → réservés aux **admins**.
- `tag:k8s-systems` = exposes des ns **systems** (`ollama`, `mongodb`, `redis`) →
  ouverts aux **admins + users**. Posé via l'annotation `tailscale.com/tags` sur les
  Ingress/Services concernés (`ingress-dashboards.yaml`, `expose-tcp.yaml`).
- `tag:k8s-devbox` = SSH de la **devbox** → **admins only** (elle porte tes
  identifiants : token Claude, agent SSH forwardé).

- `tag:ollama-pc` = **Ollama du PC** (GPU, repo `ollama-lab`, conteneur Tailscale en
  sidecar → `https://ollama-pc.<tailnet>.ts.net`). Nœud **hors cluster**, donc owner =
  `group:homelab-admins` (et non `tag:k8s-operator`). Joignable en `tcp:443` par admins,
  users et `tag:k8s-systems` (proxy egress des pods). Auth key : voir ci-dessous.

- `tag:ci` = nœuds **éphémères** des GitHub Actions de **tous** les repos (ce repo, legidata…),
  identité fédérée OIDC, owner `group:homelab-admins`. **Un seul tag de CI**, même pour des
  repos différents. Un seul grant : `tcp:443` vers l'API server proxy, impersonné dans les
  groupes de déploiement bornés (`legidata-deployers` → ns `legidata`, `portfolio-deployers` → ns
  `portfolio`, RBAC dans le repo du projet). Ce repo n’utilise plus `tag:ci` : sa CI kube-deploy est en `tag:ci-admin`.
  Toute CI `tag:ci` reçoit tous ces groupes. Mise en place : `kube/README.md` de
  [`mathis-lab/legidata-opendata`](https://github.com/mathis-lab/legidata-opendata), [`../systems/README.md`](../systems/README.md).

Voir `acl-policy.jsonc` pour grants complets (apps + kubectl).

### Auth key du PC Ollama (`tag:ollama-pc`)

Admin console → **Settings → Keys → Generate auth key** :

| Champ        | Valeur                                              |
| ------------ | --------------------------------------------------- |
| Reusable     | ✅ (le conteneur peut être recréé)                  |
| Ephemeral    | ❌ (sinon le nœud disparaît à chaque arrêt)         |
| Pre-approved | ✅ si l'approbation d'appareils est activée         |
| Tags         | `tag:ollama-pc`                                     |
| Expiration   | 90 j max — n'sert qu'au 1er enrôlement (état gardé dans le volume `tailscale-state`) |

Valeur `tskey-auth-...` → `TS_AUTHKEY` dans le `.env` de `ollama-lab`.

### OAuth client

**Trust credentials** → OAuth client :


| Champ        | Valeur                                  |
| ------------ | --------------------------------------- |
| Scopes write | `Devices Core`, `Auth Keys`, `Services` |
| Tag          | `tag:k8s-operator`                      |


Noter `clientId` + `clientSecret` (`tskey-client-...`) → Secret `operator-oauth`
(clés `client_id`, `client_secret`), pas dans le values Helm (`oauth: {}`).

---

## Étape 2 — Installer l'operator (+ API server proxy auth)

Depuis la **racine du repo** :

```bash
export KUBECONFIG=./talos/kubeconfig

# Namespace AVANT le helm install : PSA "privileged" requis pour les proxies
# TCP/L4 (mode kernel privilégié). Cf. kube/tailscale/namespace.yaml.
kubectl apply -f kube/tailscale/namespace.yaml
kubectl -n tailscale create secret generic operator-oauth \
  --from-literal=client_id='CHANGER_CLIENT_ID_TAILSCALE' \
  --from-literal=client_secret='CHANGER_CLIENT_SECRET_TAILSCALE'

helm repo add tailscale https://pkgs.tailscale.com/helmcharts
helm repo update

# Version épinglée : la bumper via UPGRADE.md (jamais d'upgrade implicite vers "latest").
helm upgrade --install tailscale-operator tailscale/tailscale-operator \
  -n tailscale \
  --version 1.102.4 \
  -f kube/tailscale/tailscale-operator-values.yaml \
  --wait
```

> Prérequis : `kube/priorityclasses/` appliqué (l'operator référence `cluster-infra`).

> ⚠️ **PSA `privileged` sur le ns `tailscale`** (`namespace.yaml`) : sans ce label,
> les proxies **Ingress L7** marchent (userspace, non privilégiés) mais tout proxy
> **TCP/L4** (`tailscale.com/expose`, `loadBalancerClass: tailscale`) reste bloqué
> en `FailedCreate` (PSA `baseline` refuse les conteneurs privileged). C'est le cas
> de l'expo MongoDB (`expose-tcp.yaml`).

`tailscale-operator-values.yaml` active déjà :

- `apiServerProxyConfig.mode: "true"` → proxy API **auth** (impersonation identité tailnet)
- `operatorConfig.hostname: k8s-operator-homelab`

Vérifier :

```bash
kubectl -n tailscale get pods
# Admin console → Machines : "k8s-operator-homelab" tag tag:k8s-operator
```

---

## Étape 3 — Exposer les dashboards (HTTPS, recommandé)

Un **Ingress par app** → `https://<nom>.<tailnet>.ts.net`, cert Let's Encrypt,
cadenas vert, cookies `Secure` OK.

```bash
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
```


| Ingress        | Service backend                              | URL tailnet                              | Tag / accès            |
| -------------- | -------------------------------------------- | ---------------------------------------- | ---------------------- |
| `home`         | `homepage.homepage:3000`                     | `https://home.<tailnet>.ts.net`          | `tag:k8s` (admins)     |
| `grafana`      | `kps-grafana.monitoring:80`                  | `https://grafana.<tailnet>.ts.net`       | `tag:k8s` (admins)     |
| `prometheus`   | `kps-kube-prometheus-stack-prometheus:9090`  | `https://prometheus.<tailnet>.ts.net`    | `tag:k8s` (admins)     |
| `alertmanager` | `kps-kube-prometheus-stack-alertmanager:9093`| `https://alertmanager.<tailnet>.ts.net`  | `tag:k8s` (admins)     |
| `ntfy`         | `ntfy.monitoring:80`                         | `https://ntfy.<tailnet>.ts.net`          | `tag:k8s` (admins)     |
| `longhorn`     | `longhorn-frontend.longhorn-system:80`       | `https://longhorn.<tailnet>.ts.net`      | `tag:k8s` (admins)     |
| `hubble`       | `hubble-ui.kube-system:80`                   | `https://hubble.<tailnet>.ts.net`        | `tag:k8s` (admins)     |
| `ollama`       | `ollama.ollama:11434`                        | `https://ollama.<tailnet>.ts.net`        | `tag:k8s-systems`      |
| `mongo-express`| `mongo-express.mongodb:8081`                 | `https://mongo-express.<tailnet>.ts.net` | `tag:k8s-systems`      |
| `openhands`    | `openhands.openhands:8000`                   | `https://openhands.<tailnet>.ts.net`     | `tag:k8s` (admins)     |
| `opencode`     | `opencode.opencode:4096`                     | `https://opencode.<tailnet>.ts.net`      | `tag:k8s` (admins)     |
| `n8n`          | `n8n.n8n:5678`                               | `https://n8n.<tailnet>.ts.net`           | `tag:k8s` (admins)     |
| `legidata`     | `legidata-api.legidata:80`                   | `https://legidata.<tailnet>.ts.net`      | `tag:k8s-systems`      |
| `portfolio`    | `home.portfolio:80`                          | `https://portfolio.<tailnet>.ts.net`     | `tag:k8s-systems`      |

> `ollama` : appliquer `kube/systems/ollama/ollama.yaml` avant (namespace + Service).
> `legidata` : Ingress versionné dans le repo du projet (`kube/systems/api/ingress.yaml` de
> `mathis-lab/legidata-opendata`), déployé par sa CI — pas dans `ingress-dashboards.yaml`. Idem
> `portfolio` (`systems/home/ingress.yaml` de `mathis-lab/fuel-watch`).
> `openhands` : appliquer `kube/systems/openhands/namespace.yaml` avant. UI **sans auth**
> qui exécute du code → reste en `tag:k8s` (admins only), jamais `tag:k8s-systems`.
> `opencode` : appliquer `kube/systems/opencode/namespace.yaml` avant. Exécute du code (basic auth
> en plus) → `tag:k8s` (admins only).
> `n8n` : appliquer `kube/systems/n8n/namespace.yaml` avant. Exécute du code (nodes Code,
> SSH) → `tag:k8s` (admins only) aussi.

> **Tag / accès** : les Ingress des ns systems portent `tailscale.com/tags: tag:k8s-systems`
> (joignables admins + users) ; les dashboards infra restent sur le `tag:k8s` par défaut
> (admins only). Cf. grants `acl-policy.jsonc`.

> Les Ingress tapent les **Services backend directement** : pas de proxy
> intermédiaire, pas de DNS public.

Attendre le cert (1er accès peut être lent) :

```bash
kubectl get ingress -A
curl -I https://grafana.<tailnet>.ts.net
```

**Note doc Tailscale** : `tailscale.com/hostname` et `tailscale.com/tags` ne sont
pris en compte qu'au **provisioning initial**. Pour changer hostname/tags : nettoyer
puis ré-exposer.

> ⚠️ **Migration vers `tag:k8s-systems`** : si les Ingress/exposes étaient déjà
> provisionnés en `tag:k8s`, le seul `kubectl apply` des nouvelles annotations ne
> suffit pas — il faut **recréer les proxies** pour qu'ils reprennent le nouveau tag :
> ```bash
> # Ingress systems (ollama, mongo-express)
> kubectl -n tailscale delete sts,svc -l tailscale.com/parent-resource-type=ingress \
>   -l 'tailscale.com/parent-resource in (ollama,mongo-express)'
> # Exposes TCP (devbox, mongodb-0/1/2, redis) : supprimer puis ré-appliquer le Service annoté
> kubectl delete -f kube/tailscale/expose-tcp.yaml && kubectl apply -f kube/tailscale/expose-tcp.yaml
> ```
> Vérifier le nouveau tag dans Admin console → Machines (ou `tailscale status`).

### Alternative rapide — HTTP (LoadBalancer class tailscale)

Pour un test sans TLS :

```yaml
# Voir tailscale/service-loadbalancer-example.yaml
spec:
  type: LoadBalancer
  loadBalancerClass: tailscale
```

MagicDNS par défaut : `{namespace}-{service}` (ex. `monitoring-kps-grafana`).

---

## Étape 3b — Exposer du TCP/L4 (SSH, etc.)

Pour du trafic **non-HTTP** (SSH, bases de données…), un Ingress ne suffit pas.
Annoter un Service `ClusterIP` avec `tailscale.com/expose: "true"` → proxy TCP
(kernel, privilégié) dans le ns `tailscale`.

```bash
kubectl apply -f kube/tailscale/expose-tcp.yaml
```

| Service          | Backend              | URL tailnet                              |
| ---------------- | -------------------- | ---------------------------------------- |
| `devbox-ssh-ts`  | `devbox-0.dev:22`    | `devbox.<tailnet>.ts.net:22` (`tag:k8s-devbox`, admins) |
| `mongodb-0-ext`  | `mongodb-0:27017`    | `mongodb-0.<tailnet>.ts.net:27017`       |
| ~~`mongodb-1-ext`~~ | `mongodb-1:27017` | ~~`mongodb-1.<tailnet>.ts.net:27017`~~ — commenté (mongo mono-membre) |
| ~~`mongodb-2-ext`~~ | `mongodb-2:27017` | ~~`mongodb-2.<tailnet>.ts.net:27017`~~ — commenté (mongo mono-membre) |
| `redis-ext`      | `redis-0:6379`       | `redis.<tailnet>.ts.net:6379`            |

> Prérequis : `namespace.yaml` (PSA `privileged`) appliqué **avant** l'operator.
> ACL (`acl-policy.jsonc`) : `tcp:27017` + `tcp:6379` vers `tag:k8s-systems`,
> `tcp:22` vers `tag:k8s-devbox` (admins only).

> MongoDB : hostnames `mongodb-0/-1/-2` (horizon `tailscale`) doivent correspondre à
> `replicaSetHorizons` (`kube/systems/mongodb/mongodb.yaml`) et aux SAN (`tls.yaml`).

> ⚠️ **MongoDB mono-membre (temporaire)** : `mongodb-1-ext` / `mongodb-2-ext` sont
> commentés dans `expose-tcp.yaml` (pas de pod derrière). Retirer un Service du
> fichier ne le supprime pas du cluster → nettoyage manuel, une fois :
>
> ```bash
> kubectl -n mongodb delete svc mongodb-1-ext mongodb-2-ext --ignore-not-found
> kubectl -n tailscale get pods -l tailscale.com/parent-resource-type=svc   # plus de ts-mongodb-1/2-ext-*
> ```
>
> Puis supprimer les devices `mongodb-1` et `mongodb-2` dans la console Tailscale
> (Machines) s'ils y traînent encore. Les URI clients listant `mongodb-1/-2` dans
> la seed list continuent de marcher (le driver découvre le RS via `mongodb-0`),
> mais autant les raccourcir à `mongodb-0` seul.
> Retour à 3 membres : décommenter les deux Services **avec** les horizons
> (`kube/systems/mongodb/mongodb.yaml`) puis `kubectl apply -f kube/tailscale/expose-tcp.yaml`.

> **Aucun** NodePort / LoadBalancer : hors demo publique, le tailnet est le seul chemin.

Vérifier :

```bash
kubectl -n tailscale get pods -l tailscale.com/parent-resource-type=svc -o wide
ssh dev@devbox.<tailnet>.ts.net 'hostname'
redis-cli -h redis.<tailnet>.ts.net -a "$REDIS_PASSWORD" --no-auth-warning ping
```

---

## Étape 4 — Contrôle d'accès (ACL grants)

Par défaut, **tout membre du tailnet** peut joindre les services exposés.
Le cloisonnement se fait dans **Access controls → grants**.

Modèle d'accès actuel (`acl-policy.jsonc`) :

| Groupe tailnet          | kubectl                                            | Dashboards / TCP                                   |
| ----------------------- | -------------------------------------------------- | -------------------------------------------------- |
| `group:homelab-admins`  | impersonation `system:masters` (cluster-admin)     | `tag:k8s` (infra) **+** `tag:k8s-systems` **+** `tag:k8s-devbox` (SSH) |
| `group:homelab-users`   | impersonation `tailnet-readers` + `tailnet-users` (**admin** sur ns `ollama`/`mongodb`/`redis` uniquement) | `tag:k8s-systems` uniquement (ollama, mongo-express, MongoDB, Redis) — **pas** la devbox |

Les users n'ont **aucun accès** aux dashboards infra (Grafana, Prometheus, Longhorn,
Hubble…) ni aux ressources cluster-scoped / autres namespaces via kubectl.

Appliquer le RBAC Kubernetes correspondant (RoleBinding `admin` namespacés) :

```bash
kubectl apply -f kube/tailscale/rbac-tailnet-users.yaml
```

Puis lier ton email admin :

```bash
kubectl create clusterrolebinding mathis-lab-admin \
  --clusterrole=cluster-admin \
  --user="mathis-lab@github"
```

---

## Étape 5 — kubectl multi-user (API server proxy)

### Principe

1. Requête `kubectl` → proxy operator (HTTPS sur tailnet, port 443)
2. Mode **auth** : le proxy **impersonate** l'identité tailnet (`Impersonate-User` / `Impersonate-Group`)
3. L'API server Talos évalue le **RBAC** sur cette identité
4. Plus besoin de distribuer des kubeconfig cert client par personne
5. Départ d'équipe = retirer du tailnet (révocation centralisée)

Doc officielle : [API server proxy](https://tailscale.com/kb/1437/kubernetes-operator-api-server-proxy)

### Configurer kubectl (poste membre tailnet)

Tailscale connecté sur la machine :

```bash
tailscale configure kubeconfig k8s-operator-homelab
kubectl get nodes                    # admins : OK | users : Forbidden (cluster-scoped)
kubectl get pods -n mongodb          # users : OK (RoleBinding admin sur le ns)
```

Si tu utilises un `ProxyGroup` HA plus tard, l'URL est dans `kubectl get proxygroup`.

### Mapping identités → droits


| Origine requête                   | Impersonation K8s               |
| --------------------------------- | ------------------------------- |
| User tailnet (sans grant)         | User = login tailnet            |
| User + grant `impersonate.groups` | Groupes du grant + user tailnet |
| Device tagué `tag:k8s-readers`    | Group `tag:k8s-readers`         |


Exemple grant (dans ACL) :

```jsonc
{
  "src": ["group:homelab-users"],
  "dst": ["tag:k8s-operator"],
  "app": {
    "tailscale.com/cap/kubernetes": [{
      "impersonate": { "groups": ["tailnet-users"] }
    }]
  }
}
```


## Fichiers


| Fichier                             | Rôle                                          |
| ----------------------------------- | --------------------------------------------- |
| `namespace.yaml`                    | Ns `tailscale` + PSA `privileged` (proxies L4)|
| `tailscale-operator-values.yaml`    | Helm : OAuth + API server proxy auth          |
| `UPGRADE.md`                        | Runbook de montée de version (operator + proxies) |
| `ingress-dashboards.yaml`           | Ingress HTTPS par dashboard                   |
| `expose-tcp.yaml`                   | Services TCP/L4 (SSH devbox → tag:k8s-devbox ; MongoDB, Redis → tag:k8s-systems) |
| `rbac-tailnet-users.yaml`         | RoleBinding `tailnet-users` → `admin` sur ns ollama/mongodb/redis |
| `acl-policy.jsonc`                  | ACL active (grants apps + kubectl)            |


## Vérifications / dépannage

```bash
# Operator
kubectl -n tailscale get pods,ingress

# Ingress prêt (cert provisionné au 1er hit)
kubectl describe ingress -n monitoring grafana

# API server proxy
tailscale configure kubeconfig k8s-operator-homelab
kubectl auth can-i get pods --all-namespaces

# Rien d'exposé hors tailnet
kubectl get svc -A | grep -E 'NodePort|LoadBalancer'   # → vide
```


| Symptôme                    | Piste                                                                |
| --------------------------- | -------------------------------------------------------------------- |
| **Page ne charge pas + HTTPSNotEnabled** | Activer **HTTPS** (DNS console) + restart pods proxy tailscale |
| Operator absent du tailnet  | OAuth / tags ACL                                                     |
| Ingress timeout 1er accès   | Normal (provision cert LE) — réessayer après 30s                     |
| Accès par IP Tailscale      | Normal que ça échoue : utiliser le hostname MagicDNS en HTTPS        |
| `kubectl` forbidden         | RBAC ou grants impersonation manquants                               |
| Proxy L4 `0/1` + `FailedCreate` *privileged* | PSA : appliquer `namespace.yaml` (ns `tailscale` en `privileged`) puis supprimer les sts proxy bloqués pour qu'ils recréent |
| Service expose ne route pas | Activer `socketLB.enabled` + `hostNamespaceOnly` ensemble sur Cilium |
| Bandwidth basse             | Cilium `--devices` : exclure `tailscale0` du MTU                     |


---

## Nettoyer

```bash
kubectl delete -f kube/tailscale/ingress-dashboards.yaml
kubectl delete -f tailscale/connector-subnet-router.yaml 2>/dev/null
helm uninstall tailscale-operator -n tailscale
kubectl delete ns tailscale
```

Supprimer les nodes/proxies orphelins dans l'admin console si besoin.
## Déploiement par `kube/deploy`

Brique décrite dans [`deploy.yaml`](deploy.yaml) : manifests en **auto** (au merge), chart operator en **local** (la CI passe par lui). La version du chart **appliquée** est celle du
`deploy.yaml` ; un bump la change en même temps que ce README et la table de [`../README.md`](../README.md).
Les commandes `helm` ci-dessus restent valables ; équivalent outillé (helm diff d'abord, rollback si échec) :

```bash
DEPLOY_ALL=1 kube/deploy/deploy.sh apply tailscale   # depuis le PC admin
```

Cf. [`../deploy/README.md`](../deploy/README.md).
