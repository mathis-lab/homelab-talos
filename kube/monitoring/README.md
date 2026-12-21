# Monitoring — stack complète (metrics + logs + traces)

Stack d'observabilité Kubernetes pour le cluster Talos **homelab**, mono-node et
prête à passer à 3 nodes. Repartie de zéro et **simplifiée**.

| Composant | Rôle | Chart |
|-----------|------|-------|
| **kube-prometheus-stack** | Métriques + **Grafana** + Alertmanager + node-exporter + kube-state-metrics + operator | `prometheus-community/kube-prometheus-stack` |
| **Loki** | Logs (Monolithic + filesystem) | `grafana-community/loki` |
| **Tempo** | Traces (monolithique, Tempo 2.x) | `grafana-community/tempo` |
| **Pyroscope** *(optionnel)* | Profils continus CPU + mémoire (push SDK, pas d'eBPF) | `grafana/pyroscope` |
| **Alloy** | Agent : logs → Loki, traces OTLP → Tempo | `grafana/alloy` |

Tout vit dans le namespace **`monitoring`**.

```
apps ──(OTLP 4317/4318)──▶ Alloy ──▶ Tempo (traces)
pods ──(logs via API k8s)─▶ Alloy ──▶ Loki  (logs)
cibles /metrics ─────────▶ Prometheus (metrics)
                                  ▲
                          Grafana ─┴─ Loki / Tempo   (datasources)
              (exposé en HTTPS via Tailscale Ingress)
```

### Simplifications
- Plus aucun `nodeSelector` / `affinity` DigitalOcean (mono-node).
- Stockage **Longhorn** partout (PVC) au lieu de `do-block-storage` / **S3 AWS**.
- Loki : **SingleBinary + filesystem** au lieu de SimpleScalable + S3.
  Rétention 28 j **effective** via le compactor (`retention_enabled`) — sans lui,
  Loki n'efface rien et le PVC grossit sans fin.
- Tempo : **metrics-generator / service-graph RETIRÉS** (instables dans ton cas).
- Grafana **inclus** dans kube-prometheus-stack (fini le chart séparé) et exposé
  via **Tailscale Ingress** (fini l'Ingress nginx / proxy public).
- `kube-proxy` non scrappé (remplacé par Cilium).

---

## Prérequis

- **Longhorn** installé (StorageClass `longhorn` par défaut) — cf. `../longhorn`.
- **Tailscale operator** + Ingress `grafana` — cf. `../tailscale`.
- **PriorityClasses** appliquées (`cluster-infra`) — cf. `../priorityclasses`. Sans
  elles, les pods qui la référencent sont **rejetés** à l'admission.
- *(Optionnel)* **patch Talos** `../../talos/patches/monitoring.yaml` pour scrapper le
  control plane (etcd / controller-manager / scheduler). Sans lui, ces 3 cibles
  sont "down" dans Prometheus, le reste fonctionne (voir plus bas).

---

## Déploiement

> À lancer depuis la **racine du projet** (`/home/ubuntu/talos`).

```bash
export KUBECONFIG=./talos/kubeconfig   # ou le chemin vers ton kubeconfig

# Repos Helm
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo add grafana https://grafana.github.io/helm-charts            # alloy, pyroscope
helm repo add grafana-community https://grafana-community.github.io/helm-charts  # loki, tempo
helm repo update

kubectl create namespace monitoring

kubectl -n monitoring create secret generic grafana-admin-credentials \
  --from-literal=admin-user=admin \
  --from-literal=admin-password='CHANGER_MOT_DE_PASSE_GRAFANA'

# node-exporter monte /proc /sys / en hostPath + hostNetwork/hostPID/hostPort →
# exige le profil PSA "privileged". Sans ce label, le ns hérite du défaut cluster
# "baseline" et le DaemonSet kps-prometheus-node-exporter reste à 0 pod
# (FailedCreate : "violates PodSecurity baseline") → "No data" dans Grafana.
kubectl label namespace monitoring \
  pod-security.kubernetes.io/enforce=privileged --overwrite

# 1. Métriques + Grafana + Alertmanager (release "kps")
helm upgrade --install kps prometheus-community/kube-prometheus-stack --version 92.3.0 \
  -n monitoring -f kube/monitoring/kube-prometheus-stack-values.yaml

# 2. Logs
helm upgrade --install loki grafana-community/loki --version 18.15.1 \
  -n monitoring -f kube/monitoring/loki-values.yaml

# 3. Traces
helm upgrade --install tempo grafana-community/tempo --version 2.4.0 \
  -n monitoring -f kube/monitoring/tempo-values.yaml

# 4. Agent de collecte (logs + traces)
helm upgrade --install alloy grafana/alloy --version 1.13.1 \
  -n monitoring -f kube/monitoring/alloy-values.yaml

# 5. (Optionnel) Profils — seulement si une app pousse via le SDK Pyroscope
helm upgrade --install pyroscope grafana/pyroscope --version 1.21.0 \
  -n monitoring -f kube/monitoring/pyroscope-values.yaml

# 6. Exposer Grafana sur le tailnet
kubectl apply -f kube/tailscale/ingress-dashboards.yaml
```

> **`--version` sur TOUTES les commandes, ce n'est pas cosmétique.** Sans elle,
> `helm upgrade` tire la dernière version du repo. Vécu : un upgrade de
> `kps` lancé sans épinglage a fait sauter le chart de **87.17.0 à 91.3.0** (4
> majeures, prometheus-operator v0.92 → v0.94) alors qu'on ne voulait qu'ajouter une
> datasource. Les versions ci-dessus sont les dernières au 2026-10 (clés des values
> vérifiées contre les values par défaut de chaque chart) ; pour un cluster déjà
> installé, suivre § « Upgrade des charts 2026-10 » (CRDs, changement de repo).

> L'ordre compte : `kps` installe l'**operator** + les CRDs (`ServiceMonitor`…)
> dont dépendent les autres. Loki/Tempo/Alloy ensuite, dans n'importe quel ordre.

---

## Accès Grafana

```
https://grafana.<tailnet>.ts.net
```

Login Grafana : `admin` / Secret `grafana-admin-credentials`.

Les **4 datasources** sont auto-provisionnées : Prometheus (défaut), Loki, Tempo,
Pyroscope (cette dernière ne répond que si Pyroscope est déployé).

Test (depuis un poste membre du tailnet) :

```bash
curl -I https://grafana.<tailnet>.ts.net
```

---

## Dashboards

> **Principe (NON négociable) — Grafana 100 % provisionné par la config.**
> On veut un Grafana **entièrement préconstruit** : aucun dashboard ni datasource
> ajouté à la main dans l'UI. Tout (dashboards, datasources, alerting) vit dans
> `kube-prometheus-stack-values.yaml` et se redéploie via `helm upgrade`, comme le
> reste de l'infra. Un dashboard cliqué dans l'UI n'est PAS reproductible → il
> doit finir dans `grafana.dashboards`. Tout import « par défaut » se fait par ID
> grafana.com dans les values, pas via *Dashboards > Import*.

`kube-prometheus-stack` installe déjà ~20 dashboards Kubernetes par défaut
(Compute Resources, Nodes, API server, etcd, kubelet, CoreDNS, PV…). On en ajoute
d'autres (provisionnés au démarrage de Grafana) pour couvrir les trous, définis
dans `kube-prometheus-stack-values.yaml` (`grafana.dashboards`) :

| Dashboard | Source | Datasource | Métriques requises |
|-----------|--------|-----------|--------------------|
| Node Exporter Full | grafana.com `1860` | Prometheus | node-exporter (déjà actif) |
| Kubernetes / Views / Pods | grafana.com `15760` | Prometheus | kube-state-metrics (déjà actif) — **restarts, OOMKilled, CrashLoopBackOff** |
| Alerts - Overview | grafana.com `4181` | Prometheus | métrique `ALERTS` + scrape Alertmanager (déjà actif) — **ce qui brûle maintenant** |
| Prometheus Alerts (historique) | grafana.com `11098` | Prometheus | métrique `ALERTS` — historique pending/firing |
| Loki Kubernetes Logs | grafana.com `15141` | Loki | aucune (lit les logs) — actif dès Loki+Alloy |
| cert-manager | grafana.com `20340` | Prometheus | **ServiceMonitor cert-manager** |
| Longhorn | grafana.com `17626` | Prometheus | **ServiceMonitor Longhorn** |
| MongoDB Overview | grafana.com `2583` | Prometheus | **mongodb-exporter** (sidecar Percona, ServiceMonitor `mongodb`) |
| MongoDB (k8s/Opstree/fork/summary) | grafana.com `20867` / `16490` / `14997` / `14547` | Prometheus | idem — variantes à comparer (aucune ne descend au par-collection) |
| Cilium Agent | repo cilium v1.20.2 | Prometheus | **métriques Cilium** |
| Cilium Operator | repo cilium v1.20.2 | Prometheus | **métriques Cilium operator** |
| Hubble | repo cilium v1.20.2 | Prometheus | **métriques Hubble** |
| Redis | repo redis_exporter v1.93.0 | Prometheus | **sidecar redis_exporter** (ServiceMonitor `redis`, cf. `../systems/redis`) |

> ⚠️ Un dashboard sans sa source de métriques = panneaux vides. Les sources sont
> activées dans les autres charts (voir ci-dessous), il faut donc **réappliquer
> ces charts** pour que les `ServiceMonitor` apparaissent.

### Activer les sources de métriques (helm upgrade requis)

```bash
# cert-manager : ServiceMonitor (kube/cert-manager/cert-manager-values.yaml)
helm upgrade --install cert-manager jetstack/cert-manager --version v1.21.2 \
  -n cert-manager -f kube/cert-manager/cert-manager-values.yaml

# Cilium + Hubble : métriques agent/operator/Hubble (kube/cilium/cilium-values.yaml)
# /!\ upgrade du CNI : à faire hors période sensible (réseau).
helm upgrade cilium cilium/cilium --version 1.20.4 \
  -n kube-system -f kube/cilium/cilium-values.yaml

# Longhorn : ServiceMonitor (manifeste dédié, pas besoin de helm)
kubectl apply -f kube/monitoring/longhorn-servicemonitor.yaml

# MongoDB : exporter Percona (sidecar) + ServiceMonitor définis dans
# ../systems/mongodb/mongodb.yaml (rien à faire ici si MongoDB est déployé).
```

> **MongoDB** : déployé via l'opérateur officiel MongoDB Community (le chart
> Bitnami est déprécié depuis 2025) — cf. `../systems/mongodb`. Le dashboard
> `2583` attend des métriques `mongodb_mongod_*` : l'exporter Percona tourne en
> `--compatible-mode` pour les exposer. Si des panneaux restent vides selon la
> version de l'exporter, essayer `7353` ou `12079` (remplacer l'URL dans
> `grafana.dashboards.mongodb`).

