# OpenHands — agent de code autonome (Qwen4 sur le GPU du PC)

[OpenHands](https://github.com/OpenHands/OpenHands) (« Agent Canvas » : UI +
agent-server + automatisations) avec l'**agent natif** OpenHands, branché sur
**`qwen4:35b-a3b`** (successeur de `qwen3.6:35b-a3b`, le premier modèle local que
recommandait la doc OpenHands, gardé en profil de repli).
Le modèle tourne sur l'**Ollama du PC** (GPU hors cluster) : la GTX 1660 du cluster
(6 Go) ne peut pas charger un 35B, même en Q4 (~36 Go).

```
navigateur (tailnet, group:homelab-admins)
  └─ https://openhands.<tailnet>.ts.net         Ingress Tailscale (tag:k8s, admins only)
        └─ pod openhands-0 (ns openhands) :8000  UI + agent-server, PVC 30Gi
              ├─► LLM : http://ollama-pc-http.ollama:11434/v1        passerelle nginx (TLS)
              │          └─► ollama-pc.ollama.svc:443  → proxy egress Tailscale
              │                 └─► ollama-pc.<tailnet>.ts.net  (PC, qwen4:35b-a3b)
              ├─► traces OTLP : http://langfuse-web.langfuse:3000/api/public/otel
              ├─► internet : GitHub (443/22), npm, pip
              └─✗ kube-apiserver, MongoDB, Redis, monitoring…   (CNP)
```

| Fichier | Rôle |
| ------- | ---- |
| [`namespace.yaml`](./namespace.yaml) | Namespace `openhands` en PSA `restricted` |
| [`values.yaml`](./values.yaml) | Values du chart `agent-canvas` (image épinglée, PVC Longhorn, clés en Secret, pas de RBAC) |
| [`llm-profiles.yaml`](./llm-profiles.yaml) | Profils LLM (Ollama du PC + du cluster), créés par un Job via l'API |
| [`agent-setup.yaml`](./agent-setup.yaml) | Agent `dev-outils` + les 8 serveurs MCP Homelab, créés par un Job via l'API |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | CiliumNetworkPolicy : default-deny + allowlist |
| [`../../langfuse`](../../langfuse/README.md) | Traces OpenTelemetry de l'agent (§ Traces dans Langfuse) |
| [`../ollama/ollama-pc.yaml`](../ollama/ollama-pc.yaml) | Proxy egress vers le PC + passerelle HTTP `ollama-pc-http` |
| [`../../tailscale/ingress-dashboards.yaml`](../../tailscale/ingress-dashboards.yaml) | Ingress `openhands` |

## À savoir avant de déployer

- **Pas de sandbox par conversation.** Le chart lance **un seul pod** : UI,
  agent-server et toutes les conversations partagent le même système de fichiers et
  le même PVC. Les sandboxes isolées sont réservées à OpenHands Enterprise. Le code
  que l'agent écrit s'exécute dans ce pod. D'où la CNP (pas de pivot dans le cluster),
  l'absence de token ServiceAccount et le PSA `restricted`.
- **Aucune authentification dans l'UI.** Le tailnet sert de barrière : Ingress en
  `tag:k8s` (**admins only**). Ne jamais le passer en `tag:k8s-systems` (ouvert aux
  users), ni lui donner de route publique.
- **Le chart n'est publié dans aucun repo Helm.** Il vit dans `helm/agent-canvas` du
  repo OpenHands. On l'installe depuis un **clone du tag `v1.57.0`**. `--version` n'a
  pas de sens sur un chart local : le pin, c'est ce tag git plus `image.tag` dans
  `values.yaml`. Les deux se bumpent ensemble. Upstream qualifie le chart
  d'**expérimental**.
- **Réserver l'agent aux tâches bornées.** Avec 3B paramètres actifs, il s'en sort sur
  les bumps de dépendances, le triage d'issues et les petits fixes avec tests. Les
  migrations lourdes restent à Claude Code (devbox).

## Prérequis

