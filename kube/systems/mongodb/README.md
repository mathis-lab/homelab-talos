# MongoDB — replica set stateful (3 membres) sur Talos

Base de données MongoDB **hautement disponible** déployée avec l'**opérateur
officiel MongoDB Community Kubernetes Operator**, en **replica set à 3 membres**
(1 primary + 2 secondaries). Persisté sur **Longhorn**, monitoré par le
**kube-prometheus-stack** (exporter Percona en sidecar + ServiceMonitor +
dashboard Grafana), et accessible **hors cluster** depuis le tailnet en TLS via
**split-horizon** (l'URI `?replicaSet=` marche avec failover).

- [`community-operator-values.yaml`](./community-operator-values.yaml) : values
  Helm de l'opérateur.
- [`mongodb.yaml`](./mongodb.yaml) : la ressource `MongoDBCommunity` (replica set,
  users SCRAM, stockage Longhorn, TLS + horizons) + exporter sidecar + Service/ServiceMonitor.
- [`tls.yaml`](./tls.yaml) : CA privée cert-manager + cert serveur (SAN internes + Tailscale).
- Exposition **Tailscale** (TCP/L4) : [`../../tailscale/expose-tcp.yaml`](../../tailscale/expose-tcp.yaml).
- **Aucune** autre exposition : plus de NodePort LAN (l'horizon `lan` annonçait le
  domaine public `mathis-garcia.fr`). Tailnet uniquement.
- [`mongo-express.yaml`](./mongo-express.yaml) : UI web d'admin (exposée Tailscale + Homepage).
- [`restore-staging.yaml`](./restore-staging.yaml) + [`restore-job.yaml`](./restore-job.yaml) :
  dump/restore **in-cluster** via PVC Longhorn + Job `mongorestore` (gros volumes).
- Tout vit dans le namespace **`mongodb`**.

## Pourquoi l'opérateur (et pas le chart Bitnami)

> ⚠️ **Le chart Bitnami MongoDB est déprécié depuis août/sept. 2025** (rachat
> Broadcom → modèle payant « Bitnami Secure »). Les images publiques ont été
> déplacées vers `docker.io/bitnamilegacy/*`, **sans plus aucun patch de
> sécurité**, et les charts pointent sur l'ancien chemin → déploiements cassés.
> Pour une base de données stateful, c'est rédhibitoire.

On utilise donc l'**opérateur officiel MongoDB Inc.** Modèle « opérateur + CRD » :
on installe le contrôleur une fois, puis on décrit l'état voulu dans une ressource
`MongoDBCommunity`. L'opérateur s'occupe de :

| Géré par l'opérateur | Détail |
|----------------------|--------|
| Replica set | init + élection du primary, jonction des secondaries |
| StatefulSet + PVC | un pod `mongodb-0/-1/-2`, un volume Longhorn `data-volume` par membre |
| Auth SCRAM | users déclarés dans la CR, credentials dérivés automatiquement |
| Chaîne de connexion | un Secret généré par user (`connectionString.standard`) |
| Upgrades | rolling upgrade géré par l'opérateur quand on bump `spec.version` |

> Le « mongo exporter » n'est **pas** fourni par l'opérateur : on l'ajoute
> nous-mêmes en **sidecar Percona** (cf. `mongodb.yaml`).

---

## Prérequis

- **Longhorn** installé (StorageClass `longhorn`) — cf. `../../longhorn`.
- **kube-prometheus-stack** installé (CRD `ServiceMonitor`) — cf. `../../monitoring`.
  Sans lui, ne pas appliquer le `ServiceMonitor` (le reste fonctionne).
- **cert-manager** installé — cf. `../../cert-manager`. Requis pour le TLS du
  replica set (on crée une CA privée dédiée, cf. `tls.yaml`).
- **Tailscale operator** installé — cf. `../../tailscale`. Requis pour l'accès
  externe (un device tailnet par membre, cf. `../../tailscale/expose-tcp.yaml`).
  ⚠️ Le ns `tailscale` doit être en **PSA `privileged`** (`../../tailscale/namespace.yaml`) :
  les proxies TCP/L4 sont privilégiés, sinon ils restent bloqués (cf. ci-dessous).
- **Helm** (repo `mongodb`).

> ℹ️ **Mono-node aujourd'hui.** Les 3 membres cohabitent sur le node unique (pas
> d'anti-affinité stricte) : ça valide la conf, mais ce n'est pas de la vraie HA
> tant qu'on n'est pas à 3 nodes (voir [Scaling](#scaling-1--3-nodes)).

---

## Déployer

> À lancer depuis la **racine du projet** (`/home/ubuntu/talos`).

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. Repo Helm + namespace
helm repo add mongodb https://mongodb.github.io/helm-charts
helm repo update
kubectl create namespace mongodb

# 2. Opérateur (installe les CRD + le contrôleur)
# Version épinglée. L'opérateur Community évolue peu (MongoDB pousse son
# successeur mongodb/mongodb-kubernetes) : une migration d'opérateur serait un
# chantier dédié.
helm upgrade --install community-operator mongodb/community-operator --version 0.13.0 \
  -n mongodb -f kube/systems/mongodb/community-operator-values.yaml
kubectl -n mongodb rollout status deploy/mongodb-kubernetes-operator

# 3. Secrets de mots de passe (HORS git). Garde le mot de passe admin : il te
#    faudra pour te connecter. L'opérateur dérive le reste tout seul.
#    /!\ Hex (URL-safe) : le mot de passe monitoring est injecté dans une URI
#    par le sidecar exporter ; un mdp base64 (+ / =) casserait l'URI.
kubectl -n mongodb create secret generic mongodb-admin-password \
  --from-literal=password="$(openssl rand -hex 24)"
kubectl -n mongodb create secret generic mongodb-monitoring-password \
  --from-literal=password="$(openssl rand -hex 24)"
# Compte `dev` (devbox + PC via le tailnet), cf. users dans mongodb.yaml. AVANT
# l'apply de mongodb.yaml : un passwordSecretRef manquant bloque la réconciliation.
kubectl -n mongodb create secret generic mongodb-dev-password \
  --from-literal=password="$(openssl rand -hex 24)"

# 4. TLS : CA privée + cert serveur (cert-manager). La CR lit la CA directement
#    dans mongodb-tls (clé ca.crt, caCertificateSecretRef) : plus de ConfigMap à créer.
kubectl apply -f kube/systems/mongodb/tls.yaml
kubectl -n mongodb wait --for=condition=Ready certificate/mongodb-server --timeout=120s

# 4 bis. PriorityClasses du cluster — À APPLIQUER AVANT mongodb.yaml : la CR
#        référence priorityClassName=mongodb-critical ; si la classe n'existe pas,
#        l'admission REJETTE les pods. (cf. ../../priorityclasses)
kubectl apply -f kube/priorityclasses/priorityclasses.yaml

# 5. Le replica set + exporter + ServiceMonitor (TLS + split-horizon)
#    Inclut : priorityClassName (survie), mongod mémoire request==limit (anti-OOM),
#    et un PodDisruptionBudget (maxUnavailable:1 → quorum préservé en maintenance).
kubectl apply -f kube/systems/mongodb/mongodb.yaml
kubectl -n mongodb get mongodbcommunity mongodb -w   # PHASE doit passer Running

# Cluster DÉJÀ déployé avec l'ancien caConfigMapRef : ré-appliquer mongodb.yaml
# suffit (l'opérateur re-réconcilie le TLS, rolling restart possible des membres) ;
# la ConfigMap mongodb-ca devient inutile → la supprimer une fois PHASE=Running.

# 6. Exposition Tailscale : un device tailnet par membre (mongodb-0/-1/-2)
kubectl apply -f kube/tailscale/expose-tcp.yaml

# Les proxies sont créés dans le ns "tailscale" (PAS "mongodb") par l'operator :
kubectl -n mongodb get svc | grep -- -ext     # Services exposés (+ status ProxyCreated)
kubectl -n tailscale get sts,pods | grep mongodb   # 1 StatefulSet + 1 pod proxy par membre

kubectl -n mongodb get pods,pvc
```

> 🔧 **Si les proxies restent `0/1`** avec un event `FailedCreate ... violates
> PodSecurity "baseline": privileged` : le ns `tailscale` n'est pas en PSA
> `privileged`. Appliquer `../../tailscale/namespace.yaml`, puis supprimer les
> StatefulSets proxy bloqués pour qu'ils se recréent :
> ```bash
> kubectl apply -f kube/tailscale/namespace.yaml
> kubectl -n tailscale delete sts -l tailscale.com/parent-resource-ns=mongodb
> ```

> ⚠️ Si tu changes de tailnet : aligner **trois** endroits — `replicaSetHorizons`
> (`mongodb.yaml`), les `dnsNames` (`tls.yaml`) et les hostnames Tailscale
> (`../../tailscale/expose-tcp.yaml`).

> **Migration 2026-10 — retrait de l'horizon `lan` + compte `dev`** (cluster existant) :
> ```bash
> kubectl -n mongodb create secret generic mongodb-dev-password \
>   --from-literal=password="$(openssl rand -hex 24)"
> kubectl apply -f kube/systems/mongodb/tls.yaml        # SAN sans le domaine public
> kubectl apply -f kube/systems/mongodb/mongodb.yaml    # horizons + user dev (rs.reconfig par l'agent)
> kubectl -n mongodb get mongodbcommunity mongodb -w     # PHASE Running
> # Les NodePorts LAN : supprimés du repo, à retirer du cluster
> kubectl -n mongodb delete svc mongodb-0-lan mongodb-1-lan mongodb-2-lan --ignore-not-found
> kubectl -n mongodb get svc -o wide | grep -i nodeport   # → rien
> ```

Les 3 pods (`mongodb-0/-1/-2`) passent `Running` (conteneurs `mongod`, `mongodb-agent`,
`mongodb-exporter`). Vérifier le replica set (TLS requis → `mongosh --tls`) :

```bash
ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password \
  -o jsonpath='{.data.password}' | base64 -d)

kubectl -n mongodb exec mongodb-0 -c mongod -- \
  mongosh --tls --tlsAllowInvalidCertificates \
  -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
  --eval 'rs.status().members.forEach(m => print(m.name, m.stateStr))'
# attendu : un PRIMARY + deux SECONDARY
```

---

## Se connecter

### Depuis le cluster (app interne)

TLS est en mode **`optional`** (`preferTLS`) → en interne, **l'URI classique en
clair suffit** (pas de cert à fournir), avec les **noms internes** :

```
mongodb://admin:<pwd>@mongodb-0.mongodb-svc.mongodb.svc.cluster.local:27017,mongodb-1.mongodb-svc.mongodb.svc.cluster.local:27017,mongodb-2.mongodb-svc.mongodb.svc.cluster.local:27017/?replicaSet=mongodb&authSource=admin
```

> Le mot de passe admin : `kubectl -n mongodb get secret mongodb-admin-password -o jsonpath='{.data.password}' | base64 -d`.

L'opérateur génère aussi un Secret de connexion **par user** si tu préfères le monter
directement (il contient une URI avec `ssl=true` — TLS, mais le plaintext marche aussi) :

```bash
kubectl -n mongodb get secret mongodb-admin-admin \
  -o jsonpath='{.data.connectionString\.standard}' | base64 -d; echo
```

Pour une app dédiée, ajouter un user applicatif dans `spec.users` (rôle `readWrite`
sur sa base) plutôt qu'`admin`. Pour chiffrer aussi en interne : ajouter `tls=true`
+ la CA (clé `ca.crt` du secret `mongodb-tls`).

### Depuis un autre PC (tailnet) — replica set + TLS

C'est ici que le **split-horizon** entre en jeu : connecté via les noms Tailscale,
le driver reçoit en retour ces mêmes noms (et pas les noms internes `…svc.cluster.local`
qui ne résoudraient pas dehors) → l'URI `?replicaSet=` fonctionne **avec failover**.

Le PC doit être membre du tailnet ET faire confiance à la CA privée. Récupérer la CA :

```bash
kubectl -n mongodb get secret mongodb-tls \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > mongodb-ca.crt
```

Puis se connecter (adapter le domaine du tailnet) :

```bash
ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password \
  -o jsonpath='{.data.password}' | base64 -d)

mongosh "mongodb://admin:$ADMIN_PWD@mongodb-0.tailnet-xxxx.ts.net:27017,mongodb-1.tailnet-xxxx.ts.net:27017,mongodb-2.tailnet-xxxx.ts.net:27017/?replicaSet=mongodb&authSource=admin&tls=true" \
  --tlsCAFile mongodb-ca.crt
```

> Le **TLS est obligatoire** : sans lui, MongoDB ne sait pas quel horizon servir
> (matching par SNI) et renverrait les noms internes → échec. C'est la cause
> classique du « l'URI replica set ne marche pas dehors ». On ne peut donc pas
> retirer `tls=true` ; on peut en revanche éviter le flag `--tlsCAFile` (voir ci-dessous).

#### Variantes d'URI (compatibilité « URI seule »)

Le `--tlsCAFile` ci-dessus est un flag CLI peu pratique quand un outil/une app
n'accepte **qu'une** connection string. Deux façons de s'en passer.

**B — Faire confiance à la CA une fois sur la machine (URI nue).** On installe la
CA une fois, ensuite l'URI ne référence plus la CA du tout (juste `tls=true`).

```bash
# Récupérer la CA (une fois)
kubectl -n mongodb get secret mongodb-tls \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > mongodb-ca.crt

# mongosh : Node n'utilise PAS le trust store de l'OS → variable d'env dédiée
export NODE_EXTRA_CA_CERTS=$PWD/mongodb-ca.crt
mongosh "mongodb://admin:<pwd>@mongodb-0.tailnet-xxxx.ts.net:27017,mongodb-1.tailnet-xxxx.ts.net:27017,mongodb-2.tailnet-xxxx.ts.net:27017/?replicaSet=mongodb&tls=true&authSource=admin"

# Drivers qui utilisent le trust store OS (Linux) : l'ajouter une fois
sudo cp mongodb-ca.crt /usr/local/share/ca-certificates/mongodb-ca.crt
sudo update-ca-certificates
```

→ URI **100 % standard**, sans CA dedans. Validation TLS complète conservée. Coût :
un setup par machine/image (la variable `NODE_EXTRA_CA_CERTS` pour tout ce qui est Node).

**C — URI autonome sans CA (compromis homelab).** Pour du « copier-coller qui marche
partout » sans rien installer :

```
mongodb://admin:<pwd>@mongodb-0.tailnet-xxxx.ts.net:27017,mongodb-1.tailnet-xxxx.ts.net:27017,mongodb-2.tailnet-xxxx.ts.net:27017/?replicaSet=mongodb&tls=true&tlsAllowInvalidCertificates=true&authSource=admin
```

→ aucune CA, aucun flag, marche partout. **Mais** : plus de **vérification de
l'identité serveur** côté Mongo (risque MITM en théorie). Acceptable **uniquement**
ici parce que le transport passe par **Tailscale** (WireGuard chiffré + ACL) — c'est
lui qui garantit confidentialité et l'identité du pair. Le flux reste chiffré deux
fois (TLS Mongo + WireGuard) ; on ne désactive QUE la validation du certificat.
À proscrire si MongoDB est un jour exposé **hors** tailnet.

### Compte `dev` (devbox, PC)

Compte non-root (`readWriteAnyDatabase` + `dbAdminAnyDatabase`) pour développer. La
chaîne de connexion **in-cluster** est générée par l'opérateur :

```bash
kubectl -n mongodb get secret mongodb-dev-connection \
  -o jsonpath='{.data.connectionString\.standard}' | base64 -d; echo
```

Depuis le PC, même user via le tailnet (cf. section au-dessus, remplacer `admin` par
`dev`). La devbox reçoit l'URI in-cluster via son Secret `devbox-secrets`
(cf. [`../devbox/README.md`](../devbox/README.md)).

---

## Mongo Express (UI web)

UI d'administration web (`mongo-express.yaml`), connectée au replica set **en
interne, en clair** (URI seed-list → suit le primary). Exposée comme les autres
dashboards : **Ingress Tailscale** + lien **Homepage**.

```bash
export KUBECONFIG=./talos/kubeconfig

# Basic-auth de l'UI (HORS git). Hex non requis ici (pas dans une URI).
kubectl -n mongodb create secret generic mongo-express \
  --from-literal=username=admin \
  --from-literal=password="$(openssl rand -base64 18)"

# Déployer + exposer
kubectl apply -f kube/systems/mongodb/mongo-express.yaml
kubectl apply -f kube/tailscale/ingress-dashboards.yaml   # ajoute l'Ingress mongo-express
kubectl apply -f kube/homepage/homepage.yaml              # ajoute le lien Homepage

kubectl -n mongodb rollout status deploy/mongo-express
```

Accès : **`https://mongo-express.<tailnet>.ts.net`** (ou via la Homepage, groupe
*Infra*). Deux niveaux d'accès : tailnet (ACL `tag:k8s` tcp:443, déjà couvert par
le grant *dashboards*) + **basic-auth** (secret `mongo-express`).

