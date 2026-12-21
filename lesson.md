# Lessons — pièges rencontrés (et comment les éviter)

Journal des erreurs/subtilités déjà payées sur ce cluster. À compléter au fil de l'eau.

---

## MongoDB (replica set + monitoring + accès tailnet) — 2026-05

### 1. Ne pas partir sur le chart Bitnami
Le chart **Bitnami MongoDB est déprécié** (rachat Broadcom, août/sept. 2025) :
images déplacées vers `bitnamilegacy/*` **sans patchs de sécurité**, charts cassés.
→ Pour MongoDB, utiliser l'**opérateur officiel MongoDB Community**
(`mongodb/community-operator` + ressource `MongoDBCommunity`).
**Réflexe : vérifier qu'un chart n'est pas déprécié avant de bâtir dessus.**

### 2. Nom du secret de connexion généré par l'opérateur
Convention = `<metadata.name>-<authDb>-<user>` (ex. user `monitoring` db `admin`
→ `mongodb-admin-monitoring`, PAS `mongodb-monitoring-admin`). Mieux : fixer un nom
explicite via `users[].connectionStringSecretName`.

### 3. Exporter en sidecar : dépendance circulaire à éviter
Faire dépendre le sidecar exporter d'un **secret généré par l'opérateur** = deadlock :
le secret n'existe qu'une fois le RS sain, mais un sidecar bloqué empêche le pod
d'être Ready → le RS ne se forme jamais. → S'authentifier avec le **secret de mdp
qu'on crée nous-mêmes** (présent avant la DB).

### 4. Mot de passe injecté dans une URI = URL-safe obligatoire
Générer en **hex** (`openssl rand -hex`), pas base64 : un `+` `/` `=` casse l'URI Mongo.

### 5. L'URI replica set ne marche pas « de l'extérieur » sans split-horizon
Avec `?replicaSet=`, le driver récupère les **hostnames internes** annoncés par le RS
(`*.svc.cluster.local`) → non résolvables dehors. → **`replicaSetHorizons`** pour
annoncer les noms externes (Tailscale). **Le TLS est alors OBLIGATOIRE** (le matching
d'horizon se fait par **SNI**). Cert avec SAN = wildcard interne + noms externes.

### 6. TLS `requireTLS` casse TOUT en interne (exporter + apps)
`security.tls.enabled: true` **sans** `optional` ⇒ mode `requireTLS` : mongod refuse
toute connexion en clair, **y compris in-cluster**. → l'exporter sidecar et les apps
internes doivent alors monter la CA. Solution propre si on veut le « classique sans
cert » en interne ET le split-horizon dehors : **`tls.optional: true`** (`preferTLS`) :
- in-cluster → URI classique **en clair** (noms internes, pas de cert) ;
- externe (tailnet) → TLS + SNI → noms d'horizon ;
- bonus : l'exporter repasse en **`localhost` plaintext** (plus de `tlsCAFile`).

### 6bis. ⚠️ L'opérateur RÉORDONNE les env par ordre alphabétique
Donc `$(VAR)` dans une URI ne marche QUE si `VAR` trie **avant** le nom de la var
qui la consomme. Vécu : `MONGODB_URI` référençait `$(POD_NAME)` → après tri
`MONGODB_URI` < `POD_NAME`, donc `$(POD_NAME)` **non substitué** → host littéral
`$(pod_name)` → DNS NXDOMAIN → exporter mort → **plus aucune métrique** `mongodb_*`
(les endpoints :9216 restent up, Prometheus scrape, mais `mongodb_up=0`).
`$(MONGODB_PASSWORD)` marchait car `MONGODB_PASSWORD` < `MONGODB_URI`.
→ **Ne pas dépendre de l'interpolation d'un env `valueFrom` pour le host** ; valeur
statique (`localhost`) à la place. Symptôme trompeur : pods `3/3 Running`, 0 restart.

### 12. Dashboards Grafana « incomplets » = schéma exporter ≠ schéma dashboard
Symptôme : dashboards MongoDB à moitié vides, et un dashboard dont les **boutons
d'en-tête marchent à moitié**. Cause : on importait 6 dashboards grafana.com sans
vérifier qu'ils ciblent **notre** exporter (Percona `0.43`, schéma moderne
`mongodb_ss_*`/`mongodb_rs_*`). `--compatible-mode` ne re-mappe qu'**une partie**
en `mongodb_mongod_*`. Donc :
- `2583` (vieux) → `mongodb_metrics_*` / `mongodb_replset_member_*` **absents** → panneaux vides.
- `14547` = fork **PMM** → boutons = liens vers d'autres dashboards PMM **non installés**
  (« marchent à moitié »), variables `service_name`/`node_name`, métriques `mongodb_mongos_*`
  absentes, et état RS **mal lu** (« STARTUP2 » alors que le RS est sain).
