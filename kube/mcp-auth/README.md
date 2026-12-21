# Connecteurs Claude : Pomerium (OAuth Google)

Les serveurs MCP du cluster sont utilisables depuis Claude (claude.ai, Claude Code y compris en cloud,
Cowork) comme **connecteurs distants**, sur Internet, derrière **un seul Pomerium** qui porte l'OAuth 2.1
des connecteurs et la connexion **Google**. Accès : **`admin@example.com` seul**.

```
                                         ┌─ mcp-kube.mathis-garcia.fr       → kubernetes-mcp-server (ns mcp-kube)   écriture
Claude ─OAuth 2.1─▶ Gateway ─▶ Pomerium ─┼─ mcp-monitoring.mathis-garcia.fr → mcp-grafana (ns mcp-monitoring)       lecture
                    (box 443)  (mcp-auth)├─ mcp-browser.mathis-garcia.fr    → playwright-mcp (ns mcp-browser)      UIs web
                                         ├─ mcp-n8n.mathis-garcia.fr        → n8n-mcp → n8n (ns n8n)               workflows
                                         ├─ mcp-dns.mathis-garcia.fr        → mcp-dns (ns mcp-dns) → API OVH       zone DNS
                                         ├─ mcp-fuel.mathis-garcia.fr       → mcp-fuel (ns portfolio) → home       lecture
                                         ├─ mcp-legidata.mathis-garcia.fr   → legidata-mcp (ns legidata) → API     lecture
                                         └─ mcp-legidata-sql.mathis-garcia.fr → legidata-mcp-sql (ns legidata) → Postgres  SQL lecture
                                 auth.mathis-garcia.fr ◀─▶ Google (compte perso)
```

| Composant  | Image                               | Rôle                                                  |
| ---------- | ----------------------------------- | ----------------------------------------------------- |
| `pomerium` | `pomerium/pomerium:nonroot-v0.33.4` | serveur d'autorisation OAuth des connecteurs, Google  |