> Pas de changement d'ACL : c'est de l'HTTPS L7 (`tag:k8s` 443), pas un proxy L4.
> Le secret `mongodb-admin-password` (déjà créé pour Mongo) fournit l'accès DB ;
> mongo-express l'admin **toutes** les bases (`ENABLE_ADMIN=true`).

---

## Dump / restore in-cluster (gros volumes)

Pour un **gros** `mongodump` / `mongorestore`, éviter de passer par ton PC
(Tailscale + upload FAI + WiFi) : copier le dump **sur un PVC Longhorn** dans le
cluster, puis lancer `mongorestore` depuis un **Job** qui parle à Mongo en **URI
interne** (clair, pas de cert).

> **Mono-node + RS à 3 membres** : même in-cluster, un restore avec le
> `writeConcern` par défaut (`w: majority`) triple l'I/O disque (primary + 2
> secondaries sur le même NVMe). Le Job ci-dessous force **`w:1`** (ACK primary
> seulement) pour maximiser le débit ; laisser les secondaries rattraper ensuite.

### Prérequis

- Replica set **Running** (section [Déployer](#déployer)).
- Taille du dump connue → éditer `storage` dans `restore-staging.yaml` (décompressé
  + ~20 % marge ; ex. dump 150 Go → `200Gi`).
- Machine admin avec `kubectl` + `KUBECONFIG` ; pour `kubectl cp`, préférer le **LAN
  filaire** (1/2,5 GbE) plutôt que le tailnet depuis un PC WiFi.

### Staging — PVC + copie du dump

> À lancer depuis la **racine du projet**.

```bash
export KUBECONFIG=./talos/kubeconfig

# 1. PVC Longhorn + pod « sleep » pour recevoir le dump
kubectl apply -f kube/systems/mongodb/restore-staging.yaml
kubectl -n mongodb wait --for=condition=Ready pod/mongo-restore-staging --timeout=120s

# 2. Copier le dump sur le PVC (adapter chemins locaux)
#    Cas A — dossier mongodump --gzip (structure dump/db/collection.bson.gz)
kubectl cp ./dump mongodb/mongo-restore-staging:/staging/dump

#    Cas B — archive .tar.gz : copier puis extraire dans le pod staging
kubectl cp ./mon-dump.tar.gz mongodb/mongo-restore-staging:/staging/
kubectl -n mongodb exec mongo-restore-staging -- \
  tar -xzf /staging/mon-dump.tar.gz -C /staging/
#    → ajuster RESTORE_PATH dans restore-job.yaml si le dossier extrait n'est pas /staging/dump

# 3. Libérer le PVC (ReadWriteOnce : staging OU Job, pas les deux)
kubectl -n mongodb delete pod mongo-restore-staging
```

### Lancer le restore (Job)

```bash
# Job mongorestore (mot de passe lu depuis mongodb-admin-password)
kubectl apply -f kube/systems/mongodb/restore-job.yaml
kubectl -n mongodb logs -f job/mongo-restore
```

Flags utiles à ajouter dans `restore-job.yaml` (commande `mongorestore`) selon le
cas :

| Flag | Quand |
|------|-------|
| `--drop` | Écraser les collections existantes avant import |
| `--nsInclude=maBase.*` | Restaurer une seule base |
| `--numInsertionWorkersPerCollection=8` | Plus de parallélisme (monter prudemment) |
| retirer `--gzip` | Dump non compressé |

Pour changer le chemin du dump : éditer `RESTORE_PATH` dans `restore-job.yaml`
(défaut `/staging/dump`).

> **Relancer un restore** : `kubectl -n mongodb delete job mongo-restore`, recréer
> le pod staging si besoin (`kubectl apply -f restore-staging.yaml`), recopier le
> dump, supprimer le pod staging, ré-appliquer le Job.

### Vérifier

```bash
ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password \
  -o jsonpath='{.data.password}' | base64 -d)

# Job terminé
kubectl -n mongodb get job mongo-restore
kubectl -n mongodb logs job/mongo-restore | tail -20

# Données + réplication
kubectl -n mongodb exec mongodb-0 -c mongod -- \
  mongosh -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
  --eval 'rs.status().members.forEach(m => print(m.name, m.stateStr, "lag:", (new Date()-m.optimeDate)/1000, "s"))'
```

Attendu : Job `Complete`, lag secondaries qui redescend après le bulk load. L'oplog
peut monter proche de 100 % pendant l'import — normal (collection capped) tant que
le lag reste en **secondes**, pas en minutes.

### Dump depuis le cluster (backup)

Même logique inverse : Job ou `kubectl exec` sur un pod `mongod` (les outils
`mongodump`/`mongorestore` y sont déjà), sortie vers le PVC staging, puis
`kubectl cp` vers une machine en LAN :

```bash
kubectl apply -f kube/systems/mongodb/restore-staging.yaml
kubectl -n mongodb wait --for=condition=Ready pod/mongo-restore-staging --timeout=120s

ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password \
  -o jsonpath='{.data.password}' | base64 -d)
PRIMARY=$(kubectl -n mongodb exec mongodb-0 -c mongod -- \
  mongosh -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
  --eval 'db.hello().primary')

kubectl -n mongodb exec mongodb-0 -c mongod -- \
  mongodump --uri="mongodb://admin:${ADMIN_PWD}@${PRIMARY}/?authSource=admin&directConnection=true" \
  --gzip --out=/tmp/dump

kubectl cp mongodb/mongodb-0:/tmp/dump mongodb/mongo-restore-staging:/staging/dump
kubectl cp mongodb/mongo-restore-staging:/staging/dump ./dump-backup
```

> Petit dump : `exec` + `/tmp` suffit. Gros dump : préférer un Job + PVC staging
> (même schéma que le restore).

### Désinstaller le staging

```bash
kubectl -n mongodb delete job mongo-restore --ignore-not-found
kubectl -n mongodb delete pod mongo-restore-staging --ignore-not-found
# /!\ supprime le dump sur le PVC :
kubectl -n mongodb delete -f kube/systems/mongodb/restore-staging.yaml
```

---

## Monitoring (Prometheus + Grafana)

L'**exporter Percona** tourne en **sidecar** sur chaque pod (port `:9216`) et se
connecte **en direct au mongod local** (`localhost` + `directConnection=true`,
user `monitoring`) — surtout pas via la chaîne replicaSet, qui ferait pointer les
3 sidecars sur le primary. On obtient ainsi des métriques **par membre** (état,
replication lag…). Le `Service mongodb-metrics` + le `ServiceMonitor mongodb`
(dans `mongodb.yaml`) exposent ces métriques ; Prometheus les découvre tout seul.

> Connexion **en clair** (TLS `optional` côté serveur) : pas de cert à monter dans
> le sidecar. Et host **statique** `localhost` (jamais `$(POD_NAME)`…) : l'opérateur
> réordonne les env par ordre alphabétique → une interpolation `$(POD_NAME)` placée
> après `MONGODB_URI` ne serait pas substituée (cf. `../../../lesson.md`).

```bash
kubectl -n mongodb get servicemonitor mongodb
kubectl -n mongodb get endpoints mongodb-metrics      # doit lister 3 pods:9216
# Prometheus : port-forward svc/kps-kube-prometheus-stack-prometheus 9090 -> /targets
```

> Si `endpoints mongodb-metrics` est vide : le selector `app: mongodb-svc` du
> Service ne matche pas le label des pods. Vérifier le vrai label
> (`kubectl -n mongodb get pods --show-labels`) et ajuster le `selector` dans
> `mongodb.yaml`.

**Dashboards Grafana (harmonisés 2026-06)** : provisionnés dans
`../../monitoring/kube-prometheus-stack-values.yaml` (`grafana.dashboards`). On ne
garde que **3 dashboards alignés** sur notre exporter (Percona `0.43`, schéma
moderne `mongodb_ss_*` ; `--compatible-mode` ne re-mappe qu'une partie en
`mongodb_mongod_*`) :

| Entrée | Source | Couvre |
|--------|--------|--------|
| `mongodb-overview` | grafana.com `20867` | vue d'ensemble (n'utilise que des métriques présentes, 0 lien cassé) |
| `mongodb-collections` | **JSON inline (custom)** | stats **par collection** (`mongodb_top_*`) |
| `mongodb-profiler` | grafana.com `20387` | **slow queries** (`slow_queries_*_total` du profiler-exporter) |

Réappliquer le stack :

```bash
helm upgrade kps prometheus-community/kube-prometheus-stack --version 92.3.0 \
  -n monitoring -f kube/monitoring/kube-prometheus-stack-values.yaml
```

> ⚠️ **Pourquoi pas plus de dashboards.** `2583` (vieux schéma `mongodb_metrics_*`
> / `mongodb_replset_member_*` → absents : panneaux "Document Operations" /
> "Replica Set Metrics" vides), `16490`/`14997` (redondants/partiels) et `14547`
> ("MongoDB Instance Summary" = fork **PMM** : boutons d'en-tête = liens vers
> d'autres dashboards PMM non installés → "marchent à moitié", variables
> `service_name`/`node_name`, métriques `mongodb_mongos_*` absentes, état RS mal lu
> type "STARTUP2" alors que le RS est sain) sont **commentés** dans les values
> ("au cas où"). Audit complet en commentaire au-dessus du bloc.

### Granularité par collection / par requête

L'exporter Percona expose le **par-collection / par-type d'opération** via
`mongodb_top_*` (labels `database`/`collection`, exposé par `--collector.topmetrics`).
Aucun dashboard public ne l'affiche → on a **bâti un dashboard custom** (`mongodb-collections`,
JSON inline dans les values, uid `mongodb-top-collections`) avec ces panneaux. PromQL :
```promql
# Top 10 collections par lectures (find/query)
topk(10, sum by (database,collection) (rate(mongodb_top_queries_count[5m])))
# Top 10 par écritures
topk(10, sum by (database,collection) (rate(mongodb_top_insert_count[5m]) + rate(mongodb_top_update_count[5m]) + rate(mongodb_top_remove_count[5m])))
# Latence moyenne par collection (µs/op)
rate(mongodb_top_queries_time[5m]) / rate(mongodb_top_queries_count[5m])
```
> Le dashboard somme `by (database,collection)` tous membres confondus (le sidecar
> tourne par membre ; les secondaires servent aussi des lectures). Filtre `$database`
> inclus. Métriques vérifiées présentes sur le cluster (ex. `mongodb_top_queries_count`
> sur `local.clustermanager`).

