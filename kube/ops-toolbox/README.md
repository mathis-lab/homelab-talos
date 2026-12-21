# ops-toolbox : shell d'exploitation pour Claude

Un pod sans port ni Service, qui embarque les CLI d'exploitation du cluster. Claude y lance ses commandes par le
`pods_exec` du connecteur [`mcp-kube`](../mcp-kube/README.md), en **un appel par commande**, avec une sortie
texte qu'il peut filtrer. Sans ce pod, il doit enchaîner les outils MCP un par un (YAML complet, colonnes
LABELS…), et il n'a ni `helm diff`, ni `kubectl diff -k`, ni `talosctl` sans le PC de Mathis.

```
Claude ─▶ mcp-kube (pods_exec) ─▶ kube-apiserver ─exec─▶ ops-toolbox ─▶ kube-apiserver / apid Talos / hubble-relay
```

| Fichier | Rôle |
|---------|------|
| [`image/`](image/) | `Dockerfile` (CLI épinglées, sommes SHA-256 vérifiées), `entrypoint.sh` (clone du repo) |
| [`ops-toolbox.yaml`](ops-toolbox.yaml) | ServiceAccount, Deployment (1 réplica, `Recreate`) |
| [`cluster-admin.yaml`](cluster-admin.yaml) | ClusterRoleBinding `cluster-admin` du ServiceAccount |
| [`networkpolicy.yaml`](networkpolicy.yaml) | CNP : aucune entrée ; sortie DNS, apiserver:6443, apid:50000, hubble-relay, `github.com:22`, repos Helm:443 |
| [`namespace.yaml`](namespace.yaml) | ns `ops-toolbox`, PSA `restricted` |
| [`../../.github/workflows-desactives/kube-deploy.yml`](../../.github/workflows-desactives/kube-deploy.yml) | build → `ghcr.io/mathis-lab/talos-ops-toolbox:sha-<commit>` + déploiement ([`../mcp`](../mcp/README.md)) |

## Contenu de l'image

