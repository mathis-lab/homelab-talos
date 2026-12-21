# opencode — agent de code open source (UI web, Qwen4 sur le GPU du PC)

[opencode](https://opencode.ai) ([`anomalyco/opencode`](https://github.com/anomalyco/opencode))
en mode **`opencode web`** : serveur + UI web dans un seul pod, branché sur les Ollama du
PC (`qwen4:35b-a3b`, défaut) et du cluster (`qwen3.5:4b`, modèle léger pour les titres).
Alternative plus légère à [OpenHands](../openhands/README.md), mêmes garde-fous.

```
navigateur (tailnet, group:homelab-admins)
  └─ https://opencode.<tailnet>.ts.net          Ingress Tailscale (tag:k8s, admins only)
        └─ basic auth (user `opencode`, Secret opencode-auth)
              └─ pod opencode (ns opencode) :4096   UI + agent, PVC 20Gi = $HOME
                    ├─► LLM : ollama-pc-http.ollama:11434/v1  → Ollama du PC (qwen4:35b-a3b)
                    │         ollama.ollama:11434/v1          → Ollama du cluster (qwen3.5:4b)
                    ├─► internet : GitHub (443/22), npm, pip, models.dev
                    └─✗ kube-apiserver, MongoDB, Redis, monitoring…   (CNP)
```

| Fichier | Rôle |
| ------- | ---- |
| [`image/Dockerfile`](./image/Dockerfile) | Image officielle épinglée (tag + digest) + git/bash/node/python, non-root (uid 10001) |
| [`image/entrypoint.sh`](./image/entrypoint.sh) | `opencode web --hostname 0.0.0.0 --port 4096` dans `~/workspace`, refuse de démarrer sans mot de passe |
| [`namespace.yaml`](./namespace.yaml) | Namespace `opencode` en PSA `restricted` |
| [`opencode.yaml`](./opencode.yaml) | Config `opencode.json` (providers Ollama), PVC, Deployment, Service |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | CiliumNetworkPolicy : default-deny + allowlist |
| [`../../tailscale/ingress-dashboards.yaml`](../../tailscale/ingress-dashboards.yaml) | Ingress `opencode` |

## À savoir avant de déployer

- **Pas de sandbox.** Le code que l'agent écrit et les commandes qu'il lance tournent
  dans ce pod, sur le PVC. D'où la CNP (pas de pivot dans le cluster), l'absence de token
  ServiceAccount et le PSA `restricted`.
- **Double barrière** : Ingress en `tag:k8s` (**admins only**, jamais `tag:k8s-systems`) **et**
  basic auth opencode (`OPENCODE_SERVER_PASSWORD`). L'entrypoint refuse de démarrer sans.
- **Image maison** `ghcr.io/mathis-lab/talos-opencode` : l'image officielle tourne en root
  et n'a ni git ni bash. Buildée par la CI au merge (tag `sha-<commit>`, comme la devbox).
  Un outil manquant s'ajoute au `apk add` du Dockerfile (pas d'`apk` à chaud : non-root).