Les serveurs MCP vivent dans leur brique : [`../mcp-kube`](../mcp-kube/README.md),
[`../mcp-monitoring`](../mcp-monitoring/README.md), [`../mcp-browser`](../mcp-browser/README.md), [`../mcp-dns`](../mcp-dns/README.md),
[`../systems/n8n`](../systems/n8n/README.md) (MCP natif de n8n, passerelle `mcp-gateway.yaml`) ; ceux des projets
dédiés dans leur repo : `mcp-fuel` ([`mathis-lab/fuel-watch`](https://github.com/mathis-lab/fuel-watch), `systems/mcp-fuel/`)
et `legidata-mcp` / `legidata-mcp-sql` ([`mathis-lab/legidata-opendata`](https://github.com/mathis-lab/legidata-opendata), `kube/systems/mcp/`
et `kube/systems/mcp-sql/`), avec leur CNP d'entrée (Pomerium seul côté connecteurs). Grafana, Prometheus, la devbox…
**restent sur le tailnet** : seuls ces 9
hostnames s'ajoutent à la demo côté Internet.

## Fonctionnement

- **Une route par serveur MCP** dans [`pomerium-config.yaml`](./pomerium-config.yaml), avec sa `policy`
  (liste d'emails). Réévaluée à chaque requête : retirer l'email + recharger la config coupe l'accès.
  Chaque route porte aussi un `deny` sur des outils (`mcp_tool`) : couche devant les options du serveur et
  ses droits. `mcp_tool` ne vaut qu'en `deny` (en `allow`, `tools/list` échoue).
- **Journal** (`authorize_log_fields`) : chaque décision logue l'email, l'hôte, l'outil MCP et ses
  paramètres — le seul endroit qui relie une personne à un `resources_delete` (l'API server ne voit que le
  ServiceAccount `mcp-kube`).
- **Claude s'enregistre par CIMD** (`mcp_allowed_client_id_domains: claude.ai`), pas d'enregistrement
  dynamique ouvert. **OpenHands** aussi ([`../systems/openhands`](../systems/openhands/README.md#agent-dev-outils-et-mcp-déclarés-dans-agent-setupyaml)) :
  son document CIMD est servi par Pomerium lui-même (route en réponse directe sur
  `https://auth.mathis-garcia.fr/oauth/clients/openhands.json`, domaine ajouté à la liste), avec pour
  seul `redirect_uri` l'UI OpenHands du tailnet. Même politique par email que pour Claude.
- **Pas de bearer vers les serveurs MCP** : sur une route MCP, Pomerium retire `Authorization`. Chaque
  serveur MCP n'accepte donc **que ce pod** (CiliumNetworkPolicy dans son namespace).
- **État** (clients OAuth, refresh tokens, sessions) : PVC `pomerium` (passé en `Retain`). Perdu = reconnecter
  les connecteurs.
- **Réseau** ([`networkpolicy.yaml`](./networkpolicy.yaml)) : entrée par le Gateway seulement ; sortie vers les
  serveurs MCP (port 8000) et `world:443` (Google, documents CIMD de claude.ai et d'OpenHands).
- **Gateway** : les listeners `https-auth`, `https-mcp-*` n'acceptent que des routes du ns `mcp-auth`.
- **Ce qui sort :** ce que Claude lit par un connecteur part chez Anthropic avec la conversation.

## Prérequis (une fois)

1. **DNS OVH — 9 enregistrements A**, même IP publique que `demo.mathis-garcia.fr` (box → 80/443 du node) :

   | Sous-domaine | Type | Cible |
   | ------------ | ---- | ----- |
   | `auth.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-kube.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-monitoring.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-browser.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-n8n.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-dns.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-fuel.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-legidata.mathis-garcia.fr` | A | IP de `demo` |
   | `mcp-legidata-sql.mathis-garcia.fr` | A | IP de `demo` |

   ```bash
   dig +short demo.mathis-garcia.fr     # l'IP à reprendre
   dig +short auth.mathis-garcia.fr     # identique, une fois propagé
   ```

2. **Client OAuth Google** (console GCP, projet perso) :
   - *Google Auth Platform → Audience* : type **Externe**, puis **Publier l'application** (statut
     *En production*). En mode *Test*, Google expire les refresh tokens au bout de **7 jours** → le connecteur
     se déconnecte chaque semaine. Scopes `openid`, `email`, `profile` seulement : pas de validation Google requise.
   - *Clients → Créer* : **Application Web**, URI de redirection autorisée
     `https://auth.mathis-garcia.fr/oauth2/callback`.

3. **Listeners + certificats** (cert-manager, HTTP-01 via le Gateway — DNS propagé avant) :

   ```bash
   export KUBECONFIG=./talos/kubeconfig
   kubectl apply -f kube/gateway/gateway.yaml
   kubectl -n kube-system get certificate -w   # auth-, mcp-kube-, mcp-monitoring-, mcp-browser-, mcp-n8n-, mcp-dns-, mcp-fuel-, mcp-legidata-, mcp-legidata-sql-homelab-tls : READY=True
   ```

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

> Depuis la **racine du repo**. Ordre global : `mcp-auth` (ici) → [`../mcp-kube`](../mcp-kube/README.md) →
> [`../mcp-monitoring`](../mcp-monitoring/README.md) → [`../mcp-browser`](../mcp-browser/README.md) → [`../mcp-dns`](../mcp-dns/README.md). Pomerium démarre sans eux (502 sur leur route tant
> qu'ils manquent).

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/mcp-auth/namespace.yaml -f kube/mcp-auth/networkpolicy.yaml

# Client Google (valeurs dans secrets.txt)
kubectl -n mcp-auth create secret generic mcp-auth-google \
  --from-literal=client-id='CHANGER_CLIENT_ID.apps.googleusercontent.com' \
  --from-literal=client-secret='CHANGER_CLIENT_SECRET'

# shared_secret / cookie_secret : générés UNE fois (les changer déconnecte tous les connecteurs)
kubectl -n mcp-auth create secret generic pomerium-secrets \
  --from-literal=shared-secret="$(openssl rand -base64 32)" \
  --from-literal=cookie-secret="$(openssl rand -base64 32)"

# ConfigMap pomerium-config-<hash> (générée depuis pomerium-config.yaml) + Deployment, PVC, Service, HTTPRoute
kube/mcp/deploy.sh apply mcp-auth
kubectl -n mcp-auth rollout status deployment/pomerium

# Les connexions ne doivent pas disparaître avec un PVC supprimé par erreur
kubectl patch pv "$(kubectl -n mcp-auth get pvc pomerium -o jsonpath='{.spec.volumeName}')" \
  -p '{"spec":{"persistentVolumeReclaimPolicy":"Retain"}}'
```

Modifier une route / un email : modifier `pomerium-config.yaml` dans une PR. Au merge, la CI applique une
nouvelle ConfigMap (hash différent), et Pomerium redémarre seul (quelques secondes de coupure des connecteurs).
Sans CI : `kube/mcp/deploy.sh apply mcp-auth`.

## Ajouter un serveur MCP

1. Le déployer dans sa brique, avec une CNP qui n'accepte que `k8s:io.kubernetes.pod.namespace: mcp-auth` +
   `app.kubernetes.io/name: pomerium` (modèle : [`../mcp-monitoring/networkpolicy.yaml`](../mcp-monitoring/networkpolicy.yaml)).
2. Ici : une route dans `pomerium-config.yaml`, le hostname + `sectionName` dans `httproute.yaml`, le serveur
   dans la sortie de `networkpolicy.yaml`.
3. Listener `https-mcp-<nom>` dans `../gateway/gateway.yaml`, DNS A `mcp-<nom>.mathis-garcia.fr`.

## Vérifier

```bash
kubectl -n mcp-auth get pods,pvc
curl -s https://mcp-kube.mathis-garcia.fr/.well-known/oauth-protected-resource | jq   # authorization_servers
curl -s https://mcp-kube.mathis-garcia.fr/.well-known/oauth-authorization-server | jq '.client_id_metadata_document_supported'  # true
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-kube.mathis-garcia.fr/mcp        # 401
kubectl -n mcp-auth logs deploy/pomerium --since=10m | grep -E '"level":"(error|warn)"'
```

Puis dans **claude.ai → Paramètres → Connecteurs → Ajouter un connecteur personnalisé** :
`https://mcp-kube.mathis-garcia.fr/mcp`, `https://mcp-monitoring.mathis-garcia.fr/mcp`,
`https://mcp-browser.mathis-garcia.fr/mcp`, `https://mcp-n8n.mathis-garcia.fr/mcp`, `https://mcp-dns.mathis-garcia.fr/mcp`,
`https://mcp-fuel.mathis-garcia.fr/mcp`, `https://mcp-legidata.mathis-garcia.fr/mcp` et
`https://mcp-legidata-sql.mathis-garcia.fr/mcp`
→ connexion Google avec `admin@example.com`. Claude Code : `.mcp.json` à la racine du repo (`/mcp`
pour s'authentifier).

Refus : `kubectl -n mcp-auth logs deploy/pomerium | grep '"service":"authorize"'` →
`"allow-why-false":["email-unauthorized"]` (email hors liste), `"deny-why-true":["mcp-tool-unauthorized"]`
(outil refusé). Qui a appelé quoi : champs `email`, `host`, `mcp-tool`, `mcp-tool-parameters`.

| Symptôme | Piste |
|----------|-------|
| Certificat pas `READY` | DNS pas propagé / box ne redirige pas 80 → node (`kubectl -n kube-system describe challenge`) |
| `redirect_uri_mismatch` chez Google | URI de redirection exacte `https://auth.mathis-garcia.fr/oauth2/callback` |
| Connecteur déconnecté au bout de 7 j | app Google restée en mode *Test* → la publier |
| 502 sur `mcp-*` | serveur MCP absent, ou CNP : `hubble observe --namespace mcp-auth --verdict DROPPED` |
| Timeout Gateway → Pomerium | identité `ingress` non vue en hostNetwork : regarder `hubble observe` (DROPPED sur 8080) |

## Désinstaller

```bash
kubectl delete -f kube/mcp-auth/httproute.yaml -f kube/mcp-auth/pomerium.yaml
kubectl delete namespace mcp-auth
```

Le PV du PVC `pomerium` reste (`Retain`) : le supprimer à la main. Retirer les listeners `https-auth` /
`https-mcp-*` de `../gateway/gateway.yaml` et les 9 enregistrements DNS.
