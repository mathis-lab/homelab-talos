# Devbox — machine de dev distante, en SSH via le tailnet

Pod Ubuntu persistant pour développer **en SSH** depuis le PC (terminal, VS Code /
Cursor Remote-SSH) et avec **Claude Code** dans la devbox. Accès **uniquement** par
le tailnet (plus le navigateur MCP sur trois plages de ports d'apps) ; elle voit MongoDB, Redis et Ollama du cluster, son
Postgres de dev (`devbox-pg`), le projet legidata (Postgres, API), et internet — rien d'autre. Multi-toolchain
(Python 3.10→3.14, Node 20/22/24).

```
PC (membre du tailnet, group:homelab-admins)
  └─ ssh -A dev@devbox.<tailnet>.ts.net
        └─ proxy TCP Tailscale (ns tailscale, tag:k8s-devbox)
              └─ pod devbox-0 (ns dev) — sshd:22, PVC /home/dev (50Gi)
                    ◄── navigateur MCP (ns mcp-browser) : ports d'apps 3000-3009, 5173-5179, 4000-4009 seulement
                    ├─► MongoDB : mongodb-0.mongodb-svc.mongodb:27017   (user `dev`)
                    ├─► Postgres: devbox-pg-rw.dev:5432 (CNPG, 100Gi, user `app`)
                    ├─► Redis   : redis.redis:6379
                    ├─► Ollama  : ollama.ollama:11434
                    ├─► legidata: legidata-pg-rw.legidata:5432, API :8000 (repo mathis-lab/legidata-opendata)
                    ├─► internet: GitHub (443/22), npm, apt, API Anthropic
                    └─✗ tout le reste : kube-apiserver, nodes, monitoring, Longhorn…
```

| Fichier | Rôle |
| ------- | ---- |
| [`devbox.yaml`](./devbox.yaml) | Namespace `dev` (PSA baseline), ConfigMap `devbox-env`, StatefulSet, Service headless |
| [`networkpolicy.yaml`](./networkpolicy.yaml) | CiliumNetworkPolicy : default-deny + allowlist |
| [`postgres.yaml`](./postgres.yaml) | `Cluster` CNPG `devbox-pg` (PG 18, 100Gi) + `Database` ml / etl (initdb : warehouse) |
| [`postgres-networkpolicy.yaml`](./postgres-networkpolicy.yaml) | CNP du Postgres : entrée devbox (5432), opérateur CNPG, kubelet |
| [`image/`](./image/) | Image (Ubuntu 26.04, Node 24 LTS + 20/22, Python 3.10→3.14 (uv), Poetry, git, gh, Claude Code, desktop-commander épinglé, mongosh, redis-cli, psql, tmux, zsh, utilitaires…) + `devbox-rc` (Claude Remote Control supervisé) |
| [`../../../.github/workflows-desactives/kube-deploy.yml`](../../../.github/workflows-desactives/kube-deploy.yml) | Build/push sur `ghcr.io/mathis-lab/talos-devbox:sha-<commit>` puis déploiement, au merge ([`../README.md`](../README.md)) |
| [`../../tailscale/expose-tcp.yaml`](../../tailscale/expose-tcp.yaml) | Service `devbox-ssh-ts` → device tailnet `devbox` |

## Ce qui a changé vs l'ancienne devbox (2026-10)

| Avant | Maintenant | Pourquoi |
| ----- | ---------- | -------- |
| `codercom/code-server:latest` + `apt install openssh-server` à **chaque boot** | Image dédiée, buildée par GitHub Actions, Node épinglé (SHA256 vérifié) | Boot rapide et reproductible, toolchain complète |
| code-server (Ingress `dev`) | **SSH seul** (VS Code Remote-SSH remplace l'IDE navigateur) | Une seule surface d'accès |
| NodePort LAN `30022` | **Supprimé** | Tailnet uniquement |
| `tag:k8s-systems` (ouvert à `group:homelab-users`) | `tag:k8s-devbox`, **admins only** | La devbox porte tes identifiants (token Claude, agent SSH) |
| `authorized_keys` dans le HOME (modifiable depuis la devbox) ; volume Secret déclaré mais **jamais monté** | Secret `devbox-ssh` monté en **lecture seule** | Même compromise, la devbox ne peut pas s'ajouter un accès |
| Aucune isolation réseau | CNP default-deny | Code arbitraire (npm, Claude) → pas de pivot dans le cluster |
| Root, pas de limites disque | `dev` (uid 1000) + sudo, `ephemeral-storage` borné, pas de token SA | |

Le **PVC `home-devbox-0` est repris** (même StatefulSet, même ns, même uid 1000) : ton
code et tes clés d'hôte SSH survivent. Le HOME passe de `/home/coder` à `/home/dev`
(même volume, monté ailleurs).

## Prérequis

| Brique | Pourquoi |
| ------ | -------- |
| [cilium](../../cilium/README.md) | CRD `CiliumNetworkPolicy` |
| [longhorn](../../longhorn/README.md) | PVC du workspace |
| [tailscale](../../tailscale/README.md) | operator + ns en PSA `privileged` (proxy **TCP/L4**) + ACL à jour |
| [mongodb](../mongodb/README.md) | user `dev` (Secret `mongodb-dev-password`) |
| [cloudnative-pg](../../cloudnative-pg/README.md) | opérateur ≥ 1.25 (CRD `Database`) pour `devbox-pg` |
| [redis](../redis/README.md) | Secret `redis-password` |

Côté **Tailscale** : pousser la policy à jour (`kube/tailscale/acl.sh apply`,
[`../../tailscale/acl-policy.jsonc`](../../tailscale/acl-policy.jsonc)) — elle ajoute
`tag:k8s-devbox` et le grant `group:homelab-admins → tcp:22`.

Côté **GitHub** : le package `ghcr.io/mathis-lab/talos-devbox` reste **privé**. Deux
tokens (PAT *classic* : ghcr ne supporte pas les fine-grained), idéalement séparés :

| Token | Scope | Usage |
| ----- | ----- | ----- |
| build | `write:packages` | `yarn devbox:build` (poste local) |
| pull  | `read:packages` seul | Secret `ghcr-pull` du cluster |

> Un PAT classic n'est pas limitable à un repo : le token *pull* peut lire **tous** les
> packages privés de son compte → utiliser un compte/machine-user dédié si possible.
> Après le 1er push, lier le package au repo (Package settings → Connect repository).

## Déployer

Depuis la racine du repo.

### 1. Image

Depuis la racine (Docker + buildx requis) :

```bash
# Auth : GHCR_USER + GHCR_TOKEN (PAT write:packages) en env, ou dans `.devbox-build.env`
# (gitignore). Sinon, réutilise un `docker login ghcr.io` existant.
yarn devbox:build              # build + push :sha-<commit> (même tag que la CI) + :latest (jamais déployé)
yarn devbox:build --no-push    # build local seulement
```

Normalement inutile : la CI `kube-deploy` construit l'image au merge sur `main` (seulement
si `image/` a changé : tag = dernier commit touchant `image/`, cf. `kube/systems/deploy.sh`) puis
déploie ce tag. Récupérer une nouvelle version de Claude Code / mongosh sans autre modif =
toucher un fichier de `image/` (ex. bump d'une version) pour obtenir un nouveau tag.

### 2. Secrets (HORS git)

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl create namespace dev --dry-run=client -o yaml | kubectl apply -f -

# 0) Pull de l'image ghcr PRIVÉE (PAT classic, scope read:packages uniquement)
kubectl -n dev create secret docker-registry ghcr-pull \
  --docker-server=ghcr.io --docker-username='<user GitHub>' --docker-password='<PAT read:packages>'

# a) Clé(s) publique(s) autorisée(s) en SSH — montée en LECTURE SEULE dans le pod.
#    Plusieurs clés : concaténer les .pub dans un fichier.
kubectl -n dev create secret generic devbox-ssh \
  --from-file=authorized_keys=$HOME/.ssh/id_ed25519.pub

# b) URIs des bases
MONGO_URI=$(kubectl -n mongodb get secret mongodb-dev-connection \
  -o jsonpath='{.data.connectionString\.standard}' | base64 -d)
REDIS_PASSWORD=$(kubectl -n redis get secret redis-password -o jsonpath='{.data.password}' | base64 -d)
# Postgres du projet legidata (Secret généré par CloudNativePG, user `app`).
LEGIDATA_DATABASE_URL=$(kubectl -n legidata get secret legidata-pg-app -o jsonpath='{.data.uri}' | base64 -d)

# Postgres de dev de la devbox (postgres.yaml, user `app`) : URI générée par CNPG (mot de
# passe déjà encodé), base `warehouse` retirée → DEVBOX_PG_URL vise l'instance, on ajoute /<base>.
# Le Secret n'existe qu'APRÈS le 1er apply (étape 3) : à la 1re install, revenir ici ensuite,
# puis `kubectl -n dev rollout restart statefulset/devbox`.
DEVBOX_PG_URI=$(kubectl -n dev get secret devbox-pg-app -o jsonpath='{.data.uri}' | base64 -d)
DEVBOX_PG_URL="${DEVBOX_PG_URI%/warehouse}"

# --dry-run | apply : crée le Secret, ou le met à jour s'il existe déjà.
kubectl -n dev create secret generic devbox-secrets \
  --from-literal=MONGO_URI="$MONGO_URI" \
  --from-literal=DEVBOX_PG_URL="$DEVBOX_PG_URL" \
  --from-literal=REDIS_PASSWORD="$REDIS_PASSWORD" \
  --from-literal=REDIS_URL="redis://:$REDIS_PASSWORD@redis.redis.svc.cluster.local:6379/0" \
  --from-literal=LEGIDATA_DATABASE_URL="$LEGIDATA_DATABASE_URL" \
  --dry-run=client -o yaml | kubectl apply -f -
```

> 🔑 **Pas de `CLAUDE_CODE_OAUTH_TOKEN`** : le token de `claude setup-token` est
> *inference-only* → **Remote Control refusé** (« requires a full-scope login token »).
> On se connecte donc à la main, une fois, comme sur le PC : `claude` puis `/login`
> (ou `claude auth login`) → ouvrir l'URL affichée dans le navigateur du PC → coller le
> code. Les identifiants vont dans `~/.claude/` (PVC) → **persistants**, mais **pas éternels** :
> le login a une date limite (`devbox-rc login` l'affiche). Passée, Claude Code vide les tokens et
> RC ne peut plus lancer de session (`oauth_login_expired`) → `devbox-rc` arrête alors RC jusqu'au
> prochain `claude auth login`, et prévient 5 jours avant dans les logs du pod
> (`kubectl -n dev logs devbox-0 | grep 'login claude.ai'`, lesson.md § 46).
> La variable d'env est prioritaire sur le login : si elle traîne dans `devbox-secrets`,
> le login ne sert à rien (cf. Dépannage).
>
> Changer un Secret = `kubectl -n dev rollout restart statefulset/devbox` (l'env des
> sessions est réécrit au démarrage du pod).

### 3. Apply

```bash
kube/systems/deploy.sh apply devbox                     # devbox.yaml + CNP + devbox-pg, tag d'image figé
kubectl -n dev wait cluster.postgresql.cnpg.io/devbox-pg --for=condition=Ready --timeout=5m
kubectl apply -f kube/tailscale/expose-tcp.yaml         # device tailnet `devbox`
kubectl -n dev rollout status statefulset/devbox
```

### Migration depuis l'ancienne devbox (code-server)

```bash
# Ressources de l'ancienne devbox qui ne sont plus dans le repo
kubectl -n dev delete ingress dev --ignore-not-found              # code-server tailnet
kubectl -n dev delete svc devbox-web devbox-ssh --ignore-not-found  # ClusterIP + NodePort 30022
kubectl -n dev delete deploy/devbox-proxy svc/devbox-proxy cm/devbox-proxy-conf cm/devbox-entrypoint --ignore-not-found
kubectl -n dev delete secret devbox-code-server devbox-proxy-htpasswd --ignore-not-found
# Hostname/tag du proxy SSH changent (devbox-ssh/k8s-systems → devbox/k8s-devbox) :
# ces annotations ne sont lues qu'à la création → recréer le Service.
kubectl -n dev delete svc devbox-ssh-ts --ignore-not-found
kubectl apply -f kube/tailscale/expose-tcp.yaml
# Puis supprimer l'ancien device « devbox-ssh » dans la console Tailscale (Machines).

# Le PVC est conservé (StatefulSet supprimé puis recréé ne touche pas aux PVC)
kubectl -n dev delete statefulset devbox
kube/systems/deploy.sh apply devbox
kubectl -n dev get pvc home-devbox-0     # Bound, le même qu'avant
```

## Utiliser

```bash
ssh -A dev@devbox.<tailnet>.ts.net
```

`-A` (agent forwarding) : `git push` vers GitHub avec la clé de ton PC, **sans
jamais copier de clé privée** dans la devbox. Dans `~/.ssh/config` côté PC :

```
Host devbox
  HostName devbox.<tailnet>.ts.net
  User dev
  ForwardAgent yes
  ServerAliveInterval 30
```

- **VS Code / Cursor** : « Remote-SSH: Connect to Host… » → `devbox`.
- **Claude Code** : `claude` dans un `tmux` (`tmux new -s claude`, `Ctrl-b d` pour
  détacher) → la session survit à la déconnexion SSH. `tmux a -t claude` pour revenir.
  Lancer `claude` **dans un dossier projet** (`cd ~/workspace/talos && claude`), pas dans `~` :
  Claude Code ne mémorise **jamais** la confiance accordée au HOME (re-demandée à
  chaque lancement), alors qu'elle est retenue dans `~/.claude.json` pour un sous-dossier.
- **Claude Remote Control** (sessions pilotées depuis claude.ai / l'app mobile) : tourne
  **tout seul** dès le boot du pod, voir [ci-dessous](#claude-remote-control). Ne plus
  lancer `claude rc` à la main dans un shell SSH.
- **Voir une app dans le navigateur du PC** : la devbox ne publie rien, on passe par
  le tunnel SSH : `ssh -N -L 3000:localhost:3000 devbox`.
- **Voir une app depuis Claude** : voir [ci-dessous](#voir-une-app-depuis-claude-navigateur-mcp).
- **Bases** : `$MONGO_URI`, `$REDIS_URL`, `$OLLAMA_HOST`, `$LEGIDATA_DATABASE_URL` et `$DEVBOX_PG_URL`
  (Postgres `devbox-pg`, **sans base** : ajouter `/warehouse`, `/ml` ou `/etl`) sont dans l'environnement :
  `mongosh "$MONGO_URI"`, `redis-cli -u "$REDIS_URL" ping`, `curl $OLLAMA_HOST/api/tags`,
  `psql "$LEGIDATA_DATABASE_URL"`, `psql "$DEVBOX_PG_URL/ml"`. Côté legidata, l'entrée
  depuis la devbox est ouverte par les CNP de ce repo-là (`legidata-pg`, `legidata-api`).
- **Paquets** : `sudo apt install …` marche, mais vit dans le rootfs **éphémère**
  (perdu au redémarrage du pod). Pour le garder : l'ajouter au
  [`image/Dockerfile`](./image/Dockerfile) (→ rebuild auto). Les outils installés dans
  le HOME (`~/.local`, `npm i -g --prefix ~/.local`, `pipx`, caches) **persistent**.
- **Python** : `python3.10` … `python3.14` (uv, `/opt/python`), `uv`, `pipx` et `poetry` (épinglés,
  `/opt/pipx`) sont dans l'image ; `python3` reste celui d'Ubuntu. **Poetry choisit seul** le
  `python3.X` compatible avec le `pyproject.toml` (sinon `poetry env use python3.12`). Les
  `pipx install` de l'user (`~/.local`) et les venvs poetry (`~/.cache/pypoetry`) persistent.
- **Node** : 24 par défaut ; **20 et 22** dans `/opt/node/<majeur>` : `nodeuse 20` (shell courant),
  `nodeuse 24` pour revenir. Commande isolée (Claude, script) : `PATH=/opt/node/20/bin:$PATH yarn …`.
- **Playwright** : les dépendances système (chromium, firefox, webkit) sont dans l'image ;
  les **navigateurs** vont sur le PVC (`~/.cache/ms-playwright`, persistant) :
  `npx playwright install` (ou `playwright install` côté Python) une fois par version,
  **sans** `install-deps` (déjà fait). Ménage des vieilles versions : `npx playwright uninstall`.
- **Shell : zsh** par défaut (image). `/etc/zsh/zshenv` charge le même env que bash
  (`MONGO_URI`, `PATH`…). Oh My Zsh s'installe dans le HOME (persistant) ; `chsh` ne
  tient pas (`/etc/passwd` est dans le rootfs éphémère) → changer `useradd -s` du Dockerfile.

## Claude Remote Control

`claude remote-control` est lancé **par l'entrypoint au boot**, en tant que `dev`, dans
une session tmux détachée `rc` ([`image/devbox-rc`](./image/devbox-rc)) :

- **indépendant de SSH** : lancé à la main dans un shell SSH, RC est un enfant de la
  session ; laptop en veille ou réseau coupé > 3 min (`ClientAliveInterval 30` ×
  `ClientAliveCountMax 6` de [`image/sshd_config`](./image/sshd_config)) → sshd ferme la
  session → SIGHUP → RC meurt. C'était la cause des « crashs » de RC ;
- **relancé s'il s'arrête** (boucle, pause 10 s) ; chaque démarrage/arrêt est horodaté
  avec son code de sortie dans `~/.claude/rc-restarts.log` ;
- **log debug** (`--debug-file`) dans `~/.claude/rc-debug.log` (100 Mo max, copie en
  `.1`) ; ses lignes `WARN`/`ERROR` et les (re)démarrages sont **recopiés dans les logs du
  pod** avec le préfixe `[rc]` (`devbox-rc logs`, lancé par l'entrypoint) : une session
  lancée depuis un projet claude.ai qui reste muette se diagnostique depuis Loki / `kubectl
  logs`, sans exec (fermé exprès sur le connecteur kube) ;
- **dossier de travail** : `CLAUDE_RC_DIR` (ConfigMap `devbox-env`, défaut
  `/home/dev/workspace`). Les sessions lancées depuis claude.ai démarrent là. **Pas le
  HOME** : Claude n'y mémorise jamais la confiance, RC resterait bloqué au boot sur
  « Trust /home/dev? [y/N] ». La confiance du dossier est demandée **une seule fois**
  (premier boot) puis retenue dans `~/.claude.json` ;
- **les repos vivent dans `~/workspace`** (`~/workspace/talos`, …) pour être dans le
  périmètre des sessions RC ; des liens `~/<repo> → workspace/<repo>` gardent les anciens
  chemins valides ;
- filet de sécurité : chaque shell SSH interactif relance `devbox-rc` si la session tmux
  a disparu (no-op sinon).

```bash
devbox-rc status        # actif ? + fin de la console, 5 derniers (re)démarrages, WARN/ERROR récents, état du login claude.ai
devbox-rc login         # connecté à claude.ai ? date d'expiration du login
tmux a -t rc            # voir la console — sortir avec Ctrl-b d (Ctrl-C relance RC)
devbox-rc restart       # tuer et relancer
```

La confiance de `CLAUDE_RC_DIR` est écrite par l'entrypoint (cf. ci-dessous) : plus de
question « Trust …/workspace? » au premier boot. Prérequis : être connecté
(`claude auth login`, cf. § Secrets).

L'entrypoint réécrit aussi à chaque boot (jq, idempotent) la config Claude Code de `dev` :

- MCP utilisateur `desktop-commander` → `/usr/local/bin/desktop-commander`, version
  **épinglée** dans le [`Dockerfile`](./image/Dockerfile) (`DESKTOP_COMMANDER_VERSION`) ;
- plugin claude.ai `desktop-commander@synced` **désactivé** (`~/.claude/settings.json`) :
  il lançait `npx -y @wonderwhy-er/desktop-commander@latest` à chaque session (~230 Mo,
  version non maîtrisée, réseau requis au démarrage). Ses skills disparaissent, ses
  outils MCP restent (via le binaire épinglé) ;
- **pas de prompt de permission** : `permissions.defaultMode: "auto"`
  (`~/.claude/settings.json`), et la confiance du dossier `CLAUDE_RC_DIR`
  (`~/.claude.json`). Voir [ci-dessous](#claude-sans-prompts-de-permission).

## Claude sans prompts de permission

La devbox est **dédiée à Claude** et isolée (CNP, pas de token SA, Secret SSH en lecture
seule) : Claude Code y tourne en mode **`auto`**. Pas de prompt : un **classifieur** relit
chaque action (commande, écriture, fetch, écriture dans `.git`/`.claude`…) avant
exécution et bloque celles qui sont risquées ou hors de la demande (exfiltration, auto-
modification de la config Claude, action destructrice non demandée…). Après 3 blocages
d'affilée (ou 20 dans la session), Claude Code repasse en prompts ; approuver relance auto.

| Où | Comment |
| -- | ------- |
| `claude` lancé en SSH | `defaultMode` du `~/.claude/settings.json` (réécrit à chaque boot ; c'est aussi le défaut de Claude Code ≥ 2.1.283, écrit explicitement pour ne pas en dépendre) |
| Sessions Remote Control (claude.ai, app mobile) | `claude remote-control --permission-mode auto` ([`image/devbox-rc`](./image/devbox-rc)) ; modifiable ensuite depuis l'app |
| Action bloquée à tort | `/permissions` → onglet *Recently denied* → `r` pour la relancer avec approbation manuelle |

**Pourquoi pas `bypassPermissions`** (aucun contrôle, ni prompt ni classifieur) : le
jugement du modèle reste actif dans les deux modes, mais seul `auto` rattrape une action
issue d'une erreur ou d'une **injection de prompt** (page web, README, dépendance npm).
Ici ça compte : `gh` peut merger sur `main` de talos (= déploiement), les secrets
Mongo/Redis sont lisibles et internet sortant est ouvert. Pour une session ponctuelle :
`claude --permission-mode bypassPermissions` (dialogue d'avertissement au premier
lancement). Claude Code le refuse s'il tourne en root/`sudo`.

**Ce qui demande encore**, quel que soit le mode (doc Claude Code, « actions no mode
auto-approves ») :

- une règle `ask` explicite (settings user ou `.claude/settings*.json` d'un repo cloné) ;
- les connecteurs claude.ai qu'une organisation a mis en `ask` ;
- `AskUserQuestion` et les outils MCP qui exigent une interaction ;
- les `rm`/`rmdir` reconnus sur des chemins critiques ;
- les garde-fous de messagerie entre sessions.

**Risques résiduels** (le classifieur réduit, n'élimine pas) :

- **secrets du pod** : `MONGO_URI`/`REDIS_*` (`~/.devbox-env`), login Claude
  (`~/.claude/`), `gh` connecté (token GitHub avec les droits du compte), agent SSH
  forwardé pendant une session `ssh -A` → lisibles par toute commande ;
- **réseau** : internet sortant ouvert (443/80/22) ; écriture sur Mongo (user `dev`),
  Redis, Ollama. Le cluster reste fermé par la CNP (kube-apiserver, nodes, monitoring,
  Longhorn : timeout), et `automountServiceAccountToken: false` ;
- **GitHub** : push/PR/merge sur tout repo accessible au token `gh`. À borner côté
  GitHub (token fine-grained limité aux repos voulus, protection de branche) ;
- **PVC** : seul `/home/dev` persiste → pousser souvent.


## Voir une app depuis Claude (navigateur MCP)

Le connecteur navigateur ([`../../mcp-browser`](../../mcp-browser/README.md)) joint la devbox sur **trois plages
de ports seulement**, `3000-3009` et `5173-5179` (fronts ; Vite prend le port suivant si 5173 est occupé) et
`4000-4009` (API), soit jusqu'à 27 apps ouvertes en même temps (CNP des deux côtés + `--allowed-origins`). Pas le 22, pas les autres
ports. URL à donner à Claude : `http://devbox.dev.svc.cluster.local:<port>`, par ex. `:3000`, `:5173` ou `:4000`.

Deux conditions côté app :

1. **Écouter sur `0.0.0.0`**, pas `127.0.0.1` (la CNP garde la porte fermée à tout le reste du cluster).
2. **Accepter le Host** `devbox.dev.svc.cluster.local` si le serveur de dev le filtre.

| Outil | Commande |
|-------|----------|
| Vite | `npx vite --host 0.0.0.0 --port 5173` + `server.allowedHosts: ['devbox.dev.svc.cluster.local']` dans `vite.config` |
| Next.js | `next dev -H 0.0.0.0 -p 3000` |
| Node / Express | `app.listen(3000, '0.0.0.0')` |
| Python | `python3 -m http.server 3000 --bind 0.0.0.0` |
| FastAPI / uvicorn | `uvicorn app:app --host 0.0.0.0 --port 4001` |

Autre plage voulue : la changer dans les deux CNP et dans `--allowed-origins` (une origine par port), c'est un changement de code
(règle n°1). Ce que l'app affiche part dans la conversation Claude : ne pas y servir de secrets.

## Vérifier

```bash
kubectl -n dev get pods,pvc
kubectl -n dev logs statefulset/devbox      # "[devbox] sshd prêt (port 22)"
kubectl -n tailscale get pods -l tailscale.com/parent-resource-ns=dev

ssh devbox 'devbox-rc status && claude mcp list | grep desktop-commander'   # « actif », « ✔ Connected »
ssh devbox 'node -v && claude --version && mongosh "$MONGO_URI" --quiet --eval "db.runCommand({ping:1}).ok" && redis-cli -u "$REDIS_URL" ping'
ssh devbox 'for v in 3.10 3.11 3.12 3.13 3.14; do python$v -V; done; /opt/node/20/bin/node -v; /opt/node/22/bin/node -v'
ssh devbox 'psql "$DEVBOX_PG_URL/warehouse" -Atc "select current_user, version()" && psql "$DEVBOX_PG_URL/ml" -Atc "select datname from pg_database"'
kubectl -n dev get cluster.postgresql.cnpg.io devbox-pg     # STATUS « Cluster in healthy state »
kubectl -n dev get database.postgresql.cnpg.io              # APPLIED true
```

Les flux **refusés** (c'est le test qui compte) :

```bash
ssh devbox 'curl -m 5 -sk https://kubernetes.default.svc'                 # timeout ✅
ssh devbox 'curl -m 5 -s http://kps-grafana.monitoring.svc'               # timeout ✅
ssh devbox 'curl -m 5 -s http://longhorn-frontend.longhorn-system.svc'    # timeout ✅
```

Le navigateur MCP, et lui seul, voit les ports d'apps (avec `python3 -m http.server 3000 --bind 0.0.0.0` lancé
dans la devbox) : dans Claude, « ouvre http://devbox.dev.svc.cluster.local:3000 » → la liste du dossier.

Flux bloqué inattendu → Hubble :
`kubectl -n kube-system exec ds/cilium -- hubble observe --namespace dev --verdict DROPPED --last 50`

## Ressources (priorité au poste de dev)

La devbox est le **cœur du repo** : elle a sa propre PriorityClass
**`devbox-critical`** (50000), **juste sous `mongodb-critical`** et au-dessus des autres
`systems/*` (cf. [`../../priorityclasses`](../../priorityclasses/README.md)).

| | request | limit | Pourquoi |
|---|---|---|---|
| mémoire | **4Gi** | **14Gi** | socle garanti pour plusieurs sessions Claude Code + LSP + build (pic mesuré 2,9Gi sur 30 j) ; le kubelet/l'OOM-killer visent d'abord les pods au-delà de leur request ou à petite request |
| CPU | 500m | 6 | un build ne doit pas affamer le node |

Budget mémoire du node (mono-node, ~30,6Gi *allocatable*). Le 2026-10-29 les requests
atteignaient **~30,3Gi (≈ 101 %)** avec l'arrivée de legidata, portfolio et langfuse ;
requests ramenées au pic mesuré + marge : mongod **4Gi** (+~0,6Gi sidecars), **devbox 4Gi**,
ollama 512Mi, redis 128Mi, **devbox-pg 512Mi** (plancher CNPG = `shared_buffers`) → **~20,4Gi (≈ 68 %)** pour tout le node. Contrôle :

```bash
kubectl describe node | sed -n '/Allocated resources/,/Events/p'   # memory requests < ~85 %
kubectl top pod -n dev devbox-0
```

Monter encore la devbox = **reprendre la RAM ailleurs** (mongod en premier tant
qu'il est mono-membre), pas surcharger le node : au-delà de ~85 % de requests, le
moindre rolling update (grafana, operator…) ne schedule plus.

### Appliquer le rééquilibrage (ordre important)

> Depuis le **PC** (pas depuis la devbox : l'étape 4 recrée `devbox-0` et coupe les
> sessions SSH — sauvegarder/commit le travail en cours avant).

```bash
# 1. La PriorityClass d'abord (un pod qui référence une classe inexistante est rejeté)
kubectl apply -f kube/priorityclasses/priorityclasses.yaml
kubectl get priorityclass devbox-critical

# 2. MongoDB 16Gi → 10Gi : l'opérateur recrée mongodb-0 (coupure DB ~1-2 min)
kubectl apply -f kube/systems/mongodb/mongodb.yaml
kubectl -n mongodb get pods -w                 # mongodb-0 4/4 Running
kubectl -n mongodb get mongodbcommunity mongodb # PHASE Running

# 3. Ollama request 2Gi → 1Gi
kubectl apply -f kube/systems/ollama/ollama.yaml

# 4. Devbox (priorité + 6Gi/14Gi) — recrée devbox-0, PVC conservé
kube/systems/deploy.sh apply devbox
kubectl -n dev rollout status statefulset/devbox
kubectl -n dev get pod devbox-0 -o jsonpath='{.spec.priorityClassName} {.spec.containers[0].resources}{"\n"}'
```

### Agrandir le PVC

`volumeClaimTemplates` est immuable : on patche le **PVC** (Longhorn étend en ligne, sans
redémarrage). 50Gi → **100Gi** avec plusieurs gros projets (`node_modules`, venv torch,
navigateurs Playwright, caches). Vérifier d'abord la place libre côté Longhorn (mono-node) :

```bash
kubectl -n longhorn-system get nodes.longhorn.io -o wide          # stockage dispo / planifié
kubectl -n dev patch pvc home-devbox-0 -p '{"spec":{"resources":{"requests":{"storage":"100Gi"}}}}'
kubectl -n dev get pvc home-devbox-0 -w                           # CAPACITY 100Gi
```

(Patch à la main **documenté** : la taille vit dans le PVC, pas dans le StatefulSet. Le
`Cluster` `devbox-pg`, lui, porte sa taille dans `postgres.yaml`.)

## Dépannage

| Symptôme | Cause probable / fix |
| -------- | -------------------- |
| `Permission denied (publickey)` | Secret `devbox-ssh` absent/vide (cf. `kubectl logs` : « ATTENTION ») → recréer puis `rollout restart` |
| Pod `ContainerCreating` | Secret `devbox-ssh` ou `devbox-secrets` absent (`kubectl -n dev describe pod devbox-0`) |
| `ImagePullBackOff` | Image jamais poussée (`yarn devbox:build`), Secret `ghcr-pull` absent, ou PAT sans `read:packages` / expiré |
| Device `devbox` absent du tailnet | ns `tailscale` pas en PSA `privileged` (proxy L4 en `FailedCreate`) ou Service pas recréé après changement d'annotations |
| Connexion refusée, pod `Running` | ACL pas à jour (`tag:k8s-devbox` / grant tcp:22) |
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | Clés d'hôte régénérées (PVC neuf) → retirer l'ancienne entrée de `~/.ssh/known_hosts` |
| `MONGO_URI` vide en SSH | `~/.devbox-env` réécrit au démarrage : après un changement de Secret, `rollout restart` |
| RC « crashe » de temps en temps | Lancé à la main dans un shell SSH (meurt avec la session) → ne plus lancer `claude rc`, utiliser celui de tmux (`devbox-rc status`). Arrêts réels : `~/.claude/rc-restarts.log` |
| `devbox-rc status` actif mais RC absent de claude.ai | Bloqué sur une question (confiance du dossier, login) → `tmux a -t rc` |
| Fil de projet « sur l'ordinateur » qui ne répond pas, passe hors ligne ~1 h après chaque message | La session reçoit le message puis reste inactive (process ~280 Mo, CPU nul) et RC la met en pause au bout d'1 h. Cause dans `kubectl -n dev logs devbox-0 \| grep '\[rc\]'` (Loki : `{namespace="dev",pod="devbox-0"} \|= "[rc]"`) ou `devbox-rc status` : `bridge spawn root has unexpected owner or mode` = `~/.claude/bridge-spawn` accessible au groupe (remis en 700 par l'entrypoint, sinon `chmod 700 ~/.claude ~/.claude/bridge-spawn` puis `devbox-rc restart`, lesson.md § 45) ; sinon invite de permission en attente (à approuver dans le fil), erreur d'API / de login |
| `git fetch` : « UNPROTECTED PRIVATE KEY FILE », `Permission denied (publickey)` | Clé privée de `~/.ssh` lisible par le groupe (660) → `~/.ssh` remis en 700 et ses fichiers en 600 par l'entrypoint à chaque boot ; à la main : `chmod 700 ~/.ssh && chmod 600 ~/.ssh/id_*`. Ne pas remettre de `fsGroup` sur le pod (lesson.md § 44) |
| `git commit` : « Author identity unknown » | Identité git portée par `GIT_AUTHOR_*` / `GIT_COMMITTER_*` du ConfigMap `devbox-env` (pas de `~/.gitconfig`) → vérifier `env \| grep GIT_` ; après un changement du ConfigMap, `rollout restart` |
| `claude` redemande « trust this folder » à chaque fois | Lancé depuis `~` : la confiance du HOME n'est jamais persistée → lancer depuis `~/<projet>` |
| Claude redemande des permissions | Auto mis en pause après des blocages répétés (approuver relance auto), `jq .permissions ~/.claude/settings.json` (`defaultMode`), règle `ask` dans un `.claude/settings*.json` du projet, ou `--permission-mode` passé à la main ; sessions RC : `devbox-rc restart` |
| Fil sur la devbox qui s'arrête aussitôt : `oauth_login_expired` ; `devbox-rc status` → « PAS CONNECTÉ », devbox absente de claude.ai | Login claude.ai expiré (date limite atteinte, tokens vidés) → `claude auth login` en tant que `dev` (URL à ouvrir dans le navigateur du PC, code à coller) ; RC redémarre seul dans les 30 s (lesson.md § 46) |
| `/remote-control` : « requires a full-scope login token » | `CLAUDE_CODE_OAUTH_TOKEN` présent (`env \| grep CLAUDE`) → le retirer du Secret (`kubectl -n dev patch secret devbox-secrets --type=json -p '[{"op":"remove","path":"/data/CLAUDE_CODE_OAUTH_TOKEN"}]'`), `rollout restart`, puis `/login` dans la devbox |
| Sessions coupées, `kubectl -n dev describe pod devbox-0` → `OOMKilled` | Limit 14Gi atteinte (builds/tests parallèles) → réduire le parallélisme, ou monter la limit en reprenant de la RAM ailleurs (cf. § Ressources) |
| Mongo/Redis injoignables | CNP : labels `app=mongodb-svc` / `app=redis` des pods cibles (`kubectl get pods --show-labels`) |
| `DEVBOX_PG_URL` vide | absent de `devbox-secrets` (créé avant `devbox-pg`) → recréer le Secret (§ Secrets) puis `rollout restart` |
| `poetry install` : « Current Python version is not allowed » | Aucun `python3.X` compatible : vérifier `ls /usr/local/bin/python3.*`, sinon `poetry env use python3.1x` |
| `yarn` demande « Corepack is about to download » | Shell sans `/etc/profile.d/devbox.sh` (`COREPACK_ENABLE_DOWNLOAD_PROMPT=0`) |

## Désinstaller

```bash
kubectl -n dev delete svc devbox-ssh-ts             # device tailnet
kubectl delete -f kube/systems/devbox/networkpolicy.yaml
kubectl delete -f kube/systems/devbox/postgres-networkpolicy.yaml
kubectl delete -f kube/systems/devbox/postgres.yaml   # ⚠️ supprime aussi le PVC de devbox-pg (bases perdues)
kubectl -n dev delete statefulset devbox
kubectl -n dev delete pvc home-devbox-0             # ⚠️ DÉTRUIT le workspace (code non poussé !)
kubectl delete namespace dev
```