| Brique | Pourquoi |
| ------ | -------- |
| [cilium](../../cilium/README.md) | CRD `CiliumNetworkPolicy` |
| [longhorn](../../longhorn/README.md) | PVC `data-openhands-0` |
| [tailscale](../../tailscale/README.md) | Ingress `openhands` + proxy egress vers le PC (ACL à jour, `tag:ollama-pc`) |
| [ollama — Ollama du PC](../ollama/README.md#ollama-du-pc-gpu-hors-cluster-via-tailscale) | `ollama-pc.yaml` appliqué (egress **et** passerelle `ollama-pc-http`) |

### Côté PC (repo `ollama-lab`) : contexte 128K

OpenHands exige **au moins 22 000 tokens** de contexte. En dessous, le prompt système et
les outils ne tiennent pas, et l'agent tourne en simple chatbot (Ollama tronque **sans
erreur**). Le défaut d'`ollama-lab` (16384) ne suffit pas. On vise large, au prix de la
vitesse : **131072** (128K, la moitié des 256K natifs de Qwen3.6). Un vrai repo,
l'historique des tool calls et les sorties de tests y tiennent sans condensation
agressive.

```bash
# Sur le PC, dans ollama-lab/.env :
OLLAMA_CONTEXT_LENGTH=131072
OLLAMA_KV_CACHE_TYPE=q8_0     # garder : divise par ~2 le KV cache, perte négligeable
# puis recréer le conteneur (les variables ne sont lues qu'au démarrage)
docker compose up -d ollama
docker compose exec ollama ollama ps   # CONTEXT = 131072 une fois le modèle chargé
```

Ce que ça coûte sur la RTX 4070 Ti (12 Go) :
- le KV cache prend de la VRAM aux poids, donc **plus de couches passent sur CPU** et
  l'`eval rate` baisse ;