Vérifier que les cibles remontent dans Prometheus
(`port-forward svc/kps-kube-prometheus-stack-prometheus 9090` → `/targets`), puis ouvrir les dashboards
dans Grafana (dossier *General* / *default*).

> Le provisioning par URL nécessite que l'**init container Grafana ait accès à
> Internet** (`grafana.com` + `raw.githubusercontent.com`) au démarrage. En
> environnement fermé, télécharger les JSON et les embarquer en ConfigMap
> (label `grafana_dashboard: "1"`) à la place.

---

## Envoyer des traces depuis une app

Pointer le SDK OpenTelemetry de l'app sur le Service Alloy :

```
OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy.monitoring.svc.cluster.local:4317   # gRPC
# ou HTTP :
OTEL_EXPORTER_OTLP_ENDPOINT=http://alloy.monitoring.svc.cluster.local:4318
```

Alloy reçoit, met en batch, puis pousse vers Tempo. Les logs des pods sont
collectés automatiquement (tous les namespaces) → Loki, avec le label
`cluster="homelab"`.

---

## Control plane Talos (cibles "down" dans Prometheus)

Par défaut, **etcd** ne remonte pas sur Talos (pas un pod → Endpoints vides).
**controller-manager / scheduler** peuvent être OK si le patch monitoring est appliqué.

