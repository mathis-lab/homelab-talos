# Connecteur Claude DNS OVH (écriture)

Les zones DNS du compte OVH (**`mathis-garcia.fr`** par défaut, et tout domaine acheté
ensuite) sont gérables depuis Claude par un serveur MCP distant : **https://mcp-dns.mathis-garcia.fr/mcp**.

L'OAuth, la connexion Google, la liste d'accès et la route publique sont dans le Pomerium partagé
([`../mcp-auth`](../mcp-auth/README.md)). Le serveur est **maison** ([`app/`](app/), Go, ~450 lignes hors tests) :
les MCP OVH existants ne bornent pas les droits à une zone. Le MCP officiel hébergé par OVH se connecte avec
le compte entier, et les projets communautaires exposent toute l'API.

```
Claude ─OAuth─▶ mcp-dns.mathis-garcia.fr ─▶ Pomerium (mcp-auth) ─▶ mcp-dns ─clé API zone─▶ eu.api.ovh.com
```

| Fichier | Rôle |
|---------|------|
| [`app/`](app/) | code Go (SDK MCP officiel `modelcontextprotocol/go-sdk`, client `ovh/go-ovh`) + `Dockerfile` |
| [`mcp-dns.yaml`](mcp-dns.yaml) | ServiceAccount (sans jeton), Deployment, Service |
| [`networkpolicy.yaml`](networkpolicy.yaml) | CNP : entrée Pomerium seul ; sortie DNS + `eu.api.ovh.com:443` |
| [`namespace.yaml`](namespace.yaml) | ns `mcp-dns`, PSA `restricted` |
| [`../../.github/workflows-desactives/kube-deploy.yml`](../../.github/workflows-desactives/kube-deploy.yml) | build → `ghcr.io/mathis-lab/talos-mcp-dns:sha-<commit>` + déploiement ([`../mcp`](../mcp/README.md)) |

Namespace `mcp-dns`, aucun objet cluster-scoped, aucun accès à l'API Kubernetes.

## Outils

| Outil | Effet |
|-------|-------|
| `dns_list_zones` | zones gérables + zone par défaut |
| `dns_list_records` | liste les enregistrements (filtres `fieldType`, `subDomain`, `@` = apex) |
| `dns_get_record` | détail d'un enregistrement par id |
| `dns_export_zone` | zone complète au format BIND (sauvegarde, relecture) |
| `dns_create_record` | crée un enregistrement, puis **rafraîchit la zone** |
| `dns_update_record` | change sous-domaine / valeur / TTL (pas le type), puis rafraîchit |
| `dns_delete_record` | supprime par id, puis rafraîchit |

Chaque outil prend un paramètre `zone` facultatif (absent = zone par défaut).

### Zones

`DNS_ZONES` ([`mcp-dns.yaml`](mcp-dns.yaml)) : liste séparée par des virgules, **la première est la zone par
défaut** ; `*` = toutes les zones DNS du compte OVH, relues (`GET /domain/zone`) à chaque appel visant une autre
zone : **un domaine acheté plus tard est pris sans PR ni redéploiement**. Valeur actuelle :
`mathis-garcia.fr,*`. Pour revenir à une liste fermée : `mathis-garcia.fr,autre.fr` (et une clé
bornée à ces zones). Une zone hors liste (ou absente du compte) est refusée avant tout appel d'écriture.

Chez OVH, une modification n'est servie qu'après `POST /refresh` : le serveur le fait après **chaque**
écriture. La propagation suit ensuite le TTL (quelques minutes).

## Accès et garde-fous

- **Qui :** `admin@example.com` (`policy` de la route dans
  [`../mcp-auth/pomerium-config.yaml`](../mcp-auth/pomerium-config.yaml)). Pas de `deny` d'outil : les
  écritures sont l'objet du connecteur. Règle de [`CLAUDE.md`](../../CLAUDE.md) : écriture **sur demande
  explicite** seulement.
