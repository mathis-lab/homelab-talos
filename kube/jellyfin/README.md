# Jellyfin — vidéos du cluster sur la télé

Serveur multimédia [Jellyfin](https://jellyfin.org/) (chart officiel
[`jellyfin/jellyfin`](https://github.com/jellyfin/jellyfin-helm)), lu par la télé
Samsung (Tizen, appli Jellyfin du Samsung Store) **sur le LAN**, et administré depuis
le tailnet.

| Fichier | Rôle |
| --- | --- |
| [`namespace.yaml`](./namespace.yaml) | ns `jellyfin` (PSA baseline) |
| [`jellyfin-values.yaml`](./jellyfin-values.yaml) | values Helm : GPU NVENC/NVDEC, config Longhorn 10 Gi, médias en lecture seule |
| [`gateway.yaml`](./gateway.yaml) | Gateway Cilium **dédié** `jellyfin-lan`, listener HTTP :8096 (LAN) |
| [`httproute.yaml`](./httproute.yaml) | route du listener `http-lan` (:8096) |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | entrées : Gateway, proxy Tailscale du ns, kubelet |

Exposition :

- **Télé / LAN** : `http://192.168.1.26:8096`, Gateway Cilium **dédié** `jellyfin-lan`
  ([`gateway.yaml`](./gateway.yaml)), pas un listener de plus sur celui de
  [`../gateway`](../gateway/gateway.yaml) : Cilium y fusionnerait le :8096 avec le :80 et sa
  redirection HTTPS ([`lesson.md`](../../lesson.md) #48). La télé n'a pas de
  client Tailscale, d'où cette exception au « tout par le tailnet ». Elle reste **hors
  internet par construction de la box** : pas de redirection IPv4 du 8096, pare-feu IPv6
  ouvert seulement en TCP 80/443 vers le node. **Ne jamais rediriger le 8096 sur la box.**
- **Admin** : `https://jellyfin.tailnet-xxxx.ts.net` (Ingress Tailscale,
  [`../tailscale/ingress-dashboards.yaml`](../tailscale/ingress-dashboards.yaml)).

---

## Prérequis

1. **GPU partagé** : device plugin en time-slicing, le node annonce 2 `nvidia.com/gpu`
   ([`../systems/ollama/README.md`](../systems/ollama/README.md) § Partage du GPU).
   ```bash
   kubectl get node -o jsonpath='{.items[0].status.allocatable.nvidia\.com/gpu}'   # 2
   ```
2. **Médias** : un PVC `jellyfin-media` dans le ns `jellyfin`, lié au PV local du
   **drive HDD** : UserVolumeConfig Talos `hdd` (xfs, `/var/mnt/hdd`), vidéos dans
   `/var/mnt/hdd/videos`, PV `local` `jellyfin-media` (storageClass `local-hdd`,
   ReadOnlyMany) + PVC. Fournis par la brique du drive, pas ici (appliquer d'abord
   `namespace.yaml`). Tant qu'ils n'existent pas, le pod reste `Pending`.
   ```bash
   kubectl -n jellyfin get pvc jellyfin-media    # Bound
   ```
3. **Longhorn** : ~10 Gi planifiables pour la config.

## Déployer

CI : brique `jellyfin` de [`kube/deploy`](../deploy/README.md) (mode auto, `deploy.yaml`), appliquée au merge sur
`main` (ns, CNP, chart, Gateway dédié, route). À la main, une fois : PV/PVC `jellyfin-media`. Équivalent manuel, depuis la racine du repo :

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. Namespace + politique réseau (avant le pod : default-deny dès le démarrage) + médias
kubectl apply -f kube/jellyfin/namespace.yaml
kubectl apply -f kube/jellyfin/networkpolicy.yaml
kubectl apply -f kube/hdd/jellyfin-media.yaml

# 2. Jellyfin (chart épinglé)
helm repo add jellyfin https://jellyfin.github.io/jellyfin-helm
helm repo update jellyfin
helm upgrade --install jellyfin jellyfin/jellyfin -n jellyfin --version 3.7.0 \
  -f kube/jellyfin/jellyfin-values.yaml

# 3. Gateway LAN dédié :8096 + route
kubectl apply -f kube/jellyfin/gateway.yaml
kubectl apply -f kube/jellyfin/httproute.yaml

# 4. Admin tailnet + tuile de la home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage
```

## Configurer (une fois, depuis `https://jellyfin.tailnet-xxxx.ts.net`)

1. Assistant de démarrage : compte admin (mot de passe dans `secrets.txt`), bibliothèques
   sur `/media/<dossier>`.
2. **Tableau de bord → Lecture → Transcodage** : accélération **NVIDIA NVENC**, décodage
   matériel H.264, HEVC, HEVC 10 bits, VP9 ; encodage HEVC autorisé. Pas d'AV1 (la
   GTX 1660 Super, Turing, ne le décode pas).
3. **Réseau** : réseaux LAN = `192.168.1.0/24, 10.244.0.0/16` (le trafic arrive par
   l'Envoy du Gateway) pour que la télé soit vue comme locale (pas de limite de débit
   distant).
4. **Utilisateurs** : un compte `tele` sans droits admin pour la télé.

Sur la télé : appli **Jellyfin** (Apps), serveur `http://192.168.1.26:8096`, compte `tele`.

## Vérifier

```bash
kubectl -n jellyfin get pods,svc,pvc,httproute,ingress
kubectl -n jellyfin exec deploy/jellyfin -- nvidia-smi -L          # GTX 1660
curl -s http://192.168.1.26:8096/health                            # Healthy (depuis le LAN)
kubectl -n jellyfin get gateway jellyfin-lan              # PROGRAMMED True
curl -sI http://192.168.1.26:8096/health | head -1       # 200, PAS un 301 vers https
```

Pendant une lecture transcodée : `nvidia-smi` dans le pod montre un process `ffmpeg`.

Contrôle d'exposition, depuis l'extérieur (4G) : `curl -m 5 http://<IP publique>:8096`
et `curl -6 -m 5 http://[<IPv6 du node>]:8096` doivent **échouer**.

## Désinstaller

```bash
helm uninstall jellyfin -n jellyfin
kubectl delete -f kube/jellyfin/httproute.yaml -f kube/jellyfin/networkpolicy.yaml
kubectl delete -f kube/jellyfin/gateway.yaml
# Retirer l'Ingress jellyfin
# de kube/tailscale/ingress-dashboards.yaml et la tuile de la home, puis réappliquer.
kubectl delete -f kube/jellyfin/namespace.yaml   # supprime aussi le PVC de config
```

Les vidéos (drive HDD) ne sont pas touchées.