Pour etcd + control plane :

```bash
# 1. Patch Talos (bind metrics control plane + etcd :2381)
talosctl patch mc -p @talos/patches/monitoring.yaml \
  --nodes 192.168.1.26 --endpoints 192.168.1.26
# ou regénérer/apply controlplane.yaml si le patch y est déjà

# 2. IP control-plane dans kube-prometheus-stack-values.yaml (kubeEtcd.endpoints)

# 3. Redéployer le stack
helm upgrade kps prometheus-community/kube-prometheus-stack --version 92.3.0 \
  -n monitoring -f kube/monitoring/kube-prometheus-stack-values.yaml
```

Les values sont alignées : etcd scrappé sur `:2381` (HTTP), controller-manager/scheduler
en HTTPS avec `insecureSkipVerify`. Après patch + `endpoints`, etcd passe « up ».

---

## Alerting (Alertmanager → ntfy)

kube-prometheus-stack installe déjà ~33 `PrometheusRule` (dont `KubePodCrashLooping`,
`KubeContainerWaiting`, `KubePodNotReady`…) — **rien à importer**. Ce qu'on ajoute :

- `alert-rules/oom-alert-rules.yaml` : `ContainerNearMemoryLimit` (> 90 % de la limite
  depuis 5 min → on agit **avant** le kill) + `PodContainerOOMKilled` (trou des règles
  par défaut).
