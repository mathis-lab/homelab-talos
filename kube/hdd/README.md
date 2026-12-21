# HDD de données — drive perso + médias

Le node a un **HDD Seagate BarraCuda 8 To** (ST8000DM004, SMR, 5400 tr/min, serial `ZR169LGN`,
port SATA 1). Il n'est **pas** dans Longhorn : en mono-node Longhorn n'apporte pas de
réplication, ajoute la couche iSCSI (lente sur un SMR) et rend les fichiers illisibles hors
cluster. À la place :

```
HDD ─ user volume Talos « hdd » (xfs, /var/mnt/hdd)   talos/patches/node-01-hdd.yaml
      └─ PV `local` (StorageClass local-hdd, liés par nom)   kube/hdd/
           ├─ /var/mnt/hdd/videos → PVC jellyfin/jellyfin-media (lecture seule)
           └─ /var/mnt/hdd        → PVC samba/samba-drive (drive perso, kube/systems/samba)
```

Arborescence du disque : un dossier par usage à la racine (`videos/`, …), créé par l'initContainer
de Samba, qui a le volume entier en écriture.

> ⚠️ **Pas de sauvegarde** : ce disque est la seule copie de ce qu'on y met. Une sauvegarde
> hors node (restic / Kopia vers un autre disque ou S3) est à prévoir.

## Prérequis

1. Le disque est vu par Talos : `talosctl -n 192.168.1.26 get disks` montre le ST8000DM004.
2. Le user volume `hdd` est prêt (procédure : [`../../talos/README.md`](../../talos/README.md)
   § HDD de données) :
   `talosctl -n 192.168.1.26 get volumestatus u-hdd` → `ready`.
3. Pour `jellyfin-media.yaml` : le ns `jellyfin` existe (`kube/jellyfin/namespace.yaml`).

## Déployer

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/hdd/storageclass.yaml
kubectl apply -f kube/hdd/samba-drive.yaml
kubectl apply -f kube/hdd/jellyfin-media.yaml   # après le ns jellyfin
```

Hors CI (`kube/systems/`) : PV et StorageClass sont cluster-wide.

## Vérifier

```bash
kubectl get sc local-hdd
kubectl get pv jellyfin-media samba-drive        # Available, puis Bound
kubectl -n jellyfin get pvc jellyfin-media       # Pending (WaitForFirstConsumer) jusqu'au 1er pod
talosctl -n 192.168.1.26 get mountstatus u-hdd   # /var/mnt/hdd, xfs
```

Un pod qui monte un PV local dont le dossier n'existe pas reste en `ContainerCreating`
(`path does not exist`) : démarrer Samba d'abord (son initContainer crée `videos/`).

## Désinstaller

```bash
kubectl -n jellyfin delete pvc jellyfin-media
kubectl delete -f kube/hdd/jellyfin-media.yaml -f kube/hdd/samba-drive.yaml -f kube/hdd/storageclass.yaml
```

`Retain` partout : les fichiers restent sur le disque. Retirer le disque lui-même : enlever
le patch du `gen config`, ré-appliquer, puis `talosctl wipe disk` (efface tout).