| CLI | Version | Note |
|-----|---------|------|
| `kubectl` (+ `kubectl kustomize`, `diff`) | v1.36.6 | = version du cluster ([table des versions](../README.md#versions-2026-10)) |
| `talosctl` | v1.14.5 | = version de Talos ; `TALOSCONFIG` monté en `os:reader` |
| `helm` + plugin `diff` | v4.3.3 / v3.15.16 | releases lues dans les Secrets (d'où cluster-admin) ; repos des README préconfigurés (`helm repo update` avant usage) |
| `hubble` | v1.20.5 | `HUBBLE_SERVER` = `hubble-relay.kube-system:80` |
| `git`, `jq`, `yq`, `bash`, `curl`, `diffutils` | apk Alpine 3.25 | |

Changer une version = modifier `image/Dockerfile` (+ cette table et `kube/README.md`). Au merge, la CI construit
`sha-<commit>` et le déploie (`latest` est publié, jamais déployé).

## Accès et garde-fous

- **Entrée unique : `kubectl exec`**, donc le `pods_exec` de mcp-kube (compte Google admin via Pomerium) ou un
  admin avec le kubeconfig. Aucune entrée réseau (CNP `ingress: [{}]`).
- **Kubernetes : `cluster-admin`**, Secrets compris. C'est le même niveau que mcp-kube, dont `pods_exec`
  donne déjà un shell dans tout pod. `helm diff` / `helm upgrade` en ont besoin (releases dans des Secrets).
  Le garde-fou `denied_resources Secret` de mcp-kube ne s'applique donc **pas** ici : ne jamais afficher la
  valeur d'un Secret dans la conversation (`kubectl get secret … -o yaml` interdit, se limiter aux clés :
  `kubectl get secret X -o jsonpath='{.data}' | jq 'keys'`).
- **Talos : rôle `os:reader`** (lecture : `health`, `dmesg`, `logs`, `get`, `version`, `etcd status`…). Ni
  reboot, ni upgrade, ni apply-config : ces opérations restent sur le PC de Mathis (`talos/README.md`,
  `talos/UPGRADE.md`). Pour des snapshots etcd depuis le pod : un talosconfig `os:etcd:backup` (changement dédié).
- **Repo : clé de déploiement en lecture seule.** Le pod ne peut pas pousser.
- **Règle n°1 inchangée** ([`CLAUDE.md`](../../CLAUDE.md)) : lecture libre ; toute mutation est appliquée
  depuis un fichier de `/repo` (branche de la PR), après présentation du diff (`kubectl diff`, `helm diff`) et
  validation de Mathis.

## Prérequis (une fois, depuis le PC admin)

1. **CI** : prérequis de [`../mcp`](../mcp/README.md) (tag `tag:ci-admin`, identité fédérée, [`../deploy/ci-deployer.yaml`](../deploy/ci-deployer.yaml)).
   Image et manifests sont ensuite buildés et appliqués à chaque merge sur `main`.
2. **Clé de déploiement GitHub** (lecture seule) :
   ```bash
   ssh-keygen -t ed25519 -N '' -C ops-toolbox -f /tmp/ops-toolbox-git
   ```
   Ajouter `/tmp/ops-toolbox-git.pub` dans *GitHub → mathis-lab/homelab-talos → Settings → Deploy keys → Add deploy
   key* (titre `ops-toolbox`, **sans** *Allow write access*).
3. **talosconfig en lecture** (certificat client `os:reader`, 1 an) :
   ```bash
   export TALOSCONFIG=./talos/talosconfig
   talosctl config new /tmp/talosconfig-reader --roles os:reader --crt-ttl 8760h
   talosctl --talosconfig /tmp/talosconfig-reader config endpoint 192.168.1.26
   talosctl --talosconfig /tmp/talosconfig-reader config node 192.168.1.26
   talosctl --talosconfig /tmp/talosconfig-reader version     # doit répondre (client + serveur)
   ```

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/ops-toolbox/namespace.yaml -f kube/ops-toolbox/networkpolicy.yaml

# Secrets (HORS git) — puis supprimer les fichiers de /tmp
kubectl -n ops-toolbox create secret generic ops-toolbox-git --from-file=id_ed25519=/tmp/ops-toolbox-git
kubectl -n ops-toolbox create secret generic ops-toolbox-talosconfig --from-file=talosconfig=/tmp/talosconfig-reader
rm -f /tmp/ops-toolbox-git /tmp/ops-toolbox-git.pub /tmp/talosconfig-reader

# Pull de l'image ghcr PRIVÉE : recopier le secret de la devbox (même PAT read:packages)
kubectl -n ops-toolbox create secret generic ghcr-pull --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=<(kubectl -n dev get secret ghcr-pull \
    -o go-template='{{index .data ".dockerconfigjson" | base64decode}}')

kubectl apply -f kube/ops-toolbox/cluster-admin.yaml
kube/mcp/deploy.sh apply ops-toolbox  # ou laisser la CI le faire au merge (tag d'image injecté par deploy.sh)
kubectl -n ops-toolbox rollout status deployment/ops-toolbox
```

Pas de tuile sur la home : aucune exposition (ni Ingress, ni Service).

## Vérifier

```bash
kubectl -n ops-toolbox logs deploy/ops-toolbox            # "ops-toolbox prêt : kubectl v1.36.6, …"
kubectl -n ops-toolbox exec deploy/ops-toolbox -- sh -c '
  kubectl get nodes && helm list -A | head -3 && talosctl health --server=false && hubble status && git -C /repo log --oneline -1'
```

## Utilisation (Claude)

Par mcp-kube : `pods_exec`, `namespace=ops-toolbox`, `name=<pod>` (`pods_list_in_namespace ops-toolbox`), et
`command=["sh","-c","<commande>"]`. Toujours filtrer la sortie à la source :

```bash
kubectl get pods -A --no-headers | grep -vE 'Running|Completed'
kubectl -n monitoring logs deploy/kps-grafana --since=1h | grep -i error | tail -20
kubectl get deploy -A -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,IMG:.spec.template.spec.containers[*].image
git -C /repo fetch -q origin && git -C /repo checkout -q --detach origin/<branche>
kubectl diff -f /repo/kube/<brique>/<fichier>.yaml          # aperçu avant validation
helm repo update >/dev/null
helm diff upgrade <release> <chart> --version <v> -n <ns> -f /repo/kube/<brique>/values.yaml
talosctl dmesg | tail -50 ; talosctl service ; talosctl get members
hubble observe --namespace <ns> --verdict DROPPED --last 50
```

Seuls les repos Helm préconfigurés sont joignables (CNP `toFQDNs`) : un nouveau repo = une ligne dans
`image/Dockerfile` **et** dans `networkpolicy.yaml`. Le reste d'internet est fermé.

## Désinstaller

```bash
kubectl delete -f kube/ops-toolbox/cluster-admin.yaml
kubectl delete -f kube/ops-toolbox/ops-toolbox.yaml -f kube/ops-toolbox/networkpolicy.yaml -f kube/ops-toolbox/namespace.yaml
```

Puis supprimer la clé de déploiement `ops-toolbox` sur GitHub. Le certificat `os:reader` expire seul (1 an).