- `alert-rules/tempo-alert-rules.yaml` : auto-surveillance de Tempo
  (`TempoVolumeWillFillUp` 48 h, `TempoFlushFailing`, `TempoNotIngesting`) — cf.
  § « Tempo : garde-fous ». Requiert le ServiceMonitor Tempo (activé dans les values).
- `alert-rules/infra-alert-rules.yaml` : trous propres à ce cluster — **cert-manager**
  (`CertManagerCertNotReady` / `CertManagerCertExpirySoon` 21 j / `…Critical` 72 h) et
  **Longhorn** (`LonghornVolumeDegraded` / `…Faulted` / `LonghornDiskAlmostFull` 85 % /
  `LonghornStaleInstanceManager` 24 h / `LonghornInstanceManagerMemoryHigh` > 3 Gi).
  Métriques vérifiées présentes (`certmanager_*`, `longhorn_volume_robustness`).
- `ntfy-server.yaml` : **serveur ntfy self-host** (destinataire des notifications).
  Privé via tailnet plutôt que `ntfy.sh` public. UI exposée sur
  `https://ntfy.<tailnet>.ts.net` (Ingress) et listée dans la home.
- `ntfy-alertmanager.yaml` : bridge **Alertmanager → ntfy** (ntfy n'a pas de receiver
  natif). Le receiver `ntfy` est déjà câblé dans `kube-prometheus-stack-values.yaml`
  (bloc `alertmanager.config`, webhook vers le Service du bridge).

Chaîne : `Prometheus → Alertmanager → bridge ntfy-alertmanager → serveur ntfy → ton tel/navigateur`.

### Voir les alertes dans Grafana (onglet Alerting)

En plus des notifications ntfy, l'**onglet Alerting de Grafana** est branché sur
l'Alertmanager du stack (config dans `grafana.sidecar.datasources` des values) :

