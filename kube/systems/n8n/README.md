# n8n — automatisation de workflows

[n8n](https://n8n.io/) via le Helm chart [community-charts/n8n](https://community-charts.github.io/helm-charts/)
(`--version 1.24.43`, n8n 2.41.6), namespace `n8n`. Adapté au homelab : **tailnet uniquement**
(Ingress Tailscale, pas de Gateway public), SC `longhorn`, priorité `systems-important`.

```
navigateur (tailnet, group:homelab-admins)
  └─ https://n8n.<tailnet>.ts.net               Ingress Tailscale (tag:k8s, admins only)
        └─ Service n8n:5678 → pod n8n (ns n8n)   éditeur + webhooks, SQLite sur PVC 10Gi
              ├─► internet (API, webhooks sortants, SMTP…)
              ├─► Ollama du cluster / du PC (nodes IA)       :11434
              ├─► machines du tailnet via egress Tailscale du ns n8n (optionnel)
              └─✗ kube-apiserver, MongoDB, Redis, monitoring, MCP…   (CNP)
```

| Fichier | Rôle |
| ------- | ---- |
| [`namespace.yaml`](./namespace.yaml) | Namespace `n8n` en PSA `restricted` |
| [`values.yaml`](./values.yaml) | Values Helm (PVC Longhorn 10Gi, URL éditeur/webhook, clé de chiffrement en Secret, pas de jeton SA) |
| [`postrender/`](./postrender/) | Post-renderer Helm (plugin `postrenderer/v1` + Kustomize) : pose `priorityClassName: systems-important`, que le chart n'expose pas |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | CiliumNetworkPolicy : default-deny + allowlist |
| [`mcp-gateway.yaml`](./mcp-gateway.yaml) | Passerelle nginx vers le serveur MCP de n8n (pose la clé API MCP, ne relaie que `/mcp`) |
| [`../../tailscale/ingress-dashboards.yaml`](../../tailscale/ingress-dashboards.yaml) | Ingress `n8n` |

## À savoir avant de déployer

- **n8n exécute du code arbitraire** (nodes Code, Execute Command, SSH, HTTP Request).
  D'où la CNP (pas de pivot dans le cluster), l'absence de jeton ServiceAccount et le
  PSA `restricted`. L'Ingress reste en `tag:k8s` (**admins only**) : ne pas le passer
  en `tag:k8s-systems` sans y réfléchir.
- **Auth** : n8n a ses propres comptes. Au premier accès, l'UI demande de créer le
  compte **owner** — à faire tout de suite après le déploiement (sinon le premier
  admin du tailnet qui ouvre l'URL le devient).
- **Webhooks = tailnet uniquement.** `WEBHOOK_URL` vaut `https://n8n.tailnet-xxxx.ts.net` :
  les déclencheurs planifiés, manuels, et les webhooks appelés depuis le tailnet marchent ;
  un SaaS externe (HubSpot, Stripe, GitHub…) **ne peut pas** joindre ces webhooks.
  Voir [Webhooks publics](#webhooks-publics-hors-scope).
- **Task runners externes** : les nodes Code (JavaScript et Python, stdlib seulement) s'exécutent dans le
  sidecar `n8n-task-runners` (image `n8nio/runners`, même tag que n8n) du même pod. Données binaires
  sur le PVC (`binaryData.mode: filesystem`), pas en RAM.
- **1 seul pod**, `strategy: Recreate` (deux n8n sur la même SQLite = corruption, `lesson.md` #41) :
  chaque `helm upgrade` coupe n8n ~1 min. SQLite sur PVC RWO. Multi-node : rien à changer (le chart garde
  1 réplica ; le PDB du chart est en `maxUnavailable: 1`, il ne bloque pas les drains).

## Prérequis

| Brique | Pourquoi |
| ------ | -------- |
| [cilium](../../cilium/README.md) | CRD `CiliumNetworkPolicy` |
| [longhorn](../../longhorn/README.md) | PVC n8n (SC `longhorn`) |
| [tailscale](../../tailscale/README.md) | Ingress `n8n` (+ egress tailnet éventuels) |
| [priorityclasses](../../priorityclasses/README.md) | `systems-important` doit exister, sinon le pod est **rejeté** à l'admission |
| `kubectl` ≥ 1.14 sur le poste | `kubectl kustomize`, utilisé par le post-renderer |

## Secrets

Secret `n8n-encryption-key` (clé `N8N_ENCRYPTION_KEY`), **créé à la main, jamais dans git**,
référencé par `existingEncryptionKeySecret`. n8n chiffre tous les _credentials_ avec : **ne
jamais la régénérer** une fois des credentials enregistrés (sinon `Credentials could not be
decrypted`). La reporter dans `secrets.txt`.

```bash
# Nouvelle installation (idempotent, mais NE PAS relancer avec une autre clé ensuite) :
kubectl -n n8n create secret generic n8n-encryption-key \
  --from-literal=N8N_ENCRYPTION_KEY="$(openssl rand -hex 32)"
kubectl -n n8n get secret n8n-encryption-key -o jsonpath='{.data.N8N_ENCRYPTION_KEY}' | base64 -d; echo   # → secrets.txt
```

En migration depuis un autre n8n : utiliser la clé **du n8n source** (cf. [Migration](#migration)).

## Déployer

Depuis la racine du repo :

```bash
export KUBECONFIG=./talos/kubeconfig

helm repo add community-charts https://community-charts.github.io/helm-charts
helm repo update community-charts

# 1. Namespace + isolation réseau (AVANT le pod : il démarre déjà confiné)
kubectl apply -f kube/systems/n8n/namespace.yaml
kubectl apply -f kube/systems/n8n/networkpolicy.yaml

# 2. Secret de la clé de chiffrement — cf. § Secrets, AVANT le chart

# 3. Chart. --post-renderer : le chart n'expose PAS priorityClassName ; le
#    post-renderer Kustomize (postrender/) l'injecte sur le Deployment n8n.
#    Helm 4 a supprimé les post-renderers exécutables → plugin (postrender/ EST ce plugin).
#    Helm 4 — installer le plugin une fois (le RÉ-installer si le patch change) :
helm plugin install ./kube/systems/n8n/postrender
helm upgrade --install n8n community-charts/n8n --version 1.24.43 \
  -n n8n -f kube/systems/n8n/values.yaml --post-renderer n8n-postrender
#    Helm 3 — pas de plugin, l'exécutable suffit :
#    helm upgrade --install n8n community-charts/n8n --version 1.24.43 \
#      -n n8n -f kube/systems/n8n/values.yaml --post-renderer ./kube/systems/n8n/postrender/kustomize.sh

# 4. Ingress tailnet + tuile home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml
kubectl -n homepage rollout restart deploy/homepage
```

Puis ouvrir `https://n8n.tailnet-xxxx.ts.net` et **créer le compte owner** immédiatement.

## Vérifier

```bash
kubectl -n n8n get pods,svc,pvc,ingress          # n8n-… Running 1/1, PVC Bound
kubectl -n n8n get deploy n8n -o jsonpath='{.spec.template.spec.priorityClassName}'; echo   # systems-important
kubectl -n n8n logs deploy/n8n -c n8n-main --tail=50   # « Editor is now accessible via: https://n8n.tailnet-xxxx.ts.net »,
                                                        # sans bloc « There are deprecations »
kubectl -n n8n logs deploy/n8n -c n8n-task-runners --tail=20   # runners JS + Python enregistrés
kubectl -n n8n get ciliumnetworkpolicy n8n-isolation

# Le pod n'atteint PAS l'apiserver (CNP) → BLOCKED-OK attendu
kubectl -n n8n exec deploy/n8n -c n8n-main -- sh -c 'wget -T3 -qO- https://kubernetes.default.svc 2>&1 || echo BLOCKED-OK'

# Flux bloqués (doit rester vide en usage normal)
kubectl -n kube-system exec ds/cilium -- hubble observe --namespace n8n --verdict DROPPED --last 50
```

Nodes IA : credential **Ollama** avec Base URL `http://ollama.ollama.svc.cluster.local:11434`
(cluster) ou `http://ollama-pc-http.ollama.svc.cluster.local:11434` (GPU du PC).

## Egress vers une machine du tailnet (optionnel)

Un Service `ExternalName` annoté `tailscale.com/tailnet-fqdn` dans le
ns `n8n` (modèle : [`../ollama/ollama-pc.yaml`](../ollama/ollama-pc.yaml)). L'operator crée
le proxy dans le ns `tailscale` ; la CNP l'autorise déjà (label `parent-resource-ns: n8n`).
Dans n8n, host = `<nom>.n8n.svc.cluster.local`. Côté ACL tailnet, poser
`tailscale.com/tags: "tag:k8s-systems"` sur le Service (comme `ollama-pc`) et accorder la
machine cible à ce tag dans `acl-policy.jsonc` (cf. [`../../tailscale/`](../../tailscale/README.md)).
Ranger le manifeste ici (`kube/systems/n8n/egress-<nom>.yaml`) et le documenter.

## Migration

Depuis un autre n8n : **export/import CLI**, pas de copie de `database.sqlite`
(schémas divergents). En résumé :

1. Récupérer la **clé de chiffrement du source** et créer `n8n-encryption-key` avec elle
   (cf. § Secrets) **avant** le premier démarrage ici.
2. Côté source : `n8n export:workflow --all --output=/tmp/wf.json` et
   `n8n export:credentials --all --output=/tmp/creds.json` (credentials restés chiffrés).
3. Ici (version n8n ≥ source) :

   ```bash
   POD=$(kubectl -n n8n get pod -l app.kubernetes.io/name=n8n -o name | head -1)
   kubectl -n n8n cp -c n8n-main ./creds.json "${POD#pod/}":/tmp/creds.json
   kubectl -n n8n cp -c n8n-main ./wf.json    "${POD#pod/}":/tmp/wf.json
   kubectl -n n8n exec "$POD" -c n8n-main -- sh -c 'n8n import:credentials --input=/tmp/creds.json && n8n import:workflow --input=/tmp/wf.json'
   kubectl -n n8n rollout restart deploy/n8n
   rm ./wf.json ./creds.json
   ```

## Connecteur Claude (MCP natif de n8n)

```
Claude ─OAuth Google─▶ mcp-n8n.mathis-garcia.fr ─▶ Pomerium (../../mcp-auth)
                         ─▶ n8n-mcp:8000/mcp (nginx, pose la clé MCP) ─▶ n8n:5678/mcp-server/http
```

- `N8N_MCP_ACCESS_ENABLED=true` (values, verrouillé dans l'UI) active le serveur MCP d'instance de n8n.
- **Deux couches** : Pomerium (Google, `admin@example.com` seul, outils destructifs refusés :
  `archive_workflow`, `delete_*`, `archive_record`) puis la **clé API MCP du compte owner** n8n, posée par la
  passerelle [`mcp-gateway.yaml`](./mcp-gateway.yaml) (Pomerium retire `Authorization` sur ses routes MCP).
- **Un seul compte n8n** (owner) côté Claude : pas de multi-user. Claude n'exécute que les workflows marqués
  **Available in MCP** (`search_workflows` voit des aperçus de tous).
- **Surface** : nginx ne relaie que `/mcp`. L'éditeur, le login, l'API REST et les webhooks restent sur le tailnet.
- Réseau : la passerelle n'accepte que Pomerium ; n8n n'accepte la passerelle que sur `:5678`.

Clé MCP : dans n8n (owner), *Settings → Instance-level MCP → Connect → API key*. Copier la clé (affichée une
seule fois) dans `secrets.txt`, puis :

```bash
kubectl -n n8n create secret generic n8n-mcp-token --from-literal=token='<clé API MCP n8n>' \
  --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f kube/systems/n8n/mcp-gateway.yaml
kubectl -n n8n rollout restart deploy/n8n-mcp     # après une rotation de la clé
```

Côté exposition (DNS A `mcp-n8n`, listener `https-mcp-n8n`, route Pomerium) : cf.
[`../../mcp-auth`](../../mcp-auth/README.md). Puis claude.ai → Connecteurs → `https://mcp-n8n.mathis-garcia.fr/mcp`.

Vérifier :

```bash
kubectl -n n8n get pods -l app=n8n-mcp                                                   # 1/1 Running
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-n8n.mathis-garcia.fr/mcp   # 401 (Pomerium)
kubectl -n n8n logs deploy/n8n -c n8n-main --since=10m | grep -i mcp                                 # pas de missing_authorization_header
```

## Webhooks publics (hors scope)

Si un service externe doit appeler n8n, il faut une **route publique** — à décider
explicitement (CLAUDE.md : pas de route publique sans demande). Piste cohérente avec le
repo : `n8n.mathis-garcia.fr` sur le Gateway (listener HTTPS + cert HTTP-01), routé
**uniquement** sur `/webhook/*` (l'éditeur reste tailnet), `WEBHOOK_URL` repointé dessus,
entrée `ingress` ajoutée à la CNP.

## Mettre à jour

Changement dédié : bumper `--version` ici **et** dans la table de [`../../README.md`](../../README.md),
lire les notes de version n8n (migrations DB au démarrage), puis relancer l'étape 3.
Vérifier que le Deployment s'appelle toujours `n8n` (sinon le post-renderer échoue,
volontairement). Le PVC est conservé (`helm.sh/resource-policy: keep`).

## Désinstaller

```bash
helm uninstall n8n -n n8n
# Retirer le bloc Ingress n8n de kube/tailscale/ingress-dashboards.yaml et la tuile
# de kube/homepage/homepage.yaml, puis réappliquer.
kubectl -n n8n delete ingress n8n
kubectl delete -f kube/systems/n8n/networkpolicy.yaml
# Le PVC (workflows, credentials chiffrés) survit au uninstall (resource-policy: keep) :
kubectl -n n8n delete pvc n8n-main-persistence
kubectl -n n8n delete secret n8n-encryption-key
kubectl delete -f kube/systems/n8n/namespace.yaml
helm plugin uninstall n8n-postrender   # Helm 4
```
