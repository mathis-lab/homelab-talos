# Upgrade Tailscale (operator + proxies du cluster)

Runbook pour monter la version du **Tailscale Kubernetes Operator** et de **tous
les proxies** qu'il gère. Écrit pour la montée
`1.98.4 → 1.102.4` du 2026-10-06, bulletins **TS-2026-007** / **TS-2026-008**).
Lire les pièges **avant** de lancer.

> **Rappel** : l'operator impose sa version aux proxies qu'il crée
> (`PROXY_IMAGE=tailscale/tailscale:v<appVersion du chart>`). Monter le chart =
> monter l'operator **puis** l'operator réécrit l'image de chaque StatefulSet de
> proxy, qui redémarre.

## Où vit la version

| Fichier | Quoi |
| ------- | ---- |
| [`README.md`](README.md) (installer l'operator) | `--version` du `helm upgrade --install` |
| [`tailscale-operator-values.yaml`](tailscale-operator-values.yaml) (en-tête) | même commande, en commentaire |

```bash
grep -rn --exclude=UPGRADE.md "1\.104\.1" kube/tailscale/
```

## Les pièges

### Piège 1 — ne PAS passer par le tailnet pour l'upgrade

Un kubeconfig qui vise `k8s-operator-homelab.<tailnet>.ts.net` passe par le **proxy
API in-process de l'operator**. L'upgrade remplace le pod operator → la connexion de
`helm --wait` tombe en plein vol. → Utiliser le **kubeconfig admin direct**
(`./talos/kubeconfig`, `https://192.168.1.26:6443`, depuis le LAN).

### Piège 2 — `-f values` applique TOUT le fichier

`helm upgrade -f tailscale-operator-values.yaml` remplace les valeurs live par le
fichier. Si le cluster a dérivé du repo, l'upgrade embarque ce changement en douce.
→ Comparer avant (étape 0.4).

### Piège 3 — coupures courtes sur les proxies

Chaque proxy (1 réplica) redémarre : **~10–30 s de coupure par expo**, côté tailnet
uniquement (Ingress des dashboards, expo TCP MongoDB/SSH devbox). Les apps du
cluster ne sont pas touchées (elles parlent aux Services internes).

### Piège 4 — CRDs = templates du chart

Les CRDs `tailscale.com` sont des **templates** du chart, sans
`helm.sh/resource-policy: keep` :

- l'upgrade les met à jour (et en ajoute, ex. `peerrelays` en 1.102) ;
- un `helm rollback` **supprime** les CRDs absentes de la révision cible (et leurs
  instances) ;
- **jamais `helm uninstall`** pour revenir en arrière : il supprimerait toutes les
  CRDs, donc toutes les ProxyClasses/Connectors…

## Procédure

### 0. Pré-vol (lecture seule)

1. Lire les [bulletins](https://tailscale.com/security-bulletins) et le
   [changelog](https://tailscale.com/changelog) (section **Kubernetes operator**)
   entre la version courante et la cible : breaking changes, champs retirés, CRDs.
2. Kubeconfig direct (piège 1) :

   ```bash
   export KUBECONFIG=./talos/kubeconfig
   kubectl get nodes
   ```

3. Version courante et versions disponibles :

   ```bash
   helm list -n tailscale
   helm repo update tailscale
   helm search repo tailscale/tailscale-operator --versions | head
   ```

4. Dérive du live par rapport au repo (piège 2) :

   ```bash
   helm get values tailscale-operator -n tailscale
   diff <(helm show values tailscale/tailscale-operator --version <courante>) \
        <(helm show values tailscale/tailscale-operator --version 1.102.4)
   ```

5. Photo avant :

   ```bash
   kubectl -n tailscale get sts,pods -o wide > /tmp/ts-before-$(date +%F).txt
   ```

### 1. Bumper la version dans le repo

Éditer les fichiers de [« Où vit la version »](#où-vit-la-version) et committer.

### 2. Upgrade de l'operator

```bash
helm upgrade tailscale-operator tailscale/tailscale-operator -n tailscale \
  --version 1.102.4 -f kube/tailscale/tailscale-operator-values.yaml \
  --wait --timeout 10m
```

Suivre jusqu'à ce que toutes les images affichent la nouvelle version :

```bash
kubectl -n tailscale get sts -o 'custom-columns=NAME:.metadata.name,READY:.status.readyReplicas,IMAGE:.spec.template.spec.containers[0].image'
```

### 3. Vérifier

```bash
kubectl -n tailscale get pods --field-selector=status.phase!=Running
kubectl -n tailscale logs deploy/operator --since=15m
```

Tests fonctionnels :

- `kubectl get nodes` via `k8s-operator-homelab` (contexte tailnet) ;
- grafana / ntfy / longhorn / home s'ouvrent (`https://<nom>.<tailnet>.ts.net`) ;
- MongoDB et SSH devbox via le tailnet ;
- console Tailscale → Machines : plus de « update available » sur les `tag:k8s*`.

### 4. Le reste du tailnet

Les autres machines (postes, serveurs hors cluster) ne passent pas par l'operator.
Console → Machines, filtre **Update available**. Commencer par les machines
**Tailscale SSH** sous Linux. Activer l'auto-update : Settings → Device management.

## Rollback

À réserver à une vraie casse (réintroduit les failles corrigées) :

```bash
helm history tailscale-operator -n tailscale
helm rollback tailscale-operator <révision précédente> -n tailscale --wait
```

Les CRDs ajoutées par la nouvelle version sont supprimées (piège 4). **Jamais
`helm uninstall`.**

## Historique

| Date    | Version   | Raison |
| ------- | --------- | ------ |
| 2026-10 | `1.102.4` | TS-2026-007 (Services → listeners loopback), TS-2026-008 (DoS Serve) |
| 2026-10 | `1.102.4` | dernière version **publiée** dans le repo Helm (`1.104.x` n'existe pas : 404) ; values inchangées |