- **Alerting > Active notifications / Silences** : alertes firing/pending + silences,
  lues depuis l'Alertmanager `kps` (datasource `Alertmanager`, `implementation:
  prometheus`).
- **Alerting > Alert rules** : les ~33 règles Prometheus en lecture (`manageAlerts:
  true` + `alertmanagerUid` injectés dans la datasource Prometheus via `extraJsonData`).

Les notifications **restent envoyées par Alertmanager → ntfy** (`handleGrafana
ManagedAlerts: false`) : Grafana sert ici de **vue**, pas de moteur d'envoi. Rien à
cliquer dans l'UI — tout est provisionné (cf. principe « Grafana 100 % config »).

### Config du bridge (ConfigMap VERSIONNÉE)

Le bridge lit un fichier de config (format **scfg**, voir `config.scfg` du repo
<https://git.xenrox.net/~xenrox/ntfy-alertmanager>). Avec le **ntfy self-host sans
auth** derrière le tailnet, ce fichier ne contient **aucun secret** (juste l'URL du
service interne + un nom de topic) → il est **committé en ConfigMap** dans
`kube/monitoring/ntfy-alertmanager.yaml` (clé `config`), conformément au principe « tout
dans la config ». Rien à créer à la main.

> 🔐 **Seul cas où ça redevient un Secret** : si tu protèges ntfy par `access-token`,
> ou si tu actives l'authent de l'API Alertmanager (création de silences). Dans ces
> cas, sortir ces credentials de la ConfigMap vers un Secret (et l'injecter/monter à
> part). Tant que ntfy reste ouvert sur le tailnet, ConfigMap suffit.

> Pour t'abonner : ouvre `https://ntfy.<tailnet>.ts.net`, abonne-toi au topic
> `homelab-alerts` (ou via l'app mobile ntfy en pointant le serveur sur cette URL).

### Déployer

```bash
# 1. Serveur ntfy self-host (Deployment + Service + PVC) + son Ingress tailnet
kubectl apply -f kube/monitoring/ntfy-server.yaml
kubectl apply -f kube/tailscale/ingress-dashboards.yaml   # contient l'Ingress "ntfy"

# 2. Bridge ntfy (ConfigMap de conf + Deployment + Service)
kubectl apply -f kube/monitoring/ntfy-alertmanager.yaml

# 3. Règles d'alerte supplémentaires (OOM + cert-manager + Longhorn + Tempo)
kubectl apply -f kube/monitoring/alert-rules/oom-alert-rules.yaml
kubectl apply -f kube/monitoring/alert-rules/infra-alert-rules.yaml
kubectl apply -f kube/monitoring/alert-rules/tempo-alert-rules.yaml

# 4. Receiver Alertmanager + dashboards (déjà dans les values)
helm upgrade kps prometheus-community/kube-prometheus-stack --version 92.3.0 \
  -n monitoring -f kube/monitoring/kube-prometheus-stack-values.yaml
```

### Vérifier

```bash
# Serveur ntfy + bridge tournent
kubectl -n monitoring get pods -l app=ntfy
kubectl -n monitoring get pods -l app=ntfy-alertmanager
# S'abonner au topic sur https://ntfy.<tailnet>.ts.net puis provoquer une alerte
# (le Watchdog est routé vers "null", mais KubePodCrashLooping/OOM notifient).
```

> ⚠️ Non vérifiable hors cluster : tags images (ntfy `v2.23.0`, bridge), syntaxe scfg
> exacte, résolution des Services, et provisioning du cert tailnet pour `ntfy`.
> Tester avec une vraie alerte (ou abaisser temporairement une limite mémoire pour
> déclencher `PodContainerOOMKilled`).

---

## Vérifier

```bash
kubectl -n monitoring get pods
kubectl -n monitoring get pvc                 # PVC Longhorn (prometheus, loki, tempo, grafana, alertmanager)
kubectl -n monitoring get ingress            # grafana… exposés UNIQUEMENT sur le tailnet

# Cibles Prometheus (port-forward rapide)
kubectl -n monitoring port-forward svc/kps-kube-prometheus-stack-prometheus 9090:9090
# puis http://localhost:9090/targets
```

---

## Tempo : garde-fous (leçon du 2026-09-10)

Vécu : `storage-tempo-0` est tombé à 0 octet disponible : le WAL s'est coincé
sur 2 blocs réessayés à l'infini, et Tempo a continué d'**ingérer** tout en ne
servant **plus aucune trace interrogeable**. Ça ne s'est pas réparé seul.

| Levier (`tempo-values.yaml`)                    | Rôle |
| ----------------------------------------------- | ---- |
| `overrides.defaults.ingestion.rate_limit_bytes` | **plafond d'ingestion** (5 Mo/s, à calibrer) : borne le pire cas |
| `global.max_bytes_per_trace`                    | une trace pathologique isolée ne dépasse pas 10 Mo |
| `ingester.max_block_duration: 30m`              | blocs plus courts → le WAL se vide plus souvent |
| `resources`                                     | QoS Burstable au lieu de BestEffort + plafond mémoire |
| `alert-rules/tempo-alert-rules.yaml`            | prévient 48 h avant, et sur le flush qui échoue |

> ⚠️ **Agrandir le volume ne protège de rien à soi seul** : sans plafond
> d'ingestion, une boucle de retry remplit 20Gi aussi vite que 10. Contrepartie :
> au-delà du plafond, les spans sont **jetés** (429) — le relever **avant** de
> constater des trous (`TempoNotIngesting` mentionne ce cas).

### Agrandir le PVC Tempo

`volumeClaimTemplates` est **IMMUABLE** sur un StatefulSet : changer
`persistence.size` puis `helm upgrade` échoue (`Forbidden: updates to statefulset
spec for fields other than 'replicas', 'template'...`). Agrandir le PVC d'abord,
puis recréer le StatefulSet en gardant le pod vivant :

```bash
# 1. Agrandir le PVC en place (SC longhorn : allowVolumeExpansion, resize à chaud)
kubectl -n monitoring patch pvc storage-tempo-0 \
  -p '{"spec":{"resources":{"requests":{"storage":"20Gi"}}}}'
kubectl -n monitoring get pvc storage-tempo-0 -w     # attendre CAPACITY = 20Gi

# 2. Mettre persistence.size: 20Gi dans tempo-values.yaml, puis supprimer le
#    StatefulSet SANS toucher au pod ni au PVC
kubectl -n monitoring delete statefulset tempo --cascade=orphan

# 3. Helm recrée le StatefulSet avec le nouveau volumeClaimTemplate
helm upgrade --install tempo grafana-community/tempo --version 2.4.0 \
  -n monitoring -f kube/monitoring/tempo-values.yaml

# 4. Redémarrer le pod pour qu'il prenne le nouveau spec
kubectl -n monitoring delete pod tempo-0
```

> **Note chart** : `grafana/tempo` est **déprécié** ; on utilise sa reprise
> `grafana-community/tempo` en **2.x** (Tempo 2.10). Le chart 3.x (Tempo 3.0 :
> plus d'ingester ni de compactor, live-store, métriques changées) demande de
> réécrire les values et `tempo-alert-rules.yaml` : chantier dédié.

---

## Upgrade des charts 2026-10 (cluster déjà installé)

Ordre : CRDs → kps → loki → tempo → alloy (→ pyroscope). Lire `helm list -n
monitoring` avant : les anciennes commandes n'étaient pas épinglées, les versions
live peuvent différer.

```bash
export KUBECONFIG=./talos/kubeconfig
helm repo add grafana-community https://grafana-community.github.io/helm-charts
helm repo update
helm list -n monitoring

# 1. kps 92.3.0 = prometheus-operator v0.94.1. Helm ne met JAMAIS à jour les CRDs
#    d'un chart déjà installé → les appliquer à la main AVANT l'upgrade.
for crd in alertmanagerconfigs alertmanagers podmonitors probes prometheusagents \
           prometheuses prometheusrules scrapeconfigs servicemonitors thanosrulers; do
  kubectl apply --server-side --force-conflicts -f \
    https://raw.githubusercontent.com/prometheus-operator/prometheus-operator/v0.94.1/example/prometheus-operator-crd/monitoring.coreos.com_${crd}.yaml
done
helm upgrade kps prometheus-community/kube-prometheus-stack --version 92.3.0 \
  -n monitoring -f kube/monitoring/kube-prometheus-stack-values.yaml
# (92.x ajoute nodeSelector kubernetes.io/os=linux → Prometheus/AM/operator
#  redémarrent une fois.)

# 2. Loki : même release, nouveau repo (grafana-community). deploymentMode passe à
#    Monolithic (ex-SingleBinary) ; labels de sélection et nom du StatefulSet
#    inchangés → upgrade en place.
helm upgrade loki grafana-community/loki --version 18.15.1 \
  -n monitoring -f kube/monitoring/loki-values.yaml
# Si refus « StatefulSet ... Forbidden: updates to statefulset spec » (VCT des
# vieux charts sans apiVersion/kind) : supprimer le STS SANS les pods ni le PVC,
# puis relancer la commande ci-dessus.
#   kubectl -n monitoring delete statefulset loki --cascade=orphan

# 3. Tempo : même release, nouveau repo, Tempo 2.9 → 2.10 (chart 2.x)
helm upgrade tempo grafana-community/tempo --version 2.4.0 \
  -n monitoring -f kube/monitoring/tempo-values.yaml

# 4. Alloy
helm upgrade alloy grafana/alloy --version 1.13.1 \
  -n monitoring -f kube/monitoring/alloy-values.yaml

kubectl -n monitoring get pods | grep -vE 'Running|Completed'
```

> Breaking changes relus, sans impact sur nos values : Loki 7→18 (monitoring
> intégré refondu, MinIO déprécié, Cilium NetworkPolicy retirées — non utilisés),
> Alloy 1.17→1.20 (composants non utilisés ; `memory_limiter` prend les défauts GC
> upstream), Grafana passe au chart `grafana-community/grafana` 13.x **via** kps.

---

## Pyroscope (optionnel)

Quatrième pilier, à côté des métriques, logs et traces : **quel code détient les
octets vivants ?** (`memory:inuse_space` par pile d'allocation → fuites mémoire ;
`process_cpu` → pics CPU). Collecte en **push depuis le SDK** de l'app (ex.
`@pyroscope/nodejs`), **pas d'eBPF** (ne symbolise pas les stacks JIT et ne donne
aucun profil mémoire). Sans app instrumentée, inutile de le déployer.