- **Config versionnée** : `opencode.json` vient du ConfigMap (`OPENCODE_CONFIG`). Un
  réglage changé dans l'UI vit dans `~/.config/opencode` (PVC) : le reporter dans
  `opencode.yaml`. `autoupdate: false` (la version, c'est le `FROM`), `share: disabled`
  (pas de partage public des sessions sur opncd.ai).
- **Contexte** : comme pour OpenHands, l'Ollama du PC doit tourner en 128K
  (`OLLAMA_CONTEXT_LENGTH=131072`, cf. [OpenHands § contexte](../openhands/README.md#côté-pc-repo-ollama-lab--contexte-128k)).
  Le PC éteint = `qwen4` injoignable ; basculer sur `ollama/qwen3.5:4b` dans l'UI (peu fiable en agent).
- **Réservé aux tâches bornées**, même remarque qu'OpenHands (3B paramètres actifs).

## Prérequis

| Brique | Pourquoi |
| ------ | -------- |
| [cilium](../../cilium/README.md) | CRD `CiliumNetworkPolicy` |
| [longhorn](../../longhorn/README.md) | PVC `opencode-home` |
| [tailscale](../../tailscale/README.md) | Ingress `opencode` |
| [ollama](../ollama/README.md) | Ollama du cluster + passerelle `ollama-pc-http` vers le PC |
| [CI kube-deploy](../README.md) | build de l'image et déploiement (ns compris) au merge |

## Déployer

Depuis la racine du repo. Ordre : l'admin prépare le ns et les Secrets **avant** le merge (la CI ne
crée pas de Secret), le merge construit l'image et déploie.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl config current-context   # vérifier la cible

# 1) AVANT le merge : namespace (labels PSA), pour poser les Secrets de l'étape 2
#    (la CI kube-deploy le réapplique ensuite, il est dans la kustomization).
kubectl apply -f kube/systems/opencode/namespace.yaml

# 2) Secrets (HORS git)
#    a) pull de l'image ghcr PRIVÉE : recopier celui de la devbox
kubectl -n opencode create secret generic ghcr-pull --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=<(kubectl -n dev get secret ghcr-pull \
    -o go-template='{{index .data ".dockerconfigjson" | base64decode}}')
#    b) mot de passe de l'UI (user `opencode`) — le noter dans secrets.txt
kubectl -n opencode create secret generic opencode-auth \
  --from-literal=password="$(openssl rand -base64 24)"

# 3) Merge de la PR → CI : build talos-opencode:sha-<commit>, puis apply (CNP, ConfigMap,
#    PVC, Deployment, Service). À la main à la place : kube/systems/deploy.sh apply opencode

# 4) Ingress tailnet + tuile home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage
```

Mot de passe : `kubectl -n opencode get secret opencode-auth -o go-template='{{.data.password | base64decode}}'`.
Le tourner : recréer le Secret puis `kubectl -n opencode rollout restart deploy/opencode`.

## Utiliser

1. Ouvrir `https://opencode.<tailnet>.ts.net`, se connecter (`opencode` / mot de passe).
2. Cloner un repo dans `~/workspace` (terminal de l'UI, ou commande `!git clone …`), puis
   ouvrir ce dossier comme projet. Un token GitHub se colle dans `~/.git-credentials` (PVC),
   jamais dans le repo.
3. Modèle : `ollama-pc/qwen4:35b-a3b` par défaut, `ollama-pc/qwen3.6:35b-a3b` en repli.

## Vérifier

```bash
kubectl -n opencode get pods,pvc,svc,cnp
kubectl -n opencode logs deploy/opencode | head        # « Network access: http://…:4096 »
# Joint le LLM du PC (depuis le pod)
kubectl -n opencode exec deploy/opencode -- curl -s http://ollama-pc-http.ollama.svc.cluster.local:11434/v1/models
# Le basic auth répond 401 sans mot de passe
kubectl -n opencode exec deploy/opencode -- curl -s -o /dev/null -w '%{http_code}\n' http://localhost:4096/global/health
# L'API server est bloqué par la CNP (timeout attendu)
kubectl -n opencode exec deploy/opencode -- curl -sk -m 5 https://kubernetes.default.svc || echo "bloqué OK"
```

## Mettre à jour

Changer le `FROM` (tag **et** digest) de `image/Dockerfile`, merger : la CI rebuild et
redémarre le pod (sessions conservées sur le PVC). Digest d'un tag :
`docker buildx imagetools inspect ghcr.io/anomalyco/opencode:<version> | grep Digest`.

## Désinstaller

```bash
kubectl -n opencode delete ingress opencode
kubectl delete ns opencode          # ⚠️ supprime le PVC (sessions, repos clonés)
# + retirer opencode de ../kustomization.yaml, ../deploy.sh, de ../deploy.yaml et de la home
```
