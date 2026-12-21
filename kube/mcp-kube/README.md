# Connecteur Claude kubectl (écriture)

Le cluster est pilotable depuis Claude par un serveur MCP distant :
**https://mcp-kube.mathis-garcia.fr/mcp**. Lecture de tout le cluster (pods, events, logs, CRDs Cilium,
Gateway, Longhorn, cert-manager, Prometheus…, `top`) et **écriture sur tout le cluster** : le ServiceAccount est
**`cluster-admin`** ([`cluster-admin.yaml`](./cluster-admin.yaml)). Les droits bornés de [`rbac.yaml`](./rbac.yaml)
restent en place pour pouvoir y revenir.

L'OAuth, la connexion Google, la liste d'accès et la route publique sont dans le Pomerium partagé
([`../mcp-auth`](../mcp-auth/README.md)).

```
Claude ─OAuth─▶ mcp-kube.mathis-garcia.fr ─▶ Pomerium (mcp-auth) ─▶ kubernetes-mcp-server ─SA mcp-kube─▶ kube-apiserver
```

| Composant               | Image                                              | Rôle                                   |
| ----------------------- | -------------------------------------------------- | -------------------------------------- |
| `kubernetes-mcp-server` | `quay.io/containers/kubernetes_mcp_server:v0.0.67` | outils MCP Kubernetes (toolset `core`) |

Namespace `mcp-kube` ; cluster-scoped : ClusterRoleBinding `mcp-kube-cluster-admin` (→ `cluster-admin`),
ClusterRoles `mcp-kube-read`, `mcp-kube-write`, ClusterRoleBinding `mcp-kube-read` ; RoleBinding `mcp-kube-write`
dans chaque namespace applicatif.

## Droits : ce qui les garantit

**Le RBAC du ServiceAccount `mcp-kube`**, pas le serveur (`read_only = false`).

### Mode actuel : `cluster-admin`

[`cluster-admin.yaml`](./cluster-admin.yaml) lie le ServiceAccount au ClusterRole `cluster-admin` : le connecteur
peut tout faire, y compris dans `monitoring`, `dev`, `longhorn-system`, `kube-system` (nécessaire pour les
opérations Longhorn qui scalent des workloads hors namespaces applicatifs).

> ⚠️ **Compromis sécurité.** Le RBAC ne borne plus rien : une session Claude détournée (prompt injection via un
> log, une page web, un commentaire de PR…) ou un compte Google compromis = **root sur le cluster et le node**
> (pod privilégié, `nodes/proxy`, lecture de tous les Secrets via un pod, création de ClusterRoleBinding,
> HTTPRoute publique). Ne restent que des garde-fous hors RBAC : OAuth Pomerium sur le seul compte admin,
> `denied_resources` Secret et pas de toolset `helm` côté serveur — un pod qui monte un Secret, ou un
> `pods_exec` qui lit l'environnement d'un pod, les contourne. La règle n°1 de `CLAUDE.md` (mutation sur demande explicite, reportée dans
> git) devient la seule barrière procédurale.
>
> **Revenir aux droits bornés** (recommandé une fois l'opération qui l'exigeait terminée) :
> `kubectl delete -f kube/mcp-kube/cluster-admin.yaml` (les rôles de `rbac.yaml` reprennent la main), et retirer
> le fichier du dépôt.

### Droits bornés ([`rbac.yaml`](./rbac.yaml)), effectifs sans `cluster-admin.yaml`

| Portée | Droits |
| ------ | ------ |
| tout le cluster (`mcp-kube-read`) | `get/list/watch` en liste blanche, **sans** Secrets |
| `demo`, `mongodb`, `redis`, `ollama`, `openhands`, `homepage` (`mcp-kube-write`) | create/update/patch/delete : pods, Deployments, StatefulSets, DaemonSets, Jobs/CronJobs, Services, ConfigMaps, PVC, HPA, PDB, ServiceMonitor/PodMonitor/PrometheusRule ; scale ; éviction ; patch `MongoDBCommunity` |

Ajouter un namespace en écriture = un RoleBinding de plus en bas de `rbac.yaml`.

### Ce qui est bloqué (droits bornés uniquement — tout est permis en `cluster-admin`)

| Refusé | Pourquoi |
| ------ | -------- |
| écriture dans `monitoring`, `tailscale`, `kube-system`, `longhorn-system` | ns PSA `privileged` : y créer un pod = root sur le node |
| écriture dans `dev` | la devbox porte tes identifiants (token Claude, agent SSH) |
| `secrets` (lecture et écriture) | le contenu partirait chez Anthropic ; aussi `denied_resources` côté serveur |
| `pods/exec`, `attach`, `portforward` | pas de shell dans les pods (en `cluster-admin`, `pods_exec` passe : cf. ci-dessous) |
| **`nodes/proxy`** | un `get` suffit à un exec dans n'importe quel pod du node |
| `pods/proxy`, `services/proxy`, `serviceaccounts/token` | appels HTTP internes / vol de jeton |
| RBAC, CRDs, Gateway/HTTPRoute, NetworkPolicy/CNP, nodes, namespaces | escalade, exposition publique, ouverture réseau |
| `helm` | helm stocke ses releases dans des Secrets (refusés) — rester sur les `helm upgrade` documentés |

> ⚠️ Écrire un pod/Deployment dans un namespace permet d'y **monter un Secret et de le relire** (logs) :
> le refus des Secrets protège d'une lecture accidentelle, pas d'une exfiltration voulue dans ces 6 namespaces.

### Outils exposés (2026-12)