- `20867` n'utilise QUE des métriques présentes → le bon généraliste.
→ **Réflexe : auditer le JSON d'un dashboard (`expr`/noms de métriques) contre les
séries réellement exposées (`/api/v1/label/__name__/values`) AVANT de le garder.**
Le par-collection (`mongodb_top_*`) n'existe dans aucun dashboard public → **JSON
custom inline** dans les values. Le profiler (`20387`) attend `slow_queries_*_total`
(préfixe SANS `mongodb_`) et reste **vide tant qu'aucune op > `slowOpThresholdMs`**
n'est consignée dans `system.profile` (normal sur DB idle, ≠ cassé).

### 13. ⚠️ Ressources trop gourmandes = deadlock de l'opérateur (et il ne s'auto-répare PAS)
Vécu 2026-06-14 : `mongod` poussé à **16Gi req/limit** sur un node **32Gi**
(~30,6Gi *allocatable*). Le 1er pod prend 16Gi, le **2e ne schedule plus**
(`Insufficient memory`, `Pending`). Double verrou qui se tient tout seul :
- l'opérateur **attend que tous les agents atteignent l'état but** avant de toucher
  au StatefulSet → un pod `Pending` (agent jamais démarré) le fait **boucler**
  (`ReplicaSet is not yet ready, retrying in 10 seconds`) et il **ne propage plus**
  une correction de la CR ;
- `podManagementPolicy: OrderedReady` → le pod `Pending` (ordinal bas) bloque la
  (re)création des ordinaux supérieurs → rollout jamais fini → entretient le 1er verrou.

→ **`kubectl apply` de la CR corrigée + restart de l'opérateur NE SUFFISENT PAS** :
le StatefulSet garde l'ancienne (mauvaise) taille. Il faut **patcher directement le
StatefulSet** à une taille schedulable (le seul objet que l'opérateur ne
re-synchronise plus quand il est wedgé), *après* avoir remis la CR à la bonne valeur
(sinon, une fois débloqué, il réécrase le patch), puis **supprimer le pod `Pending`**
pour qu'il renaisse sur le nouveau template (PVC conservé → **zéro perte**). Dès qu'un
pod redevient `Ready`, l'agent signale → les verrous sautent → l'opérateur reprend.
**Runbook complet : `kube/systems/mongodb/README.md` → « Débloquer l'opérateur ».**
**Garde-fou mono-node : `members × memory` ≪ RAM *allocatable* ; sur 32Gi, 4Gi/membre
(6Gi grand max), pas plus.**

---

## Tailscale

### 7. Proxy TCP/L4 = pod privilégié → PSA `privileged` requis
Un Service exposé via `tailscale.com/expose` (ou `loadBalancerClass: tailscale`)
crée un proxy en **mode kernel** (conteneurs `sysctler`/`tailscale` privileged).
Le défaut cluster Talos est **`baseline`** → `FailedCreate ... must not set
privileged=true`, StatefulSet proxy bloqué `0/1`. Les proxies **Ingress L7**
(userspace) ne sont pas concernés. → labeller le ns `tailscale` en
`pod-security.kubernetes.io/enforce: privileged` (`kube/tailscale/namespace.yaml`).

### 8. Les proxies vivent dans le ns `tailscale`, pas dans celui du workload
Chercher `ts-<svc>-…` dans `kubectl -n tailscale get sts,pods`, pas dans le ns de l'app.

### 9. Grants ACL : ouvrir le port, et viser le bon groupe
`tag:k8s` est partagé par tous les proxies de l'operator → ouvrir `tcp:27017` y
donne accès aux membres exposés. Attention : un grant vers un **groupe vide**
(`group:homelab-users` non rempli, disjoint des admins) = personne ne peut se connecter.

### 10. `tailscale.com/hostname` / `tags` : pris en compte au provisioning initial seulement
Pour changer hostname/tags d'un proxy : nettoyer puis ré-exposer.

### 11. ⭐ RÉFLEXE — tout nouveau service web = checklist d'exposition COMPLÈTE
Quand on ajoute un service avec une UI web (ex. ntfy), ne pas s'arrêter au Deployment :
le rendre **joignable ET visible**, sinon il existe mais personne ne le trouve.
À faire **systématiquement, à chaque fois** :