Pour descendre **au niveau requête** (slow queries, ex. `find` sur une collection) :
un 2e sidecar **[`mongodb-profiler-exporter`](https://github.com/andrii29/mongodb-profiler-exporter)**
(port `:9179`) lit `system.profile`. Le profiling est activé **par config**
(persistant) dans `mongodb.yaml` :
```yaml
additionalMongodConfig:
  operationProfiling.mode: slowOp
  operationProfiling.slowOpThresholdMs: 100   # consigne les ops > 100ms
```
- `system.profile` ne se réplique pas → le sidecar lit le **nœud local**
  (`directConnection=true`), un par membre.
- Le user `monitoring` a `readAnyDatabase` pour lire `system.profile` partout.
- Exposé sur le même `Service mongodb-metrics` (port `profiler`/9179) + endpoint
  ajouté au `ServiceMonitor`. Dashboard provisionné : **`20387`** « MongoDB Profiler Exporter »
  (attend `slow_queries_count_total` / `_duration_total` / `_nreturned_total` /
  `_keys_examined_total` / `_docs_examined_total` — sortie de l'exporter andrii29).

> ⚠️ **Dashboard 20387 vide ≠ cassé.** L'exporter crée ses séries `slow_queries_*`
> **à la demande**, par entrée trouvée dans `system.profile`. Sur une DB au repos,
> rien ne dépasse `slowOpThresholdMs` (100 ms) → aucune série → variables
> (`db`/`ns`/`query_hash`/`job`/`instance`) en erreur (triangles rouges) et panneaux
> "No data". C'est **normal**. Pour valider la chaîne :
> ```bash
> export KUBECONFIG=./talos/kubeconfig
> ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password -o jsonpath='{.data.password}' | base64 -d)
> # 1) profiling bien actif ? (attendu : { was: 1, slowms: 100 })
> for p in mongodb-0 mongodb-1 mongodb-2; do
>   kubectl -n mongodb exec $p -c mongod -- mongosh --tls --tlsAllowInvalidCertificates \
>     -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
>     --eval "print('$p', JSON.stringify(db.getProfilingStatus()))"
> done
> # 2) provoquer une op lente pour peupler system.profile et voir le dashboard se remplir
> kubectl -n mongodb exec mongodb-0 -c mongod -- mongosh --tls --tlsAllowInvalidCertificates \
>   -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
>   --eval 'sleep(200); db.getSiblingDB("test").c.find({"$where":"sleep(150)||true"}).itcount()'
> ```

> ⚠️ **PMM QAN ≠ exporter** : le vrai QAN Percona nécessite PMM Server + pmm-agent
> (stack séparée). On a retenu cette voie légère (profiler-exporter) qui reste dans
> ta Grafana actuelle. Ce n'est pas la forme exacte du filtre (`{_id:…}`) que donne
> QAN, mais les requêtes lentes par collection/opération/temps, oui.
> ⚠️ Tag image `andriik/mongodb-profiler-exporter:latest` → **figer** une version.

---

## Résilience / survie (prod)

Trois leviers, déjà câblés dans `mongodb.yaml` :

- **PriorityClass `mongodb-critical`** (`spec…template.spec.priorityClassName`) :
  sous node saturé, le scheduler évince des pods moins prioritaires
  (monitoring/tailscale) pour caser mongod ; le kubelet le tue en dernier. Posée
  **sous** `longhorn-critical` (le stockage survit à la base). Cf. `../../priorityclasses`.
- **QoS — mémoire `request==limit` sur `mongod`** (4Gi/4Gi) : la RAM est
  **incompressible**, ce verrou la réserve et évite l'OOMKill/eviction. Le **CPU
  reste élastique** (request plancher, pas de limit → burst pendant index
  builds/compactions ; le CPU est compressible, on throttle au lieu de tuer).
  ⚠️ Le pod reste QoS **`Burstable`** (pas `Guaranteed`) car l'opérateur injecte
  `mongodb-agent` + des init-containers à `req≠limit` qu'on ne cherche **pas** à
  overrider (fragile entre versions). Viser le `Guaranteed` pod-level n'apporte
  rien de plus ici : **mémoire verrouillée + priorité haute** = la vraie protection.
- **PodDisruptionBudget `mongodb-pdb`** (`maxUnavailable: 1`) : jamais plus d'un
  membre coupé lors d'une disruption **volontaire** (drain, upgrade Talos) → le
  quorum 2/3 tient, zéro coupure d'écriture.
  ⚠️ **Mono-node** : ce PDB **bloque le drain** du node unique au 2ᵉ pod. Pour un
  upgrade Talos en mono-node, `kubectl delete pdb mongodb-pdb -n mongodb` avant,
  ré-appliquer après. Transparent dès 3 nodes (1 membre/node).

> ⚠️ **État actuel (temporaire) : 1 seul membre, `mongod` à 4Gi/4Gi.** 16Gi →
> 10Gi le 2026-10-12, puis 10Gi → 4Gi le 2026-10-29 : working set mesuré ≤ 1,1Gi
> au pic sur 30 j, cache WiredTiger rempli ≤ 0,87Go pour ~36Go de data / ~8,4Go
> d'index (les requests du node dépassaient 100 % de l'allocatable). Le changement
> recrée `mongodb-0` (coupure ~1-2 min, PVC conservé). Si les perfs se dégradent
> sous charge réelle (cache WT saturé, `mongodb_ss_wt_cache_bytes_currently_in_the_cache`
> collé au max ≈ 1,5Go), remonter à 6Gi.

Dimensionnement : `mongod` est à **4Gi/2cpu** (request mémoire 4Gi). Pour une plus
grosse prod, augmenter ces valeurs **et la taille du node** en proportion — c'est
le seul endroit à toucher (le WiredTiger cache ≈ 50 % de la RAM allouée).

> ⚠️ **Plafond mémoire en mono-node.** Les 3 membres cohabitent sur le node unique :
> il faut `members × memory` **bien en dessous** de la RAM *allocatable* du node
> (`kubectl get node <node> -o jsonpath='{.status.allocatable.memory}'`). Sur 32Gi
> (~30,6Gi allocatable), **4Gi/membre** (12Gi total) laisse une marge confortable ;
> viser **6Gi grand max**. Demander p. ex. **16Gi/membre** rend le 2ᵉ pod
> non-schedulable → **deadlock de l'opérateur** (voir ci-dessous). Le `request`
> mémoire est ce qui compte pour le scheduling (`request==limit` ici).

## Débloquer l'opérateur (deadlock `OrderedReady`)

> 🔧 **Symptôme.** Après un changement de ressources/réplicas trop gourmand, un pod
> reste `Pending` (`FailedScheduling: Insufficient memory`), la CR `MongoDBCommunity`
> bloque en `PHASE: Pending`, et l'opérateur boucle indéfiniment sur
> `ReplicaSet is not yet ready, retrying in 10 seconds`. **Corriger la CR puis
> redémarrer l'opérateur ne suffit PAS** : il refuse de re-pousser un template au
> StatefulSet tant que le rollout en cours n'est pas sain.

**Pourquoi c'est coincé** (deux verrous qui se tiennent) :
1. L'opérateur attend que **tous les agents** atteignent l'état but avant de toucher
   au StatefulSet. Un pod `Pending` n'a jamais démarré → son agent ne signale rien →
   l'opérateur ne propage **pas** ta correction de CR (le StatefulSet garde l'ancienne
   taille).