- le **prefill** devient le vrai coût : un prompt de 100K tokens met plusieurs minutes
  à être traité (d'où les 900 s de timeout de la passerelle `ollama-pc-http`) ;
- le réglage est **global** : Open WebUI aussi charge le modèle en 128K. Pour revenir
  en arrière, repasser à `32768` ;
- mesurer plutôt que deviner : `python3 scripts/bench.py` avant/après.

Ne pas descendre sous **Q4_K_M** (le défaut des tags `qwen4:35b-a3b` et `qwen3.6:35b-a3b`).

## Déployer

Depuis la racine du repo :

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. Passerelle vers l'Ollama du PC (si pas déjà fait)
kubectl apply -f kube/systems/ollama/ollama-pc.yaml
kubectl -n ollama get pods -l app=ollama-pc-http

# 2. Namespace + isolation réseau (AVANT le pod : il démarre déjà confiné)
kubectl apply -f kube/systems/openhands/namespace.yaml
kubectl apply -f kube/systems/openhands/networkpolicy.yaml

# 3. Secret des clés (HORS git) — cf. § Secrets ci-dessous, AVANT le chart
#    (+ Secret openhands-langfuse, facultatif — cf. § Traces dans Langfuse)

# 4. Chart agent-canvas depuis le tag épinglé
rm -rf /tmp/openhands-chart
git clone --depth 1 --branch v1.57.0 https://github.com/OpenHands/OpenHands.git /tmp/openhands-chart
helm upgrade --install openhands /tmp/openhands-chart/helm/agent-canvas \
  -n openhands -f kube/systems/openhands/values.yaml

# 5. Profils LLM (cf. § Profils LLM)
kubectl apply -f kube/systems/openhands/llm-profiles.yaml

# 6. Agent dev-outils + serveurs MCP (cf. § Agent dev-outils et MCP), après la route CIMD de Pomerium
kubectl apply -f kube/systems/openhands/agent-setup.yaml

# 7. Ingress tailnet + tuile home
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
kubectl apply -f kube/homepage/homepage.yaml
kubectl -n homepage rollout restart deploy/homepage
```

## Secrets

Secret `openhands-keys`, **créé à la main, jamais dans git**. Le pod ne démarre pas sans
lui (`CreateContainerConfigError`).

| Clé | Variable | Rôle |
| --- | -------- | ---- |
| `ohSecretKey` | `OH_SECRET_KEY` | chiffre les secrets enregistrés dans l'UI (tokens GitHub, clés LLM) |
| `sessionApiKey` | `OH_SESSION_API_KEYS_0` | « Clé API » demandée par l'UI ; sans elle, l'API répond `401` |

**Nouvelle installation** (PVC vierge) :

```bash
kubectl -n openhands create secret generic openhands-keys \
  --from-literal=ohSecretKey="$(openssl rand -hex 32)" \
  --from-literal=sessionApiKey="$(openssl rand -hex 32)"
```

**PVC existant** (clés déjà générées par l'entrypoint) : reprendre les fichiers du PVC,
sinon les secrets déjà chiffrés deviennent illisibles. Le pod doit tourner :

```bash
d=$(mktemp -d) && chmod 700 $d
kubectl -n openhands exec openhands-0 -- cat /home/openhands/.openhands/agent-canvas/secret-key.txt > $d/ohSecretKey
kubectl -n openhands exec openhands-0 -- cat /home/openhands/.openhands/agent-canvas/api-key.txt  > $d/sessionApiKey
kubectl -n openhands create secret generic openhands-keys \
  --from-file=ohSecretKey=$d/ohSecretKey --from-file=sessionApiKey=$d/sessionApiKey
rm -rf $d
```

> ⚠️ `ohSecretKey` ne se change pas à la légère : une nouvelle valeur rend illisibles
> les secrets déjà enregistrés (à ressaisir dans l'UI). `sessionApiKey` se tourne
> librement : modifier le Secret, `kubectl -n openhands delete pod openhands-0`, puis
> ressaisir la clé dans l'UI.

## Première connexion (écran « Ajouter un backend »)

Le serveur écoute hors loopback : OpenHands refuse alors d'injecter la clé de session
dans la page (log `refusing to inject the session API key into HTML`) et l'UI la demande.

| Champ | Valeur |
| ----- | ------ |
| Nom d'hôte | libellé libre (ex. `homelab`) |
| Hôte | `https://openhands.tailnet-xxxx.ts.net` (pré-rempli) |
| Clé API | sortie de la commande ci-dessous |

```bash
kubectl -n openhands get secret openhands-keys -o jsonpath='{.data.sessionApiKey}' | base64 -d; echo
```

C'est la seconde barrière après l'ACL tailnet : sans cette clé, l'API répond `401`.

## Profils LLM (déclarés dans [`llm-profiles.yaml`](./llm-profiles.yaml))

Agent Canvas **ignore** les variables `LLM_MODEL` / `LLM_BASE_URL` (vérifié : le réglage
actif reste sur son défaut). Les modèles sont des **profils** de l'agent-server : un Job
les crée par l'API (`POST /api/profiles/<nom>`, clés chiffrées côté serveur), puis active
`ACTIVE`. Pour en ajouter ou en modifier un : éditer le ConfigMap, puis réappliquer.

| Profil | Ollama | Modèle | Contexte (entrée + sortie) | Usage |
| ------ | ------ | ------ | -------------------------- | ----- |
| `qwen4-pc` (**actif**) | PC, RTX 4070 Ti, via `ollama-pc-http` | `qwen4:35b-a3b` | 131072 (114688 + 16384) | agent de code, par défaut |
| `qwen3.6-pc` | PC, RTX 4070 Ti, via `ollama-pc-http` | `qwen3.6:35b-a3b` | 131072 (114688 + 16384) | ancien défaut, repli |
| `qwen3.5-cluster` | cluster, GTX 1660 6 Go, `ollama.ollama` | `qwen3.5:4b` | 32768 (28672 + 4096) | secours quand le PC est éteint ; bien moins fiable |

```bash
kubectl apply -f kube/systems/openhands/llm-profiles.yaml
kubectl -n openhands logs -f job/openhands-llm-profiles   # « Profile '…' saved », puis activation
```

Le Job s'efface 10 min après sa fin (`ttlSecondsAfterFinished`) : un nouvel `apply`
le relance. Il est idempotent (un profil du même nom est écrasé). Ce qui est ajouté à la
main dans l'UI reste en place.

Prérequis côté Ollama : `max_input_tokens + max_output_tokens` doit tenir dans le
`OLLAMA_CONTEXT_LENGTH` du serveur, sinon Ollama tronque **sans erreur** :
- PC : `131072` dans `ollama-lab/.env` (cf. Prérequis) ;
- cluster : `32768` dans [`../ollama/ollama.yaml`](../ollama/ollama.yaml), et le modèle
  doit être présent :
  `kubectl exec -n ollama deploy/ollama -- ollama pull qwen3.5:4b`.

Agent : garder l'**agent OpenHands natif**. Qwen Code en ACP n'est à tester qu'en cas
de **tool calls ratés en série**, après avoir vérifié le contexte.

## Agents `dev-outils` / `observabilite` et MCP (déclarés dans [`agent-setup.yaml`](./agent-setup.yaml))

Agent Canvas sépare les **profils d'agent** (*Agents* : modèle, consignes, outils, skills, MCP et secrets
autorisés) des réglages globaux. `default` reste tel quel ; `dev-outils` est l'agent spécialisé dev :

