# metrics-server — CPU / RAM dans k9s et `kubectl top`

k9s et `kubectl top` ne collectent rien eux-mêmes : ils lisent l'API agrégée
`metrics.k8s.io`, fournie par le **metrics-server**. Sans lui, les colonnes
`CPU` / `MEM` de k9s affichent `n/a`.

> Prometheus / Grafana (`../monitoring`) **ne remplacent pas** metrics-server :
> k9s ne les interroge pas.

Sur Talos, le kubelet sert ses métriques en HTTPS. Pour un scrape en **TLS
vérifié** (pas de `--kubelet-insecure-tls`), on active la rotation des certs
serveur du kubelet et on déploie un approbateur de CSR.

## Installation

> À lancer depuis la **racine du projet** (`/home/ubuntu/talos`).

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. Cert serveur kubelet : rotation activée via talos/patches/metrics-server.yaml
#    (déjà inclus dans la génération de config, cf. talos/README.md).
#    Approbateur des CSR (Talos ne les approuve pas tout seul). Tag épinglé
#    (v0.12.1) plutôt que `main` : un manifeste qui bouge sous nos pieds = un
#    upgrade non décidé.
kubectl apply -f https://raw.githubusercontent.com/alex1989hu/kubelet-serving-cert-approver/v0.12.1/deploy/standalone-install.yaml

# 2. metrics-server
helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server/
helm repo update
helm upgrade --install metrics-server metrics-server/metrics-server --version 3.14.0 \
  -n kube-system -f kube/metrics-server/metrics-server-values.yaml
```

> Si le cluster est déjà bootstrap, appliquer le patch à chaud avant l'étape 1 :
> `talosctl patch mc -p @talos/patches/metrics-server.yaml --nodes 192.168.1.26 --endpoints 192.168.1.26`

## Vérifier

```bash
kubectl get apiservices v1beta1.metrics.k8s.io   # AVAILABLE=True attendu
kubectl top nodes                                 # données ~30 s après le start
kubectl top pods -A
```

Dès que `kubectl top` répond, k9s affiche le CPU/RAM automatiquement.

## Voir l'usage dans k9s

- Colonnes `CPU`, `MEM`, `%CPU`, `%MEM` dans les vues `:pod`, `:node`, `:deploy`.
- `:pulse` — tableau de bord temps réel du cluster.
- `:node` puis `Enter` sur un node — détail des pods et de leur conso.

## Désinstaller

```bash
helm -n kube-system uninstall metrics-server
kubectl delete -f https://raw.githubusercontent.com/alex1989hu/kubelet-serving-cert-approver/v0.12.1/deploy/standalone-install.yaml
```