- Stockage local `longhorn` 10Gi, rétention 7 j, garde-fou disque
  `pyroscopedb.retention-policy-min-free-disk-gb=1` (le défaut 10 GiB purgerait en
  permanence sur 10Gi).
- Se consulte **dans Grafana** : menu **Profiles** (app plugin `grafana-pyroscope-app`)
  ou Explore. La vue **Diff** (même pod à deux moments) est celle qui tranche une fuite.
- Côté app : pousser vers `http://pyroscope.monitoring.svc.cluster.local:4040`.

```bash
kubectl -n monitoring get pod -l app.kubernetes.io/name=pyroscope
kubectl -n monitoring get pvc | grep pyroscope
```

---

## Scaling 1 → 3 nodes

- **Alloy** est un DaemonSet → se déploie tout seul sur les nouveaux nodes.
- **Prometheus / Alertmanager / Grafana** : 1 réplica suffit (passer à 2 pour la
  HA si besoin). Les PVC Longhorn suivent le node où le pod est schedulé.
  Référence HA (survit à la perte d'1 node sur 3) : Alertmanager ×3
  (gossip), Prometheus ×2 (pas de Thanos), Grafana ×2 **stateless** avec l'état
  dans Postgres (CNPG) — anti-affinité **soft** + PDB partout.
- **Loki** : pour de la vraie scalabilité, repasser en `deploymentMode:
  SimpleScalable` + un object store (S3/MinIO) au lieu du filesystem.
- **Longhorn** : penser à passer les volumes en `replicaCount: 3` (cf. `../longhorn`).

---

## Désinstaller

```bash
# Retirer d'abord les Ingress tailnet grafana/prometheus/alertmanager/ntfy de
# kube/tailscale/ingress-dashboards.yaml, puis réappliquer ce fichier.
helm -n monitoring uninstall pyroscope 2>/dev/null
helm -n monitoring uninstall alloy tempo loki kps
# /!\ supprime les PVC (toutes les données metrics/logs/traces) :
kubectl -n monitoring delete pvc --all
kubectl delete namespace monitoring
```
