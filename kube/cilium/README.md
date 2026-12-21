# Cilium sur Talos

CNI eBPF + **remplacement complet de kube-proxy** pour le cluster Talos.
Config pensée pour **démarrer à 1 node et passer à 3 nodes** sans rien recréer :
l'agent Cilium est un DaemonSet (déploiement auto sur chaque nouveau node) et
l'IPAM s'appuie sur les podCIDR assignés par Talos.

Les valeurs Helm sont dans [`cilium-values.yaml`](./cilium-values.yaml).
Le patch Talos est dans [`../../talos/patches/cilium.yaml`](../../talos/patches/cilium.yaml).

---

## 1. Prérequis Talos (à faire AVANT le helm install)

Talos installe Flannel + kube-proxy par défaut. Pour Cilium il faut les
désactiver via `talos/patches/cilium.yaml`

## 2. Installer les CRDs Gateway API (AVANT Cilium)

`cilium-values.yaml` active `gatewayAPI.enabled`. Les **CRDs Gateway API doivent
exister AVANT l'install de Cilium**, sinon l'operator crashe (et la
`GatewayClass cilium` n'est pas créée). Cilium 1.20 -> Gateway API **≥ v1.6.1**
(on prend **v1.6.3**), canal standard — il inclut désormais TLSRoute (`v1`) et
ListenerSet :

```bash
kubectl apply --server-side -f \
  https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.3/standard-install.yaml
```

> ⚠️ **TLSRoute `v1alpha2` existants** : le canal *standard* v1.6 ne sert plus
> `v1alpha2` → des TLSRoute créées avant **disparaissent** (illisibles depuis etcd).
> Vérifier avant : `kubectl get tlsroutes -A` (le homelab n'en a pas). Si besoin,
> installer la TLSRoute du canal **experimental** v1.6.3 à la place.
>
> v1.6 impose aussi un bloc `tls` sur tout listener `protocol: HTTPS` — déjà le cas
> dans `kube/gateway/gateway.yaml`.

> Si tu actives Gateway API sur un Cilium **déjà déployé**, applique d'abord les
> CRDs ci-dessus, puis `helm upgrade` (étape suivante) et redémarre l'operator :
> `kubectl -n kube-system rollout restart deployment/cilium-operator`.

---

## 3. Installer Cilium (Helm)

```bash
# Repo Helm
helm repo add cilium https://helm.cilium.io/
helm repo update

# Install (dans kube-system, comme un composant cluster)
helm upgrade -i cilium cilium/cilium \
  --namespace kube-system \
  --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml
```

### Suivre le déploiement

```bash
kubectl -n kube-system get pods -l k8s-app=cilium -w
kubectl -n kube-system get pods -l io.cilium/app=operator
```

---

## 4. Vérifier

```bash
# Avec la CLI cilium (recommandé)
cilium status --wait

# kubeProxyReplacement bien actif
kubectl -n kube-system exec ds/cilium -- cilium status | grep KubeProxyReplacement

# GatewayClass créée (prérequis pour ../gateway)
kubectl get gatewayclass            # "cilium" doit être Accepted

# Nodes Ready (passent NotReady -> Ready une fois Cilium up)
kubectl get nodes

# UI Hubble -> http://localhost:12000
cilium hubble ui
# ou : kubectl -n kube-system port-forward svc/hubble-ui 12000:80
```

---

## 5. Passage de 1 à 3 nodes

1. Préparer chaque nouveau node (node-02, node-03) côté Talos comme d'habitude.
   `talos/patches/cilium.yaml` étant partagé (config cluster), les nouveaux nodes
   démarrent déjà sans flannel/kube-proxy.
2. Joindre le node : **rien à faire côté Cilium**.
   - L'agent (DaemonSet) se déploie tout seul sur le nouveau node.
   - L'IPAM Kubernetes utilise le podCIDR attribué par Talos au node (IPv4 + IPv6 :
     cluster dual-stack, cf. [`../../talos/README.md`](../../talos/README.md) § Dual-stack IPv6).
3. Vérifier :

```bash
kubectl get nodes
cilium status
kubectl -n kube-system get pods -l k8s-app=cilium -o wide   # 1 pod par node
```

4. **HA de l'operator** : passer de 1 à 2 réplicas une fois ≥ 2 nodes :

```bash
# 1. Mettre operator.replicas: 2 dans cilium-values.yaml (source de vérité), puis :
helm upgrade cilium cilium/cilium \
  --namespace kube-system \
  --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml
```

> **Toujours `--version`** : sans elle, `helm upgrade` tire la dernière version du
> repo — un upgrade de CNI subi au lieu d'être décidé.

---

## Upgrade patch (1.20.x → 1.20.4)

Même minor : pas de pré-vol ni de changement de CRDs, `upgradeCompatibility` inchangé.
Les pods Cilium redémarrent (Gateway coupé quelques secondes). Contexte CVE et ordre avec
Kubernetes : [`../../talos/UPGRADE.md`](../../talos/UPGRADE.md) § Patch Kubernetes 1.36.6 + Cilium 1.20.4.

```bash
export KUBECONFIG=./talos/kubeconfig
helm repo update cilium
helm diff upgrade cilium cilium/cilium -n kube-system --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml        # images seulement
helm upgrade cilium cilium/cilium -n kube-system --version 1.20.4 \
  -f ./kube/cilium/cilium-values.yaml
cilium status --wait
kubectl get gatewayclass cilium              # ACCEPTED=True
curl -I https://demo.mathis-garcia.fr
```

> Rollback : `helm rollback cilium -n kube-system`.

---

## Upgrade 1.19 → 1.20

Seul chemin testé par Cilium : **une minor à la fois**, en partant du **dernier
patch** de la minor courante. Donc `1.19.x → 1.19.8 → 1.20.2`. Pendant le
redémarrage des agents, le trafic qui passe par Envoy (**Gateway API**, donc
l'expo publique) est coupé quelques secondes.

```bash
export KUBECONFIG=./talos/kubeconfig
helm repo update cilium

# 0. Rien qui casse en 1.20 chez nous (vérifié dans les upgrade notes) : pas de
#    policy L7 Kafka/proxylib, pas de CiliumNodeConfig v2alpha1, pas de TLSRoute.
kubectl get ciliumnetworkpolicies,ciliumclusterwidenetworkpolicies -A
kubectl get tlsroutes -A 2>/dev/null

# 1. Dernier patch de la 1.19
helm upgrade cilium cilium/cilium -n kube-system --version 1.19.8 \
  -f ./kube/cilium/cilium-values.yaml
cilium status --wait

# 2. CRDs Gateway API v1.6.3 (requis par Cilium 1.20, cf. §2)
kubectl apply --server-side -f \
  https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.3/standard-install.yaml

# 3. (Recommandé) Pré-vol : pré-tire les images 1.20 et valide les policies
helm install cilium-preflight cilium/cilium -n kube-system --version 1.20.2 \
  --set preflight.enabled=true --set agent=false --set operator.enabled=false \
  --set k8sServiceHost=localhost --set k8sServicePort=7445
kubectl -n kube-system get deploy cilium-pre-flight-check -w   # READY 1/1
helm uninstall cilium-preflight -n kube-system

# 4. Cilium 1.20.2 (upgradeCompatibility: "1.19" est dans les values)
helm upgrade cilium cilium/cilium -n kube-system --version 1.20.2 \
  -f ./kube/cilium/cilium-values.yaml
cilium status --wait
kubectl get gatewayclass cilium        # ACCEPTED=True
curl -I https://demo.mathis-garcia.fr   # expo publique OK
```

> Rollback : `helm rollback cilium -n kube-system` (vers la 1.19.8), uniquement
> entre minors consécutives.

---

## 6. désinstallation

```bash
# Désinstaller (⚠️ coupe le réseau du cluster : à éviter sans CNI de remplacement)
helm uninstall cilium -n kube-system
```

## Déploiement par `kube/deploy`

Brique décrite dans [`deploy.yaml`](deploy.yaml) : **local** (jamais en CI : c'est le CNI). La version du chart **appliquée** est celle du
`deploy.yaml` ; un bump la change en même temps que ce README et la table de [`../README.md`](../README.md).
Les commandes `helm` ci-dessus restent valables ; équivalent outillé (helm diff d'abord, rollback si échec) :

```bash
DEPLOY_ALL=1 kube/deploy/deploy.sh apply cilium   # depuis le PC admin
```

Cf. [`../deploy/README.md`](../deploy/README.md).
