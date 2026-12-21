# Samba — drive perso (lecteur réseau) sur le HDD 8 To

Un partage SMB `drive` = **tout le HDD** (`/var/mnt/hdd`, cf. [`../../hdd/README.md`](../../hdd/README.md)),
monté comme lecteur réseau sous Windows / macOS / Linux, via le **tailnet** uniquement.

- [`samba.yaml`](samba.yaml) : Namespace, PVC `samba-drive` (lié au PV de `kube/hdd/samba-drive.yaml`),
  Deployment (`dockurr/samba`, initContainer qui crée `videos/`), Service.
- [`networkpolicy.yaml`](networkpolicy.yaml) : entrée = proxy Tailscale du ns + kubelet, sortie = rien.
- Exposition : Service `samba-ext` (L4, `tag:k8s`, **admins only**) dans
  [`../../tailscale/expose-tcp.yaml`](../../tailscale/expose-tcp.yaml), ACL `tcp:445`.

| Choix | Pourquoi |
| ----- | -------- |
| Samba plutôt que Nextcloud / Seafile | Lecteur réseau natif, ~50 Mi de RAM, fichiers tels quels sur le disque (lisibles par Jellyfin, ou ailleurs) |
| `dockurr/samba:4.23.10` (tag + digest) | Image Alpine maintenue qui suit Samba ; un partage + un utilisateur par variables |
| Pas d'état persistant | passdb recréée à chaque démarrage depuis le Secret `samba-credentials` |
| `strategy: Recreate` | Un seul smbd sur le disque (lesson.md #41) |
| Pas de chiffrement SMB | Le lien tailnet est déjà en WireGuard, rien n'est exposé ailleurs |

> ⚠️ **Aucune sauvegarde** : le HDD est la seule copie. Pas de corbeille non plus côté Samba :
> un fichier supprimé depuis l'explorateur est perdu.

## Prérequis

1. User volume Talos `hdd` prêt : [`../../../talos/README.md`](../../../talos/README.md) § HDD de données.
2. StorageClass + PV : `kubectl apply -f kube/hdd/storageclass.yaml -f kube/hdd/samba-drive.yaml`.
3. ns + droits de la CI + Secret (admin) — ci-dessous.
4. ACL tailnet `tcp:445` → `tag:k8s` poussée (`kube/tailscale/acl.sh apply`).

## Déployer

```bash
export KUBECONFIG=./talos/kubeconfig

# Admin : ns (pour poser le Secret avant le merge), Secret (HORS git, valeurs dans secrets.txt)
kubectl create namespace samba --dry-run=client -o yaml | kubectl apply -f -
kubectl -n samba create secret generic samba-credentials \
  --from-literal=username=mathis \
  --from-literal=password="$(openssl rand -base64 18)"

# Manifests : la CI au merge sur main, ou à la main
kube/systems/deploy.sh apply samba
kubectl apply -f kube/tailscale/expose-tcp.yaml
kubectl -n samba rollout status deploy/samba
```

Connexion : Windows → *Connecter un lecteur réseau* → `\\samba.tailnet-xxxx.ts.net\drive`,
identifiants du Secret. macOS : Finder → *Se connecter au serveur* → `smb://samba.tailnet-xxxx.ts.net/drive`.

## Vérifier

```bash
kubectl -n samba get pod,pvc                      # Running, PVC Bound
kubectl -n samba logs deploy/samba | tail          # smbd démarré
kubectl -n tailscale get sts | grep samba          # proxy L4
tailscale status | grep samba                      # depuis le PC
```

## Désinstaller

```bash
kubectl -n samba delete svc samba-ext
kubectl delete ns samba                            # PVC compris ; le PV (Retain) et les fichiers restent
kubectl delete pv samba-drive
```
Retirer aussi `samba` de `kube/systems/kustomization.yaml` (pas de prune en CI).