1. **Ingress Tailscale** → ajouter un bloc dans `kube/tailscale/ingress-dashboards.yaml`
   (`ingressClassName: tailscale`, backend = Service du workload, `tls.hosts: [<nom>]`).
   Donne `https://<nom>.<tailnet>.ts.net`.
2. **Tuile home** → ajouter une entrée dans `kube/homepage/homepage.yaml`
   (`services.yaml`, bonne section, `href` = l'URL `.ts.net`, `icon`).
3. **Doc** → ligne dans la table des hôtes de `kube/tailscale/README.md` + mention dans
   le README du composant.
4. **Vérifs faciles à oublier** :
   - UI privée **sans auth** ? OK seulement parce que le tailnet la protège — ne
     JAMAIS lui donner une route publique sur le Gateway (cf. CLAUDE.md).
   - app qui valide le `Host` (homepage `HOMEPAGE_ALLOWED_HOSTS`, ntfy `base-url`,
     Grafana `root_url`) → renseigner le FQDN `.ts.net` EXACT, sinon page cassée.
   - `href` de la home en `https://…ts.net` (pas le Service interne) : les liens
     s'ouvrent depuis le navigateur de l'utilisateur, pas depuis le cluster.

Repère de complétude : un service est « fini » quand on peut cliquer sa tuile sur
`home.<tailnet>.ts.net` et atterrir sur son UI en HTTPS.

---

## Leçons génériques (exploitation multi-node) — 2026-10

Pièges d'exploitation **génériques**, valables aussi sur ce cluster.

### 14. ⚠️ Kustomize strategic-merge RÉORDONNE une liste `env` → casse `$(VAR)`

Cousin du **6bis**, côté **kustomize**. Un overlay patchait `ME_CONFIG_MONGODB_URL`
de mongo-express par **strategic-merge** : kustomize remonte l'entrée patchée **en
tête** de la liste `env` → elle passe **avant** `ME_ADMIN_PASSWORD`, donc
`$(ME_ADMIN_PASSWORD)` n'est **pas substitué** → le **littéral** part comme mot de
passe → `Authentication failed`. Symptôme trompeur : on croit à un mauvais mot de
passe et on régénère les secrets pour rien. Vérifier l'**ordre réel** :
`kubectl get deploy X -o jsonpath='{range .spec.template.spec.containers[0].env[*]}{.name}{"\n"}{end}'`.
→ **Réflexe** : pour patcher UN champ d'un élément de liste, **JSON6902 par index**
(`op: replace` sur `…/env/1/value`) > strategic-merge (qui peut réordonner).

### 15. Warnings `restricted` au `kubectl apply` = bruit, PAS un blocage

Défaut Talos : `enforce: baseline` mais `warn: restricted` + `audit: restricted`.
Tout workload non conforme *restricted* fait cracher `Warning: would violate
PodSecurity "restricted:latest"…` à chaque `apply`, **mais rien n'est rejeté**
(seul `baseline` est enforced). → Ne pas patcher chaque workload ; pour faire taire
le bruit, labelliser le ns `pod-security.kubernetes.io/warn: baseline` +
`audit: baseline`. L'inverse (#7) reste vrai : besoin de **plus** que baseline →
`enforce: privileged`.

### 16. ⚠️ Mauvais contexte kubectl = apply sur le MAUVAIS cluster

Vécu : `kubectl apply` sans préciser le contexte → exécuté sur un **autre** cluster
(entrée par défaut du `~/.kube/config`). Piège : `--dry-run=client` affiche
`configured` même si l'objet n'existe pas (le client ne contacte pas l'API). Seul
**`--dry-run=server`** dit la vérité (`created` vs `configured`).
→ **Réflexe** : avant TOUT `apply`, `export KUBECONFIG=./talos/kubeconfig` **et**
`kubectl config current-context`.

### 17. `--config-patch` du `gen` s'applique AUSSI à `worker.yaml` → etcd interdit

Les patches passés en `--config-patch` à `talosctl gen config` sont fusionnés dans
**les deux sorties** (`controlplane.yaml` ET `worker.yaml`). Tout réglage
control-plane (`cluster.etcd`, `certSANs`, `controllerManager`/`scheduler`) qui s'y
glisse rend `worker.yaml` **invalide** : `etcd config is only allowed on control
plane machines`. Ici `talos/patches/monitoring.yaml` est concerné (etcd/scheduler).
→ Au passage multi-node : réglages CP en **`--config-patch-control-plane`** ;
un worker n'a ni `cluster.etcd`, ni certSANs API, ni bootstrap.

### 18. Helm sans `--version` = upgrade majeur subi

Un `helm upgrade kps …` lancé « juste pour ajouter une datasource » a fait sauter
le chart de **87.17.0 à 91.3.0** (4 majeures, prometheus-operator v0.92 → v0.94).
Ça s'est bien passé, mais c'était subi. → **`--version` sur chaque commande helm**,
lire `helm list -A` avant de toucher, bumper dans un changement dédié.

### 19. ⚠️ Values qui ont DÉRIVÉ du live = un `helm upgrade` qui casse en silence

Le fichier disait `serviceMonitor.enabled: false` pour Tempo alors que le cluster
tournait avec `true` depuis des semaines. Un `helm upgrade -f` aurait **supprimé**
le ServiceMonitor → les alertes Tempo (qui reposent sur ses métriques) seraient
devenues muettes, en croyant ne toucher qu'au disque. Même piège côté Tailscale
(`-f values` réapplique TOUT le fichier). → **Réflexe** : avant un upgrade,
`helm get values <release> -n <ns>` et comparer au fichier du repo.

### 20. Disque plein ≠ panne visible : Tempo ingère mais ne sert plus rien

PVC Tempo à 0 octet → WAL coincé sur des blocs réessayés à l'infini → Tempo
continue d'**accepter** des spans mais ne restitue **plus aucune trace**, sans se
réparer seul. `KubePersistentVolumeFillingUp` tire tard et ne dit pas quoi faire.
→ **Agrandir le volume ne protège de rien** sans **plafond d'ingestion** ; alerter
sur la **prédiction** (`predict_linear` 48 h) et sur le **symptôme** (flush en
échec, ingestion à zéro). Cf. `kube/monitoring/tempo-values.yaml` + `tempo-alert-rules.yaml`.
Même logique pour Loki : sans `compactor.retention_enabled`, `retention_period`
est **ignoré** et le PVC grossit sans fin.

### 21. Longhorn sans label de zone : `replicaZoneSoftAntiAffinity` doit être `true`

Nodes bare-metal = **aucun** `topology.kubernetes.io/zone`. En zone-anti-affinité
**hard**, Longhorn considère tous les nodes dans la « même zone » (vide) et refuse
le 2e réplica → volumes **Degraded** en permanence dès le passage multi-node.
→ Zone en **soft** ; l'anti-affinité de **node** (hard) suffit à répartir.

---

## Upgrade général — 2026-10

### 22. ⚠️ Une clé de values mal placée est IGNORÉE en silence

Helm n'échoue pas sur une clé inconnue (sauf chart avec `values.schema.json` strict).
Vécu en vérifiant les values contre les charts : `devicePlugin.env` (NVIDIA) n'a
**jamais** été lu — le workaround CDI Talos n'était pas appliqué —, et
`kubeControllerManager.serviceMonitor.insecureSkipVerify` a disparu au profit de
`serviceMonitor.tlsConfig.insecureSkipVerify` (kps 92). → **Réflexe** : à chaque
bump de chart, comparer les clés de nos values aux `values.yaml` par défaut de la
version cible (et lire le template quand la clé n'y figure pas).

### 23. La « dernière version » n'est pas toujours la bonne cible

Talos 1.14 tourne Kubernetes 1.37, mais Cilium 1.20 n'est testé que jusqu'à 1.36
→ cible **1.36.5**. Tempo chart 3.x = Tempo 3.0 (ingester supprimé, métriques
d'alerte changées) → rester en 2.x. → **Réflexe** : croiser les matrices de
compatibilité (CNI, stockage, cert-manager) avant de choisir la version de K8s, et
traiter un saut d'architecture comme un chantier, pas comme un bump.

### 24. Un chart peut changer de maison

`grafana/loki` 7.x n'est plus maintenu que pour GEL (entreprise) ; le chart OSS est
chez `grafana-community/loki`. `grafana/tempo` est déprécié → `grafana-community/tempo`.
Même release, mêmes labels de sélection → `helm upgrade` en place possible, mais
**vérifier** selector/nom du StatefulSet avant (immuables).

### 25. Upgrades par minor, au dernier patch

Cilium (1.19.x → **1.19.8** → 1.20), Longhorn (1.11 → **1.12** → 1.13), Kubernetes
(une minor à la fois) : le seul chemin testé saute **une** minor, depuis le
**dernier patch**. Longhorn a ici `preUpgradeChecker.jobEnabled: false` → rien ne
l'impose, c'est à nous de respecter l'ordre.

---

## Tailnet uniquement + devbox — 2026-10

### 26. ⚠️ Un horizon MongoDB « LAN » qui annonçait le domaine PUBLIC

L'horizon `lan` du replica set valait `mathis-garcia.fr:30880` (+ NodePort
30880) : la base était annoncée sur un nom **public**, à un port-forward de box
d'internet — contraire à la règle « jamais de DB hors tailnet ». → Horizon et SAN
retirés, NodePorts supprimés. **Réflexe** : `kubectl get svc -A | grep -E
'NodePort|LoadBalancer'` doit être vide, et aucun nom public dans
`replicaSetHorizons` / `dnsNames`.

### 27. Un volume Secret déclaré mais jamais monté = config morte (et pod bloqué)

L'ancienne devbox déclarait un volume `authorized-keys` (Secret) sans `volumeMount`
ni étape de script correspondante : les clés n'étaient jamais installées, MAIS le
kubelet exige quand même le Secret pour démarrer le pod. → Tout volume déclaré doit
être monté (ou supprimé) ; pour SSH, monter `authorized_keys` en **lecture seule**
depuis un Secret et pointer `AuthorizedKeysFile` dessus (la devbox ne peut pas
s'ajouter d'accès).

### 28. Grant Tailscale : une liste de groupes ≠ une chaîne avec des virgules

`"groups": ["tailnet-readers, tailnet-users"]` impersonne **un** groupe nommé
littéralement `tailnet-readers, tailnet-users` → aucun RoleBinding ne matche, aucun
droit. → Une entrée par groupe : `["tailnet-readers", "tailnet-users"]`.

### 29. `.bashrc` Ubuntu sort tôt en non-interactif → hook d'env EN TÊTE

`ssh devbox 'cmd'`, scp, agents distants lancent un bash **non interactif** : le
`.bashrc` d'Ubuntu fait `case $- in *i*) ;; *) return;; esac` dès le début. Un
`source ~/.devbox-env` ajouté en fin de fichier n'est donc jamais lu → `$MONGO_URI`
vide. → Insérer le hook **en tête** du `.bashrc` (et `/etc/profile.d` pour les
shells de login).

### 30. Exposer un SSH ≠ exposer une app : tag tailnet dédié

La devbox porte des identifiants (token Claude, agent SSH forwardé, `.env`). Sur
`tag:k8s-systems` elle était joignable par `group:homelab-users` et son ns `dev`
avait un RoleBinding `admin` pour eux (lecture des Secrets). → Tag dédié
`tag:k8s-devbox` + grant **admins only**, et pas de RoleBinding users sur `dev`.

---

## Campagne de redéploiement — 2026-10-12

### 31. ⚠️ `uncordon` bloqué par le webhook Longhorn après le reboot (deadlock)

Après `talosctl upgrade` (node drainé), le node revient **cordonné** : CoreDNS et
cilium-operator restent `Pending` → plus de DNS interne → le webhook Longhorn
(`longhorn-webhook-validator`) est injoignable → il **refuse l'`uncordon`** (timeout).
Parade : sauvegarder puis `kubectl delete validatingwebhookconfiguration
longhorn-webhook-validator`, `kubectl uncordon …` ; longhorn-manager recrée le
webhook au redémarrage. **Réflexe** : pendant un upgrade mono-node, prévoir cette
sortie dans le runbook (`talos/UPGRADE.md`).

### 32. `kube/priorityclasses` AVANT tout `helm upgrade` du monitoring

`priorityClassName: cluster-infra` n'existait pas encore sur le cluster : après
l'upgrade kps, Prometheus/Alertmanager/Grafana restent sans pod (`FailedCreate: no
PriorityClass`). L'ordre de `kube/README.md` (étape 2) vaut aussi pour un cluster déjà
installé : appliquer les nouvelles briques de base **avant** de bumper les charts.

### 33. Chart épinglé inexistant = vérifier l'index avant de bumper

`tailscale-operator 1.104.1` figurait dans le repo mais n'est pas publié (dernière :
1.102.4). → `helm search repo <chart> --versions` avant d'écrire une version.
Idem : le Secret `operator-oauth` était géré par Helm en live (values) alors que le repo
attend un Secret hors Helm (`oauth: {}`) → annoter `helm.sh/resource-policy: keep`
**avant** l'upgrade, sinon Helm le supprime.

### 34. Redis 8.10 : `lost+found` empêche le chown de `/data`

L'entrypoint ne chowne plus `/data` s'il y trouve des fichiers inconnus (`lost+found`
d'un volume ext4 neuf) → `appendonlydir: Permission denied`, CrashLoopBackOff. →
`securityContext.fsGroup: 1000` (gid de l'user `redis` : uid 999 / gid 1000).

### 35. Homepage `:latest` : la sonde envoie `Host: <podIP>`

Les versions récentes appliquent `HOMEPAGE_ALLOWED_HOSTS` aussi aux sondes → HTTP 400,
pod jamais Ready. → `httpHeaders: Host: home.<tailnet>.ts.net` sur la readinessProbe.
(Et épingler le tag plutôt que `latest`.)

### 36. Longhorn 1.13 : `networkPolicies.enabled: false` ne désactive PAS les policies internes

Les 6 NetworkPolicies internes sont rendues selon `networkPolicies.restrictInternalTraffic`
(défaut `true`). Elles n'autorisent que les composants Longhorn : Prometheus time-out sur
`longhorn-manager:9500` → `TargetDown`. Symptôme : timeout même depuis un pod quelconque.
→ `restrictInternalTraffic: false` (ou `metricsScrapeSources`). **Réflexe** : `helm template`
+ grep `kind: NetworkPolicy` après un bump, et lire la condition du template, pas le commentaire.

### 37. Secret monté en dossier + `fsGroup` = dossier world-writable → sshd refuse la clé

Avec un `fsGroup` au niveau du pod, un volume Secret monté en dossier devient
`drwxrwsrwt` ; sshd (StrictModes) répond « bad ownership or modes for directory » et la
clé est refusée (`Permission denied (publickey)`). → monter le fichier en **`subPath`**
(le dossier reste celui de l'image). Contrepartie : un subPath ne se met pas à jour tout
seul → `rollout restart` après changement du Secret. Et `root` est refusé par design
(`AllowUsers dev`) : se connecter en `dev`.

### 38. nginx `proxy_ssl_verify` : profondeur par défaut = 1 → chaîne Let's Encrypt refusée

Passerelle `ollama-pc-http` (nginx → HTTPS `*.ts.net`) en `502`, log : `upstream SSL
certificate verify error: (20:unable to get local issuer certificate)`. Le bundle CA était
bien là : c'est `proxy_ssl_verify_depth` qui vaut **1** par défaut, alors qu'une chaîne
LE va feuille → intermédiaire → racine (profondeur 2). → `proxy_ssl_verify_depth 3;`
dès qu'on active `proxy_ssl_verify on`.

### 39. StatefulSet `OrderedReady` : un pod jamais Ready n'est PAS remplacé par l'upgrade

OpenHands 1.27.0 crashait au boot (image release cassée). `helm upgrade` vers une image
corrigée → `updateRevision` change, mais `openhands-0` reste sur l'ancienne image en
CrashLoop : le contrôleur attend qu'il soit Ready avant de le mettre à jour, ce qui
n'arrivera jamais. → `kubectl -n <ns> delete pod <sts>-0` (PVC conservé). Vérifier avec
`kubectl get pod <sts>-0 -o jsonpath='{.spec.containers[0].image}'`.
Corollaire : une image **release** peut être cassée → lire les logs avant de conclure
à une erreur de config, et vérifier les fix upstream non releasés (tag `sha-*`).

### 40. Upgrade Longhorn : l'ancien instance-manager reste en place… et fuit

Cluster qui « déconne » : un `instance-manager` Longhorn à **13 Gi** de RSS, +1,2 Gi/jour
depuis le reboot, 74 % de la RAM du node. Deux instance-managers sur le node : l'actuel
(v1.13, 0,5 Gi pour 9 volumes) et un **v1.11.0** resté de l'upgrade 1.11 → 1.13, qui
servait encore 7 volumes (MongoDB, Grafana, Loki, Tempo, ntfy, devbox). Le **live engine
upgrade** passe l'engine en 1.13 mais **ne change pas de pod hôte** ; l'ancien n'est
supprimé qu'une fois vide, ce qui n'arrive jamais en mono-node sans détachement.
→ Après chaque upgrade : `get instancemanagers` doit montrer **un seul** IM par node sur
l'image courante ; sinon `scale 0` / attendre `detached` / `scale 1` les workloads
concernés (runbook `kube/longhorn/README.md` § 8). Pas de limite mémoire en parade (un OOM
kill coupe tous les volumes) → alertes `LonghornStaleInstanceManager` /
`LonghornInstanceManagerMemoryHigh`.

### 41. Chart Helm + SQLite sur PVC RWO : `RollingUpdate` par défaut = deux instances sur la base

n8n (chart `community-charts/n8n`) : au premier `helm upgrade`, log « Last session crashed ». Le
chart est en `RollingUpdate` (maxSurge 25 %) : le nouveau pod a démarré sur le PVC (RWO = par
**node**, donc montable deux fois en mono-node) et ouvert la SQLite 20 s avant l'arrêt de l'ancien.
→ Tout workload mono-instance à base SQLite (ou fichier verrouillé) sur PVC : `strategy: Recreate`
(`kube/systems/n8n/values.yaml`). Le coût (~1 min de coupure) est le prix d'une base saine.

## Dual-stack IPv6 — 2026-10-23

### 42. Bascule dual-stack : collée d'un bloc, une étape qui échoue ne stoppe pas les suivantes

Pour passer en dual-stack, il faut dans l'ordre : config Talos (podSubnets IPv6) → Cilium
`ipv6.enabled` → réenregistrer le node (`spec.podCIDRs` est immuable). Le bloc collé d'un coup :
`talosctl apply-config` sans `-n` a échoué (talosconfig sans node par défaut), mais le `helm upgrade`
et le `kubectl delete node` sont passés → node réenregistré avec un podCIDR **IPv4 seul**, agent
Cilium bloqué. Il a fallu réappliquer la config Talos puis **réenregistrer le node une 2e fois**.
→ Toujours `-n 192.168.1.26` sur `talosctl` ; une procédure qui touche au node = **une étape à la
fois, vérifiée** avant la suivante (`talos/README.md` § Dual-stack IPv6).
→ Après un `kubectl delete node` + reboot, compter ~5 min de bruit normal : `429
putEndpointIdTooManyRequests` (Cilium limite les créations simultanées), volumes Longhorn
`faulted` → `AutoSalvaged` → rattachés, sondes en échec le temps que les apps démarrent.

### 43. Claude Remote Control lancé dans un shell SSH « crashe » au hasard

`claude rc` lancé à la main dans la devbox est un enfant de la session SSH : laptop en veille ou
Wi-Fi coupé plus de 3 min (`ClientAliveInterval 30` × `ClientAliveCountMax 6`) → sshd ferme la
session → SIGHUP → RC meurt, sans OOM ni log d'erreur (les MCP des sessions sortent « cleanly »).
Le lancer dans tmux ne suffit pas s'il tourne dans `~` : Claude ne mémorise **jamais** la confiance
du HOME, donc chaque relance reste bloquée sur « Trust /home/dev? [y/N] ».
→ RC est lancé par l'entrypoint dans tmux (`devbox-rc`), dans `CLAUDE_RC_DIR` (≠ HOME), relancé en
boucle avec un journal `~/.claude/rc-restarts.log` (`kube/systems/devbox/README.md` § Claude Remote Control).

### 44. `fsGroup` + `OnRootMismatch` sur un HOME : chmod récursif à chaque remontage, pod en marche

`git pull` sur la devbox : « UNPROTECTED PRIVATE KEY FILE », `~/.ssh/id_ed25519` en 660, alors que
l'entrypoint le remet en 600 à chaque boot. Le pod n'avait pas redémarré : à 22:09 le 26/10, le
`ctime` de **tout** le PVC a bougé d'un coup (le CSI Longhorn re-publiait tous les volumes du node,
kubelet qui remonte). Le kubelet réapplique alors le `fsGroup` : `OnRootMismatch` ne saute le
`chmod -R g+rw` que si la racine du volume est déjà `gid=fsGroup` **+ setgid + g+rw** — or
l'entrypoint remet le HOME en 755 (sshd StrictModes l'exige) → écart à chaque fois → tout le HOME
repassé en g+rw, clé privée comprise.
→ Pas de `fsGroup` sur un pod qui démarre en root et règle lui-même les droits de son volume
(`kube/systems/devbox/devbox.yaml`) ; un `fsGroup` + un chmod de la racine du volume dans le
conteneur = `OnRootMismatch` qui ne sert à rien.

### 45. Remote Control : fil de projet muet si `~/.claude/bridge-spawn` est accessible au groupe

Les fils de projet claude.ai lancés sur la devbox recevaient la consigne, ne répondaient jamais
et passaient hors ligne 1 h après (process `claude` inactif, mis en pause par RC). Log debug de
RC : `[bridge:server-config] not applied … bridge spawn root has unexpected owner or mode`.
RC écrit dans `~/.claude/bridge-spawn` la config que le projet donne à la session (serveur MCP
pour répondre dans le fil, consignes) et exige ce dossier à l'uid courant et **sans aucun droit
groupe/autres** (`mode & 077 == 0`). Le g+rw laissé par l'ancien `fsGroup` (§ 44) suffisait à
lancer la session sans cette config.
→ L'entrypoint remet `~/.claude` et `~/.claude/bridge-spawn` en 700 à chaque boot ; les WARN/ERROR
de RC arrivent dans `kubectl logs` (préfixe `[rc]`) pour voir ce genre de refus.

### 46. Remote Control « Ready » mais chaque session échoue : le login claude.ai a expiré

Le 2026-11-11, un fil lancé sur la devbox s'arrête aussitôt sur `oauth_login_expired`, alors que
`devbox-rc status` montre RC « Ready » et que la devbox est bien listée sur claude.ai. Le login de
`claude auth login` a une **date limite** (`refreshTokenExpiresAt` dans
`~/.claude/.credentials.json`) : passée (ici le 2026-11-09 01:09 UTC), le renouvellement prend un
400, Claude Code **vide** les tokens (`claude auth status` → `loggedIn: false`)… et le serveur RC
continue de tourner avec son propre jeton d'environnement : il reçoit le travail, mais chaque
session qu'il lance meurt faute de login. Rien ne l'annonçait ni avant ni après.
→ `devbox-rc` vérifie le login : RC n'est (re)lancé que connecté, un login perdu arrête RC (la
devbox disparaît de claude.ai au lieu d'avoir l'air prête), et l'expiration à moins de 5 jours
écrit `ATTENTION login claude.ai expire…` dans les logs du pod (préfixe `[rc]`, Loki). Le
re-login reste manuel (navigateur) : `claude auth login`.

### 47. `helm upgrade` refusé : champs « possédés » par le connecteur `mcp-kube`

Le 2026-12-18, l'upgrade d'OpenHands 1.27.0 → 1.57.0 échoue : `Apply failed with 3 conflicts:
conflicts with "kubernetes-mcp-server"` (image, label `app.kubernetes.io/version`,
`volumeClaimTemplates` du StatefulSet). L'image de secours `sha-26f590d` avait été posée en
octobre via `resources_create_or_update` du connecteur `mcp-kube`, qui fait un **server-side
apply** : son field manager est devenu propriétaire de ces champs, et Helm 4 (SSA lui aussi)
refuse de les écraser. Rien n'est appliqué, la révision passe `failed`, l'ancienne reste active
(et `rollout status` affiche « complete »… sur l'ancienne révision).
→ Relancer avec `helm upgrade … --force-conflicts` : Helm reprend les champs (contrôler avant
que les `volumeClaimTemplates`, immuables, sont identiques). Pour l'éviter : sur une ressource
gérée par Helm, ne jamais muter via `mcp-kube` ; changer `values.yaml` et `helm upgrade`.

### 48. Un listener HTTP de plus sur le Gateway Cilium hérite de la redirection HTTPS du :80

Le 2026-12-20, Jellyfin est ajouté comme listener `http-lan-jellyfin` (HTTP :8096) du Gateway
`cilium-gateway`, avec une HTTPRoute visant ce seul `sectionName`. `curl http://192.168.1.26:8096/health`
répond `301 → https://192.168.1.26:443/health`. La `CiliumEnvoyConfig` montre pourquoi : Cilium
**fusionne tous les listeners HTTP d'un Gateway** (80 et 8096) dans une seule RouteConfiguration
`listener-insecure`, vhost `*` : la redirection `https-redirect` (attachée au seul `http`) passe en
premier, la route Jellyfin juste derrière. Le `sectionName` n'isole donc rien, et la route Jellyfin
devenait aussi une route du :80 public, masquée seulement par la redirection (Envoy réécrit
`X-Forwarded-Proto`, un client ne peut pas la contourner : vérifié).
→ Route retirée aussitôt ; un service à part sur un autre port HTTP = **son propre Gateway**
(`kube/jellyfin/gateway.yaml`), qui a sa propre `CiliumEnvoyConfig`. Contrôle :
`kubectl -n kube-system get cec cilium-gateway-cilium-gateway -o json | jq '.spec.resources[] | select(.name=="listener-insecure") | .virtualHosts'`.