| Réglage | Valeur | Pourquoi |
| ------- | ------ | -------- |
| LLM | `qwen4-pc` | un seul modèle, pas de routeur (moins de confusion pour un 3B actifs) |
| Outils | terminal, éditeur, task tracker (liste explicite : **pas** de navigateur), 1 appel à la fois | un modèle local enchaîne mieux en séquentiel ; le jeu par défaut ajoute 14 outils navigateur |
| MCP | Fuel_Data, Legidata, Legidata_Postgres | liste **fermée** : chaque outil MCP coûte du contexte et dilue le choix d'outil |
| Skills | 13 du catalogue public orientés dev (github, iterate, code-review, qa-changes, uv, npm…) | seuls nom + description entrent dans le prompt |
| Secrets | `GITHUB_TOKEN` (PAT fine-grained, owner `mathis-lab`, saisi dans l'UI : lu par `gh`, `git` et les skills GitHub) | rien d'autre n'est exposé à l'agent |
| Consignes | suffixe du prompt système : lire AGENTS.md/CLAUDE.md, petites étapes testées, MCP plutôt que deviner, branche + PR, rien appliqué au cluster | persona OpenHands gardé |

**Pourquoi si peu d'outils** (mesuré le 2026-12-18 dans Langfuse) : avec Grafana (26 outils, ~60 Ko) et le
navigateur dans `dev-outils`, le prompt faisait ~28K tokens et le **1er message passait ~70 s en prefill**
(qwen4 tourne aux 2/3 sur le CPU du PC, ~400 tokens/s). Le cache d'Ollama n'aide pas d'une conversation à
l'autre : OpenHands met le chemin du workspace dans la description d'un outil, et le titre de conversation
écrase l'unique slot (`OLLAMA_NUM_PARALLEL=1`). Chaque outil retiré se paie donc sur chaque conversation.

**`observabilite`** : agent séparé pour les questions d'exploitation (métriques, logs, alertes, UIs du
cluster). MCP Grafana + Navigateur, jeu d'outils par défaut (navigateur compris), aucun secret ni skill,
consignes de lecture seule. Prompt lourd → 1er message lent, assumé.

### Serveurs MCP

Mêmes noms que les connecteurs Claude. Tous sauf Grafana passent par **Pomerium**
([`../../mcp-auth`](../../mcp-auth/README.md)) et non par les Services internes : on garde les `deny`
d'outils et le journal par email, et aucun port MCP sans authentification n'est ouvert au pod, qui exécute
le code de l'agent sans sandbox. Le pod joint les URLs publiques par `world:443` (CNP inchangée).

| Serveur | Accès | État par défaut |
| ------- | ----- | --------------- |
| Grafana | lecture, **en direct** (`mcp-grafana.mcp-monitoring:8000`, sans auth) | actif |
| Navigateur | UIs du cluster via playwright-mcp (Pomerium coupe `browser_run_code_unsafe`, `browser_file_upload`) | actif |
| Fuel_Data, Legidata, Legidata_Postgres | lecture seule | actifs |
| Kubernetes | **écriture cluster-admin** | **désactivé** |
| OVH_DNS | **écriture** sur toute la zone | **désactivé** |
| n8n | **écriture** (compte owner) | **désactivé** |

Les trois serveurs en écriture ne sont pas dans `dev-outils` et restent éteints (décision du 2026-12-18) :
tout code exécuté dans le pod hériterait de leurs droits. Pour une tâche ponctuelle, allumer le serveur
(*Customize → MCP Servers*, interrupteur de la carte) et l'ajouter à l'agent, puis l'éteindre après.
`default` charge tous les serveurs **actifs**, donc aussi les 4 nouveaux en lecture.