- **Tous droits sur les zones** (choix du 2026-10-26, étendu à toutes les zones du compte le 2026-12-20) :
  tous types (`NS`, `MX`, `SRV`… compris), tous sous-domaines, apex compris. Le serveur ne vérifie que la
  syntaxe du sous-domaine et le TTL. Seule borne : la **clé API OVH** limitée à `GET /domain/zone` +
  `/domain/zone/*` : même avec le pod compromis, ni facturation, ni renouvellement, ni transfert de domaine
  (`/domain/{domaine}` n'est pas couvert), ni reste du compte. Mais **toutes** les zones DNS du compte sont
  modifiables (y compris `reset` d'une zone). Conséquence : une écriture ratée peut couper `demo`, Pomerium
  (`auth`), les connecteurs `mcp-*` (celui-ci compris) ou le mail d'un domaine ; on répare alors depuis
  l'espace client OVH.
- **Journal :** chaque écriture est loguée par le pod (JSON, enregistrement avant/après, erreurs comprises →
  Loki), et Pomerium logue qui a appelé quel outil avec quels paramètres.
- **Réseau** ([`networkpolicy.yaml`](./networkpolicy.yaml)) : n'accepte que Pomerium (8000) ; ne joint que
  le DNS du cluster et `eu.api.ovh.com:443` (règle `toFQDNs`). Sondes en `exec` (`/mcp-dns healthcheck`),
  donc pas d'entrée `host`.
- **Ce qui sort :** le contenu de la zone part chez Anthropic avec la conversation. Il est public de toute
  façon, hors TXT de vérification éventuels.

## Prérequis (une fois)

1. [`../mcp-auth`](../mcp-auth/README.md) : DNS `mcp-dns.mathis-garcia.fr` (A, même IP que `demo`, à
   créer **à la main** dans l'espace client : le connecteur ne s'amorce pas lui-même), listener `https-mcp-dns`,
   route Pomerium.
2. **Clé API OVH bornée aux zones DNS.** Ouvrir **https://eu.api.ovh.com/createToken/** (connexion au compte OVH) :
   - *Application name* `mcp-dns-talos-2`, *Application description* `Connecteur Claude DNS (cluster talos), toutes zones` ;
   - *Validity* **Unlimited** (rotation à la main, voir plus bas) ;
   - *Rights*, **exactement** ces cinq lignes (et rien sur `/*`) :

     | Méthode | Chemin |
     |---------|--------|
     | `GET` | `/domain/zone` |
     | `GET` | `/domain/zone/*` |
     | `POST` | `/domain/zone/*` |
     | `PUT` | `/domain/zone/*` |
     | `DELETE` | `/domain/zone/*` |

     `GET /domain/zone` liste les zones (pour `*` dans `DNS_ZONES`) ; `/domain/zone/*` couvre `record`,
     `record/{id}`, `refresh` et `export` de chaque zone. Liste fermée à la place (`DNS_ZONES` sans `*`) :
     `GET/POST/PUT/DELETE /domain/zone/<zone>/*` par zone, sans la ligne `GET /domain/zone`.
   - *Restricted IPs* (optionnel) : l'IPv4 publique de la box (`dig +short demo.mathis-garcia.fr`).
     Ça restreint encore plus, mais la clé casse si la box change d'IP ou si le pod sort en IPv6.
   - Noter **Application key**, **Application secret**, **Consumer key** dans `secrets.txt`.
3. **Image** sur ghcr : buildée au merge sur `main` par la CI [`kube-deploy`](../mcp/README.md) (tag
   `sha-<commit>` figé, jamais `latest`), ou *Actions → kube-deploy → Run workflow → mcp*.

## Déployer

> **Depuis 2026-12, la CI [`kube-deploy`](../mcp/README.md) applique les manifests de cette brique à chaque merge
> sur `main`** (`kube/mcp/deploy.sh apply`). Restent à la main : les Secrets, le RBAC cluster-wide et la création
> du Namespace (première installation). Les commandes ci-dessous servent à l'installation initiale ou sans CI.

```bash
export KUBECONFIG=./talos/kubeconfig
kubectl apply -f kube/mcp-dns/namespace.yaml -f kube/mcp-dns/networkpolicy.yaml

# Clé API OVH (HORS git, valeurs dans secrets.txt)
kubectl -n mcp-dns create secret generic mcp-dns-ovh \
  --from-literal=application-key='CHANGER' \
  --from-literal=application-secret='CHANGER' \
  --from-literal=consumer-key='CHANGER'

# Pull de l'image ghcr PRIVÉE : recopier le secret de la devbox (même PAT read:packages)
kubectl -n mcp-dns create secret generic ghcr-pull --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=<(kubectl -n dev get secret ghcr-pull \
    -o go-template='{{index .data ".dockerconfigjson" | base64decode}}')

kube/mcp/deploy.sh apply mcp-dns      # PAS `kubectl apply -f mcp-dns.yaml` : le tag d'image est injecté ici
kubectl -n mcp-dns rollout status deployment/mcp-dns
```

Puis la route côté [`../mcp-auth`](../mcp-auth/README.md) (listener, HTTPRoute, CNP et config Pomerium) et la
tuile de la home :

```bash
kubectl apply -f kube/gateway/gateway.yaml
kubectl -n kube-system get certificate mcp-dns-homelab-tls -w      # READY=True (DNS propagé avant)
kubectl apply -f kube/mcp-auth/networkpolicy.yaml -f kube/mcp-auth/httproute.yaml
kube/mcp/deploy.sh apply mcp-auth     # config Pomerium (ConfigMap hachée → redémarrage automatique)
kubectl apply -f kube/homepage/homepage.yaml && kubectl -n homepage rollout restart deploy/homepage
```

Nouvelle image (merge qui touche `app/`) : la CI construit `sha-<commit>` et met à jour le Deployment, rien à faire.

Rotation de la clé : en créer une nouvelle (même procédure), recréer le Secret
(`--dry-run=client -o yaml | kubectl apply -f -`), `rollout restart`, puis révoquer l'ancienne
(`DELETE /me/api/credential/{id}` depuis la console API OVH, ou *Espace client → Mon compte → Gestion des clés API*).

## Vérifier

```bash
kubectl -n mcp-dns get pods
kubectl -n mcp-dns logs deploy/mcp-dns | head -1          # "mcp-dns démarré", zones, version
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://mcp-dns.mathis-garcia.fr/mcp   # 401
```

Puis **claude.ai → Paramètres → Connecteurs → Ajouter un connecteur personnalisé** :
`https://mcp-dns.mathis-garcia.fr/mcp` (connexion Google). Tester : « liste les enregistrements DNS »
(lecture), puis « crée un TXT `mcp-test` = `ok` » et « supprime-le » (écriture). Enfin « supprime `demo` »
doit être **refusé**.

Écritures passées : `kubectl -n mcp-dns logs deploy/mcp-dns | grep '"msg":"dns '`.

| Symptôme | Piste |
|----------|-------|
| `ImagePullBackOff` | Secret `ghcr-pull` absent du ns, PAT expiré, ou image jamais buildée (CI `kube-deploy`) |
| Outil en erreur `This call is not granted` / 403 OVH | droits de la clé : les 5 lignes `/domain/zone` + `/domain/zone/*` exactes |
| `zone "x" non gérée` | zone absente du compte OVH (ou hors `DNS_ZONES` sans `*`) : `dns_list_zones` |
| `This credential is not valid` | consumer key jamais validée (page createToken pas finie) ou révoquée |
| Timeout vers `eu.api.ovh.com` | CNP : `hubble observe --namespace mcp-dns --verdict DROPPED` (toFQDNs exige la règle DNS) |
| `Invalid signature` / horloge | dérive d'horloge du node (le client recale sur `/auth/time`, joignable par la même règle) |
| 502 sur `mcp-dns.…` | pod absent, ou CNP de sortie Pomerium (`../mcp-auth/networkpolicy.yaml`) pas réappliquée |

## Désinstaller

```bash
kubectl delete -f kube/mcp-dns/mcp-dns.yaml
kubectl delete namespace mcp-dns
```

Puis révoquer la clé API chez OVH, retirer la route de `../mcp-auth/pomerium-config.yaml` (et rejouer la
config), le hostname et le `sectionName` de `../mcp-auth/httproute.yaml`, le bloc `mcp-dns` de
`../mcp-auth/networkpolicy.yaml`, le listener `https-mcp-dns` de `../gateway/gateway.yaml`, la tuile de la
home et l'enregistrement DNS `mcp-dns`.
