# Homelab Talos

Cluster **Kubernetes sur Talos Linux**, entièrement **déclaratif et déployé en GitOps** :
chaque brique (CNI, stockage, TLS, monitoring, accès) est un dossier versionné avec son
README, appliqué par la CI au merge sur `main`. Il héberge mes projets data
([Fuel Watch](https://github.com/mathis-lab/fuel-watch), [Legidata](https://github.com/mathis-lab/legidata-opendata)),
un LLM local et des **serveurs MCP protégés par OAuth** qui permettent à des agents IA
(Claude) de piloter et diagnostiquer l'infra.

> Ce dépôt est une **copie publique en lecture seule** du dépôt privé qui déploie le
> cluster : mêmes manifests, identifiants et noms réseau remplacés par des exemples
> (`admin@example.com`, `tailnet-xxxx.ts.net`). Les workflows GitHub Actions sont gardés
> à titre d'exemple dans [`.github/workflows-desactives/`](.github/workflows-desactives/) :
> ils ne s'exécutent pas ici.

## Architecture

```mermaid
flowchart LR
    internet((Internet)) -->|HTTPS| gw[Gateway Cilium]
    gw -->|demo, sans auth| demo[App demo]
    gw --> pom[Pomerium<br/>OAuth Google]
    pom --> mcp[Serveurs MCP<br/>kubectl · Grafana · DNS · navigateur · n8n]
    agent([Agent IA Claude]) -->|MCP| pom
    pc([PC admin]) -->|tailnet| ts[Tailscale operator]
    ts --> ui[Grafana · Longhorn · Hubble · homepage]
    ts --> dev[Devbox SSH]
    gh[GitHub Actions] -->|tailnet éphémère| api[API server]
    subgraph cluster[Cluster Talos]
      gw
      demo
      pom
      mcp
      ts
      ui
      dev
      api
      data[(PostgreSQL CNPG · MongoDB · Redis)]
      ollama[Ollama GPU]
      obs[Prometheus · Loki · Tempo · Grafana]
    end
    mcp --> api
    mcp --> obs
```

| Domaine | Briques |
| ------- | ------- |
| OS et cluster | Talos Linux, dual-stack IPv4/IPv6, prêt multi-node |
| Réseau | Cilium (remplace kube-proxy, Gateway API, Hubble), Tailscale (accès privé zero-trust) |
| Stockage et données | Longhorn, CloudNativePG (PostgreSQL HA), opérateur MongoDB, Redis |
| Sécurité | cert-manager (Let's Encrypt), Pomerium + OAuth, CiliumNetworkPolicy default-deny, PSA |
| Observabilité | kube-prometheus-stack, Loki, Tempo, Pyroscope, alertes ntfy |
| IA | Ollama sur GPU, Langfuse, OpenHands, n8n, serveurs MCP maison (Go) |
| Déploiement | GitHub Actions → `kubectl diff` en PR, apply au merge, images `sha-<commit>` figées |

## Organisation

Deux mondes, deux dossiers :

| Dossier | Contenu | Point d'entrée |
| ------- | ------- | -------------- |
| [`talos/`](talos/) | OS & cluster : patches machine, génération/application de la config, bootstrap, upgrades Talos + Kubernetes. Fichiers générés (secrets, `talosconfig`, `kubeconfig`) ici, hors git. | [`talos/README.md`](talos/README.md), [`talos/UPGRADE.md`](talos/UPGRADE.md) |
| [`kube/`](kube/) | Tout ce qui tourne **dans** Kubernetes : CNI, stockage, TLS, expo, monitoring, accès tailnet (une brique = un dossier) + workloads applicatifs (`kube/systems/`). | [`kube/README.md`](kube/README.md) (ordre d'installation + versions) |

Transverse : [`CLAUDE.md`](CLAUDE.md) (règles de travail des agents IA sur ce dépôt),
[`lesson.md`](lesson.md) (pièges déjà payés).

> Toutes les commandes se lancent **depuis la racine du repo** (chemins préfixés
> `talos/…` ou `kube/…`) :
>
> ```bash
> export TALOSCONFIG=./talos/talosconfig KUBECONFIG=./talos/kubeconfig
> ```

## Portail & accès

- **Public** : la demo `demo.mathis-garcia.fr`, **sans auth** (Gateway →
  `web.demo` en direct : `kube/gateway/`, `kube/systems/app/`) ;
- **Connecteurs Claude** (MCP distants, OAuth Google `admin@example.com` seul) :
  `mcp-kube.mathis-garcia.fr/mcp` (kubectl, écriture),
  `mcp-monitoring.mathis-garcia.fr/mcp` (Grafana, lecture),
  `mcp-browser.mathis-garcia.fr/mcp` (navigateur vers les UIs du cluster),
  `mcp-n8n.mathis-garcia.fr/mcp` (workflows n8n),
  `mcp-dns.mathis-garcia.fr/mcp` (zone DNS OVH, écriture),
  `mcp-fuel.mathis-garcia.fr/mcp` (Fuel Watch, lecture),
  `mcp-legidata.mathis-garcia.fr/mcp` (Legidata, lecture) et
  `mcp-legidata-sql.mathis-garcia.fr/mcp` (SQL sur la base Legidata, lecture) → [`kube/mcp-auth/`](kube/mcp-auth/README.md).
  Claude Code : [`.mcp.json`](.mcp.json).

**Tout le reste : tailnet uniquement** — rien d'autre sur internet ni sur le LAN
(cf. [`kube/README.md`](kube/README.md) § Exposition) :

- portail [`home.<tailnet>.ts.net`](kube/homepage/) + Grafana, Longhorn, Hubble…
  (`kube/tailscale/`) ;
- devbox en SSH : `ssh -A dev@devbox.<tailnet>.ts.net`
  ([`kube/systems/devbox/`](kube/systems/devbox/README.md)) ;
- MongoDB / Redis depuis le PC : `mongodb-0.<tailnet>.ts.net:27017`,
  `redis.<tailnet>.ts.net:6379`.

**Secrets applicatifs** : hors git, `kubectl create secret` documenté dans le README
de chaque composant (`kube/systems/devbox/`, `kube/systems/redis/`, `kube/monitoring/`,
`kube/tailscale/`, `kube/systems/mongodb/`, …). Valeurs locales : `secrets.txt`
(gitignore).

## Metrics (CPU / RAM dans k9s)

k9s et `kubectl top` lisent l'API `metrics.k8s.io` (pas Prometheus) : il faut le
**metrics-server**, sinon les colonnes `CPU`/`MEM` affichent `n/a`. Installation +
cert kubelet propre à Talos : [`kube/metrics-server/README.md`](kube/metrics-server/README.md).

```bash
kubectl top nodes
kubectl top pods -A
```