**OAuth (une fois par serveur).** OpenHands s'identifie auprès de Pomerium par **CIMD** : son `client_id`
est l'URL `https://auth.mathis-garcia.fr/oauth/clients/openhands.json` (document servi par Pomerium,
autorisé dans `mcp_allowed_client_id_domains`), son retour `https://openhands.tailnet-xxxx.ts.net/api/mcp/oauth/redirect`
(`OH_WEB_URL` dans `values.yaml`). Après le Job : *Customize → MCP Servers*, sur chaque carte OAuth →
**Connect** → connexion Google (`admin@example.com`). Les jetons sont stockés chiffrés sur le PVC.

Le Job **crée** les serveurs absents et **garde** ceux qui existent (HTTP 409) : les réécrire effacerait
leurs jetons. Changer l'URL d'un serveur = le supprimer dans l'UI, puis relancer le Job. Les profils
`dev-outils` et `observabilite`, eux, sont réécrits à chaque passage (ils ne contiennent aucun secret).

```bash
kubectl apply -f kube/systems/openhands/agent-setup.yaml
kubectl -n openhands logs -f job/openhands-agent-setup   # « MCP … : créé / conservé », puis "valid": true
```

## Traces dans Langfuse (temps par étape)

Le SDK de l'agent émet des spans OpenTelemetry
([doc](https://docs.openhands.dev/sdk/guides/observability)), envoyés à
[Langfuse](../../langfuse/README.md) (variables `OTEL_EXPORTER_OTLP_TRACES_*` de `values.yaml`,
flux ouvert dans les deux CNP). Une trace par conversation :

```
conversation > conversation.run > agent.step > llm.completion   (appel Ollama : durée, prompt, réponse)
                                             > tool.execute     (bash, file_editor, MCP… : durée, résultat)
```

Dans Langfuse (projet **OpenHands**), la vue *Timeline* d'une trace montre où part le temps :
prefill/génération du modèle (`llm.completion`) ou exécution d'un outil (`tool.execute`).

> ⚠️ Appels LLM en streaming : pas de comptage de tokens (limite du SDK), seulement la durée.
> Le détail côté Ollama (chargement du modèle, prefill, tok/s) n'est pas dans la trace : `ollama ps`
> et les logs du conteneur côté PC.

**Une fois** : créer le projet et ses clés, puis le Secret (hors git).

1. `https://langfuse.tailnet-xxxx.ts.net` → *New project* « OpenHands » → *Settings → API Keys* →
   *Create* (clé publique `pk-lf-…`, secrète `sk-lf-…`).
2. Secret de l'en-tête OTLP (Basic auth, espace encodé `%20`) :

```bash
read -r LF_PK; read -rs LF_SK
kubectl -n openhands create secret generic openhands-langfuse \
  --from-literal=otlpHeaders="Authorization=Basic%20$(printf '%s:%s' "$LF_PK" "$LF_SK" | base64 -w0)"
unset LF_PK LF_SK
```

3. Redémarrer le pod pour qu'il lise le Secret : `kubectl -n openhands delete pod openhands-0`.

Sans le Secret, le pod démarre quand même (`optional: true`) et l'export échoue en `401`.
Vérifier : `kubectl -n openhands exec openhands-0 -- printenv OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`,
lancer une conversation, puis *Tracing* dans le projet Langfuse.

## Vérifier

```bash
kubectl -n openhands get pods,svc,pvc,ingress     # openhands-0 Running 1/1, PVC Bound
kubectl -n openhands logs openhands-0 --tail=50

# Le pod atteint le LLM (Python présent dans l'image)
kubectl -n openhands exec openhands-0 -- python3 -c \
  "import urllib.request;print(urllib.request.urlopen('http://ollama-pc-http.ollama:11434/v1/models').read()[:300])"

# Le pod n'atteint PAS l'apiserver (CNP) → timeout attendu
kubectl -n openhands exec openhands-0 -- python3 -c \
  "import socket;socket.create_connection(('kubernetes.default',443),3)" ; echo "exit=$?"

# Flux bloqués
kubectl -n kube-system exec ds/cilium -- hubble observe --namespace openhands --verdict DROPPED --last 50
```

Puis ouvrir `https://openhands.tailnet-xxxx.ts.net` (redirige vers `/canvas/`) et lancer une tâche simple du genre
« crée un hello.py et exécute-le ». L'agent doit **appeler ses outils** (fichier,
terminal) au lieu de répondre en texte.

Dépannage :

| Symptôme | Cause probable |
| -------- | -------------- |
| L'agent répond comme un chatbot, ou ses tool calls échouent en boucle | Contexte Ollama < 22k (conteneur pas recréé ? `ollama ps`), ou quantization < Q4_K_M |
| `502` / timeout sur le LLM | PC éteint, conteneur `ollama-lab` arrêté, ou proxy egress absent (`kubectl -n tailscale get pods -l tailscale.com/parent-resource=ollama-pc`) |
| Requêtes très lentes | Chargement du modèle (~24 Go, `OLLAMA_KEEP_ALIVE` côté PC) ou prefill d'un gros contexte 128K. La passerelle tolère 900 s |
| Pod en CrashLoop malgré un `helm upgrade` corrigé | StatefulSet `OrderedReady` : le pod jamais Ready n'est pas remplacé → `kubectl -n openhands delete pod openhands-0` (PVC conservé, `lesson.md` #39) |
| `helm upgrade` : `Apply failed with N conflicts: conflicts with "kubernetes-mcp-server"` | Champs posés par le connecteur `mcp-kube` (SSA) : relancer avec `--force-conflicts` (`lesson.md` #47) |
| Carte MCP : `invalid_client` / `client_id not allowed` | Route CIMD pas déployée dans Pomerium, ou `auth.mathis-garcia.fr` absent de `mcp_allowed_client_id_domains` : `curl -s https://auth.mathis-garcia.fr/oauth/clients/openhands.json` |
| Carte MCP : `redirect_uri` refusé | `OH_WEB_URL` absent ou différent du `redirect_uris` du document CIMD (`kubectl -n openhands exec openhands-0 -- printenv OH_WEB_URL`) |
| Outil MCP en `401` dans une conversation | Jeton expiré ou révoqué : *Customize → MCP Servers* → **Connect** à nouveau |
| UI qui se fige sans erreur | WebSocket `/sockets` coupé : vérifier l'Ingress Tailscale (logs du proxy `ts-openhands-*` dans le ns `tailscale`) |

## Mettre à jour

> Version actuelle : **1.57.0** (chart et image), depuis le 2026-12-18. Historique :
> la 1.27.0 crashait au boot (`mars-web-bridge.mjs` absent, `lesson.md` #39), d'où un
> passage par l'image `sha-26f590d` jusqu'à cette release.

Changement dédié : bumper **le tag git** (commande `git clone --branch`) **et**
`image.tag` dans `values.yaml`, lire le changelog de `helm/agent-canvas`, puis relancer
l'étape 4. Le PVC est conservé (`volumeClaimTemplates`).

## Désinstaller

```bash
helm uninstall openhands -n openhands
# Retirer le bloc Ingress openhands de kube/tailscale/ingress-dashboards.yaml et la tuile
# de kube/homepage/homepage.yaml, puis réappliquer.
kubectl -n openhands delete ingress openhands
kubectl delete -f kube/systems/openhands/networkpolicy.yaml
# Le PVC (conversations, secrets chiffrés, workspace) survit au uninstall :
kubectl -n openhands delete pvc data-openhands-0
kubectl -n openhands delete secret openhands-keys openhands-langfuse
kubectl delete -f kube/systems/openhands/namespace.yaml
```

La passerelle `ollama-pc-http` reste en place : elle appartient à `ollama-pc.yaml`.

## Plus tard

- **Plusieurs agents en parallèle** : Ollama gère mal la concurrence. Il faudrait
  passer le PC sur vLLM (`vllm serve Qwen/Qwen3.6-35B-A3B --enable-prefix-caching`)
  pour le batching et le cache de préfixe, puis changer `base_url` et `model` du profil dans `llm-profiles.yaml`.
- **Multi-node** : rien à changer (1 réplica imposé par le PVC RWO et la SQLite).
