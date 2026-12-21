# Ollama — LLM local sur GPU (Talos)

Inférence LLM self-hosted via [Ollama](https://ollama.com/), sur la **GTX 1660
Super (6 Go VRAM)**. API compatible OpenAI (`/api/chat`, `/v1/chat/completions`).

- [`gpu.yaml`](./gpu.yaml) : RuntimeClass `nvidia` (handler du toolkit Talos).
- [`nvidia-device-plugin-values.yaml`](./nvidia-device-plugin-values.yaml) :
  values Helm du device plugin (chemin du hook CDI sur Talos).
- [`ollama.yaml`](./ollama.yaml) : Namespace, PVC modèles (Longhorn 50 Go),
  Deployment GPU, Service `:11434`.
- Exposition tailnet : [`../../tailscale/ingress-dashboards.yaml`](../../tailscale/ingress-dashboards.yaml)
  (`https://ollama.<tailnet>.ts.net`).

> **6 Go VRAM** : privilégier des modèles **3B Q4** (confortables) ou **7B Q4**
> avec contexte réduit. vLLM n'est pas visé ici (trop serré pour cette carte).

---

## Prérequis Talos (déjà en place chez toi)

Extensions système (Image Factory) :

- `nonfree-kmod-nvidia-production` (drivers kernel)
- `nvidia-container-toolkit-production` (runtime containerd `nvidia`)

Patch machine (`../../../talos/patches/nvdia.yaml`) :

```yaml
machine:
  kernel:
    modules:
      - name: nvidia
      - name: nvidia_uvm
      - name: nvidia_drm
      - name: nvidia_modeset
```

Vérifier :

```bash
# Label GPU (doit exister — posé par patch nvdia.yaml ou à la main)
kubectl get nodes -l nvidia.com/gpu.present=true

# Ressource schedulable (après device plugin Running)
kubectl describe node | grep -A2 'nvidia.com/gpu'

# Fix rapide si le label manque (mono-node) :
kubectl label node $(kubectl get nodes -o jsonpath='{.items[0].metadata.name}') \
  nvidia.com/gpu.present=true --overwrite
```

> **Pourquoi le label ?** Le device plugin NVIDIA >= v0.15 attend des labels
> NFD (`feature.node.kubernetes.io/pci-10de.present`) absents sur Talos. Le label
> `nvidia.com/gpu.present=true` dans `talos/patches/nvdia.yaml` débloque le DaemonSet.
> Après modification du patch : `talosctl apply-config` + reboot si besoin.

---

## Déployer

Depuis la **racine du repo** :

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. RuntimeClass GPU
kubectl apply -f kube/systems/ollama/gpu.yaml

# 2. Device plugin (expose nvidia.com/gpu au scheduler)
helm repo add nvdp https://nvidia.github.io/k8s-device-plugin
helm repo update
helm upgrade --install nvidia-device-plugin nvdp/nvidia-device-plugin \
  -n kube-system --version 0.20.1 \
  -f kube/systems/ollama/nvidia-device-plugin-values.yaml

# Attendre le label GPU sur le node
kubectl get nodes -l nvidia.com/gpu.present=true

# 3. Ollama + Ingress Tailscale
kubectl apply -f kube/systems/ollama/ollama.yaml
kubectl apply -f kube/tailscale/ingress-dashboards.yaml

kubectl -n ollama get pods,svc,pvc,ingress
kubectl -n ollama logs -f deploy/ollama
```

---

## Partage du GPU (time-slicing)

Le device plugin annonce la carte comme **2 `nvidia.com/gpu`** (bloc `config` de
[`nvidia-device-plugin-values.yaml`](./nvidia-device-plugin-values.yaml)) : un pour
Ollama, un pour le transcodage Jellyfin. Time-slicing CUDA : les pods se partagent
le temps de calcul, **sans isolation mémoire** (les 6 Go de VRAM sont communs) ni de
panne (un crash GPU touche les deux). NVENC/NVDEC sont des blocs à part du GPU : un
transcodage vidéo gêne peu l'inférence.

Appliquer / modifier (redémarre seulement le DaemonSet du device plugin, les pods GPU
déjà lancés gardent leur carte) :

```bash
helm upgrade --install nvidia-device-plugin nvdp/nvidia-device-plugin \
  -n kube-system --version 0.20.1 \
  -f kube/systems/ollama/nvidia-device-plugin-values.yaml

kubectl get node -o jsonpath='{.items[0].status.allocatable.nvidia\.com/gpu}'   # 2
kubectl -n kube-system get cm | grep nvidia-device-plugin                           # configmap de la config
```

Revenir à 1 GPU exclusif : retirer le bloc `config` et relancer le même `helm upgrade`.

---

## Télécharger des modèles

Les modèles ne sont **pas** pré-téléchargés (plusieurs Go). Une fois le pod
`Running` :

```bash
# Profil de secours d'OpenHands (qwen3.5-cluster) — 3,3 Go, tool calls
kubectl exec -n ollama deploy/ollama -- ollama pull qwen3.5:4b

# Daily driver — ~2 Go VRAM, contexte large
kubectl exec -n ollama deploy/ollama -- ollama pull qwen2.5:3b

# Alternative légère
kubectl exec -n ollama deploy/ollama -- ollama pull llama3.2:3b

# 7B quantifié — serré sur 6 Go ; limiter le contexte à l'usage
kubectl exec -n ollama deploy/ollama -- ollama pull qwen2.5:7b-instruct-q4_K_M

# Embeddings RAG (~300 Mo, peut coexister si un petit LLM est chargé)
kubectl exec -n ollama deploy/ollama -- ollama pull nomic-embed-text

kubectl exec -n ollama deploy/ollama -- ollama list
```

Modèles persistés sur le PVC Longhorn (`ollama-models`).

---

## Tester

Depuis le tailnet :

```bash
# Santé
curl -s https://ollama.tailnet-xxxx.ts.net/api/tags

# Chat (modèle déjà pull)
curl -s https://ollama.tailnet-xxxx.ts.net/api/chat \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen2.5:3b","messages":[{"role":"user","content":"Bonjour"}],"stream":false}'
```

API OpenAI-compatible :

```bash
curl -s https://ollama.tailnet-xxxx.ts.net/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen2.5:3b","messages":[{"role":"user","content":"Hello"}]}'
```

Test GPU direct (sans passer par le proxy) :

```bash
kubectl exec -n ollama deploy/ollama -- nvidia-smi
kubectl exec -n ollama deploy/ollama -- ollama run qwen2.5:3b "2+2 ?"
```

---

## Réglages VRAM (6 Go)

Variables déjà posées dans `ollama.yaml` :

| Variable | Valeur | Effet |
|----------|--------|-------|
| `OLLAMA_KV_CACHE_TYPE` | `q8_0` | KV cache quantifié |
| `OLLAMA_FLASH_ATTENTION` | `1` | requis pour le KV cache quantifié |
| `OLLAMA_MAX_LOADED_MODELS` | `1` | un seul modèle en VRAM |
| `OLLAMA_NUM_PARALLEL` | `1` | pas de requêtes parallèles |
| `OLLAMA_CONTEXT_LENGTH` | `32768` | défaut Ollama = 4096 sous 24 Go de VRAM, trop court pour OpenHands (≥ 22k) |

Pour un 7B, réduire le contexte à l'appel :

```bash
curl ... -d '{"model":"qwen2.5:7b-instruct-q4_K_M","options":{"num_ctx":4096},...}'
```

---

## Ollama du PC (GPU hors cluster) via Tailscale

Le PC fait tourner Ollama en docker compose (repo `ollama-lab`) avec un sidecar
Tailscale, tag `tag:ollama-pc`, nom `ollama-pc.tailnet-xxxx.ts.net`.
Prérequis : ACL à jour (`kube/tailscale/acl-policy.jsonc`) et conteneur PC démarré.

```bash
kubectl apply -f kube/systems/ollama/ollama-pc.yaml
kubectl -n tailscale get pods -l tailscale.com/parent-resource=ollama-pc   # proxy egress Running
```

Depuis un pod, appeler la **passerelle HTTP** `http://ollama-pc-http.ollama:11434`
(même forme que l'Ollama du cluster). Le Service `ollama-pc.ollama.svc` relaie en TCP
vers le PC mais présente le certificat de `ollama-pc.tailnet-xxxx.ts.net` : un client qui
vérifie le TLS refuse le nom `*.svc`. La passerelle nginx fait le TLS avec le bon nom
(SNI + vérification) et ré-expose en HTTP clair.

```bash
kubectl -n ollama get pods -l app=ollama-pc-http          # Running 1/1
kubectl -n ollama run curl-test --rm -it --restart=Never --image=curlimages/curl -- \
  curl -s http://ollama-pc-http.ollama:11434/api/tags      # liste les modèles du PC
```

Consommateurs : [OpenHands](../openhands/README.md) (`qwen4:35b-a3b`, repli `qwen3.6:35b-a3b`).

---

## Nettoyer

```bash
kubectl delete -f kube/systems/ollama/ollama.yaml
# Retirer le bloc Ingress ollama de kube/tailscale/ingress-dashboards.yaml et réappliquer.
helm uninstall nvidia-device-plugin -n kube-system
kubectl delete -f kube/systems/ollama/gpu.yaml
```

Le PVC `ollama-models` (modèles téléchargés) n'est **pas** supprimé par
`kubectl delete -f ollama.yaml` — le retirer à la main si besoin :

```bash
kubectl delete pvc -n ollama ollama-models
```