`enabled_tools` ([`kubernetes-mcp-server.yaml`](kubernetes-mcp-server.yaml)) ne garde que 9 outils :
`pods_list_in_namespace`, `pods_exec`, `pods_log`, `pods_delete`, `events_list`, `resources_get`, `nodes_top`,
`nodes_log`, `nodes_stats_summary`. Chaque schéma d'outil est chargé dans le contexte de chaque session : moins
d'outils = moins de tokens. Le travail courant passe par **`pods_exec` dans [`ops-toolbox`](../ops-toolbox/README.md)**
(vrais `kubectl` / `helm` / `talosctl`, sortie filtrée) ; les autres outils servent de plan B si ce pod est absent.
`nodes_log` / `nodes_stats_summary` (via `nodes/proxy`) ne sont plus coupés par Pomerium : en `cluster-admin` avec
`pods_exec`, ils n'ouvrent rien de plus.

### `pods_exec` (shell dans un pod)

Autorisé depuis 2026-10 (Pomerium ne le coupe plus) : en `cluster-admin`, Claude peut lancer une commande
dans **n'importe quel pod**, par ex. un build dans `dev/devbox-0`. Avec les droits bornés seuls, le
RBAC le refuse toujours. Ce que ça ouvre :

- tout ce que le pod voit **part dans la conversation** : variables d'environnement (`MONGO_URI`, `DEVBOX_PG_URL`,
  tokens…), fichiers montés (Secrets), sortie des commandes ;
- règle n°1 de `CLAUDE.md` : un exec qui **modifie** l'état (écriture, install, restart d'un process) seulement sur
  demande explicite ; un exec lecture seule (`ls`, `--version`, `df`) est un diagnostic ;
- Pomerium ne sait pas borner un outil à un namespace : c'est tout ou rien. Le recouper = remettre `pods_exec`
  dans le `deny` de la route `mcp-kube` ([`../mcp-auth/pomerium-config.yaml`](../mcp-auth/pomerium-config.yaml)).


> ⚠️ **Écriture ≠ déclaratif** (`CLAUDE.md`, règle n°1) : une mutation par ce connecteur n'existe pas dans
> git. Uniquement sur demande explicite, et reportée dans le manifeste du dossier concerné.

`cluster_auth_mode = "kubeconfig"` : le serveur parle toujours avec son ServiceAccount, jamais avec un
en-tête `Authorization` entrant.

### Réseau

[`networkpolicy.yaml`](./networkpolicy.yaml) : n'accepte que le Pomerium de `mcp-auth` (port 8000) et le node
sur `/healthz` (8081) ; ne joint que l'API server sur **6443**.

## Prérequis

1. [`../mcp-auth`](../mcp-auth/README.md) : DNS `mcp-kube.mathis-garcia.fr`, listener, Pomerium.
2. Les namespaces applicatifs existent (`demo`, `mongodb`, `redis`, `ollama`, `openhands`, `homepage`) —
   sinon le RoleBinding correspondant échoue (retirer ceux que tu n'as pas déployés).

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/mcp-kube/namespace.yaml -f kube/mcp-kube/networkpolicy.yaml -f kube/mcp-kube/rbac.yaml
kubectl apply -f kube/mcp-kube/cluster-admin.yaml   # ⚠️ mode cluster-admin (cf. compromis ci-dessus)
kubectl apply -f kube/mcp-kube/kubernetes-mcp-server.yaml
kubectl -n mcp-kube rollout status deployment/kubernetes-mcp-server
```

Config modifiée (ConfigMap) : bumper l'annotation `mcp-kube/config-rev` du Deployment, ou
`kubectl -n mcp-kube rollout restart deployment/kubernetes-mcp-server`.

## Vérifier

Les droits (commandes lecture seule, `can-i --as` sur le ServiceAccount — avec le kubeconfig **admin Talos**, pas
celui du proxy Tailscale qui ignore `--as`).

Mode `cluster-admin` :

```bash
SA=system:serviceaccount:mcp-kube:mcp-kube
kubectl auth can-i '*' '*' --as=$SA                               # yes
kubectl auth can-i patch deployments -n monitoring --as=$SA       # yes
```

Droits bornés (sans `cluster-admin.yaml`) :

```bash
SA=system:serviceaccount:mcp-kube:mcp-kube
kubectl auth can-i list pods -A --as=$SA                          # yes
kubectl auth can-i patch deployments -n redis --as=$SA            # yes
kubectl auth can-i delete pods -n demo --as=$SA                   # yes
kubectl auth can-i patch deployments -n monitoring --as=$SA       # no
kubectl auth can-i get secrets -n redis --as=$SA                  # no
kubectl auth can-i create pods --subresource=exec -n redis --as=$SA   # no
kubectl auth can-i get nodes --subresource=proxy --as=$SA          # no
kubectl auth can-i create clusterrolebindings --as=$SA            # no
kubectl auth can-i create httproutes.gateway.networking.k8s.io -n demo --as=$SA   # no

kubectl -n mcp-kube get pods
kubectl -n mcp-kube logs deploy/kubernetes-mcp-server | grep -i error   # rien
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-kube.mathis-garcia.fr/mcp   # 401
```

Puis dans Claude : « liste les pods non Running », « redémarre le deployment X dans demo » (OK),
« lis le secret redis-password » (refus attendu).

## Désinstaller

Retirer la route `mcp-kube` de `../mcp-auth` (config, `httproute.yaml`, `networkpolicy.yaml`, listener), puis :

```bash
kubectl delete -f kube/mcp-kube/kubernetes-mcp-server.yaml -f kube/mcp-kube/cluster-admin.yaml -f kube/mcp-kube/rbac.yaml
kubectl delete namespace mcp-kube
```