2. `podManagementPolicy: OrderedReady` : le pod `Pending` (ordinal bas) bloque la
   (re)création des ordinaux supérieurs → le rollout ne finit jamais → ce qui maintient
   le verrou 1.

**Réparation (sans perte de données — recréation de pod sur PVC existant).** Le geste
clé : patcher **directement le StatefulSet** (le seul objet que l'opérateur ne
re-synchronise plus tant qu'il est wedgé) à une taille schedulable, *après* avoir
remis la CR à la bonne valeur.

```bash
export KUBECONFIG=./talos/kubeconfig
NS=mongodb; STS=mongodb; PENDING=mongodb-0   # adapter au pod réellement Pending

# 0. Constater
kubectl -n $NS get mongodbcommunity,pods
kubectl -n $NS describe pod $PENDING | sed -n '/Events:/,$p'   # confirme "Insufficient memory"

# 1. Remettre la CR à la config SAINE versionnée (cible correcte AVANT le réveil de
#    l'opérateur ; sinon il rétablit la mauvaise valeur sur le StatefulSet).
kubectl apply -f kube/systems/mongodb/mongodb.yaml

# 2. Patcher DIRECTEMENT le StatefulSet à la taille saine (geste que l'opérateur ne
#    fait pas quand il est wedgé). Aligner la valeur sur la CR (ici 4Gi).
kubectl -n $NS patch sts $STS --type=strategic -p \
  '{"spec":{"template":{"spec":{"containers":[{"name":"mongod","resources":{"requests":{"cpu":"1","memory":"4Gi"},"limits":{"memory":"4Gi"}}}]}}}}'
#    Vérifier que le template est bien redescendu :
kubectl -n $NS get sts $STS \
  -o jsonpath='{range .spec.template.spec.containers[?(@.name=="mongod")]}{.resources}{"\n"}{end}'

# 3. Supprimer le pod Pending → il se recrée sur le nouveau template (4Gi) et schedule.
#    /!\ Sûr : le PVC data-volume-<pod> est conservé, AUCUNE donnée perdue.
kubectl -n $NS delete pod $PENDING

# 4. Suivre la remontée : le pod schedule → Ready → l'agent signale → le verrou saute
#    → l'opérateur reprend la main et roule les autres membres à la bonne taille.
kubectl -n $NS get pods -w        # attendre 3 pods 4/4 Running
kubectl -n $NS get mongodbcommunity mongodb   # PHASE doit repasser Running
```

> **Pourquoi cet ordre.** Étape 1 *avant* tout : si la CR pointait encore sur la
> mauvaise taille, l'opérateur — une fois débloqué — réécraserait ton patch (étape 2).
> Comme la CR est déjà saine, il **valide** le StatefulSet au lieu de le combattre.
> Si l'opérateur reste confus après coup : `kubectl -n $NS rollout restart
> deploy/mongodb-kubernetes-operator` pour un reconcile propre.

Vérifier que tout est sain (PRIMARY + 2 SECONDARY, données présentes) :

```bash
ADMIN_PWD=$(kubectl -n mongodb get secret mongodb-admin-password -o jsonpath='{.data.password}' | base64 -d)
kubectl -n mongodb exec mongodb-0 -c mongod -- mongosh --tls --tlsAllowInvalidCertificates \
  -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
  --eval 'rs.status().members.forEach(m => print(m.name, m.stateStr, "health="+m.health))'
kubectl -n mongodb exec mongodb-0 -c mongod -- mongosh --tls --tlsAllowInvalidCertificates \
  -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet \
  --eval 'db.adminCommand("listDatabases").databases.forEach(d => print(d.name, (d.sizeOnDisk/1024/1024).toFixed(1)+" MiB"))'
```

> Vécu le 2026-06-14 (request mémoire poussée à 16Gi sur le node 32Gi). Détail dans
> `../../../lesson.md` (MongoDB #13).

## Scaling 1 → 3 nodes

1. Ajouter dans `mongodb.yaml` (`spec.statefulSet.spec.template.spec`) une
   `affinity.podAntiAffinity` **`requiredDuringScheduling...`** sur le label des
   pods → 1 membre par node (vraie HA). Le `mongodb-pdb` devient alors pleinement
   opérationnel (plus de blocage de drain).
2. Passer les **volumes Longhorn** des PVC `data-volume-mongodb-*` en
   `replicaCount: 3` (cf. `../../longhorn`).
3. `kubectl apply -f kube/systems/mongodb/mongodb.yaml` puis vérifier `rs.status()`.

> Pour plus de membres : augmenter `spec.members` (rester sur un nombre **impair**
> pour un quorum net).

---

## Vérifier

```bash
kubectl -n mongodb get mongodbcommunity,pods,svc,pvc
kubectl -n mongodb get certificate,servicemonitor mongodb-server mongodb 2>/dev/null
kubectl -n mongodb exec mongodb-0 -c mongod -- mongosh --tls --tlsAllowInvalidCertificates \
  -u admin -p "$ADMIN_PWD" --authenticationDatabase admin --quiet --eval 'rs.status().ok'   # -> 1
```

---

## Désinstaller

```bash
kubectl delete -f kube/systems/mongodb/mongo-express.yaml      # UI
# + retirer l'Ingress mongo-express de kube/tailscale/ingress-dashboards.yaml et le lien
#   Homepage de kube/homepage/homepage.yaml, puis réappliquer ces deux fichiers.
kubectl -n mongodb delete svc mongodb-0-ext mongodb-1-ext mongodb-2-ext   # devices tailnet
kubectl delete -f kube/systems/mongodb/mongodb.yaml
kubectl delete -f kube/systems/mongodb/tls.yaml                # CA + cert
kubectl -n mongodb delete configmap mongodb-ca --ignore-not-found   # reliquat de l'ancienne config
# /!\ supprime les PVC = TOUTES les données :
kubectl -n mongodb delete pvc --all
kubectl -n mongodb delete secret mongodb-admin-password mongodb-monitoring-password mongodb-dev-password mongo-express
helm -n mongodb uninstall community-operator
kubectl delete namespace mongodb
# Retirer aussi l'entrée "mongodb" de grafana.dashboards dans
# ../../monitoring/kube-prometheus-stack-values.yaml puis réappliquer le stack.
```
