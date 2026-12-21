# kube/systems — déploiement continu des apps

Chaque app a son dossier (`README.md` + manifests) **et** un `kustomization.yaml` qui liste
ses manifests « plain ». La racine [`kustomization.yaml`](kustomization.yaml) les agrège :
c'est ce que la CI [`kube-deploy`](../../.github/workflows-desactives/kube-deploy.yml) construit et
réapplique à **chaque merge sur `main`** qui touche `kube/systems/` (brique [`deploy.yaml`](deploy.yaml) de
[`kube/deploy`](../deploy/README.md)) ; [`deploy.sh`](deploy.sh) en est le raccourci à la main.

| Événement | Ce que fait la CI |
|-----------|-------------------|
| PR | **rien** (pas de CI sur les PR : valider en local avec `deploy.sh render` / `diff`) |
| push sur `main` (= merge) / lancement manuel | build + push des images dont le tag n'existe pas encore, rendu `deploy.sh render` de chaque app et de la racine, puis `deploy.sh diff` (dans les logs) et `deploy.sh apply` |

### Tags d'image : `latest` publié, jamais déployé

Chaque build de `main` publie aussi `latest` (lisibilité dans GitHub Packages), mais le cluster
ne le consomme **jamais** : les images maison (`devbox`, `status`, `opencode`) sont déployées avec un tag
**immuable** `sha-<12 car.>` = dernier
commit qui a touché leur contexte de build (`devbox/image/`, `status/app/`, `opencode/image/`). Les manifests ont
un tag factice `set-by-deploy-sh` ; `deploy.sh` génère un overlay kustomize temporaire qui
injecte le vrai tag (`images:` → `newTag`). Conséquences :

- le tag ne change que si l'image change : un merge qui ne touche que des manifests ne rebuild
  rien et ne redémarre pas la devbox ;
- la CI construit exactement le tag que `deploy.sh` déploiera, avant de déployer ;
- **ne jamais** faire `kubectl apply -f devbox.yaml` / `-k kube/systems` à la main
  (`ImagePullBackOff` sur `set-by-deploy-sh`) : toujours passer par le script ;
- rollback = revert du commit fautif dans le contexte puis merge ; récupérer une nouvelle
  version d'outil sans autre modif = toucher un fichier du contexte (ex. bump de version).

```bash
kube/systems/deploy.sh images          # app, image, contexte, tag courant
kube/systems/deploy.sh render [app]    # manifests rendus avec les tags
kube/systems/deploy.sh diff   [app]    # kubectl diff
kube/systems/deploy.sh apply  [app]    # kubectl apply (sans [app] : la racine, comme la CI)
```

Historique git complet requis (`git fetch --unshallow` sur un clone superficiel). Un contexte
modifié et non commité donne un tag `-dirty`, refusé par `diff`/`apply`.

Règles du déploiement :

- **Client-side apply, sans `--prune`** : rien n'est jamais supprimé. Retirer un manifest du
  repo ne retire pas l'objet du cluster : le `kubectl delete` reste à faire à la main (README
  de l'app). Les **Secrets créés à la main** ne sont dans aucun manifest : jamais touchés.
- Les champs posés par un controller et non modifiés dans le repo sont conservés (3-way merge) :
  `externalName` du Service `ollama-pc` (operator Tailscale), `restartedAt` d'un rollout restart…
- Manifest inchangé = aucun restart. Un Deployment/StatefulSet **modifié** redémarre au merge,
  **devbox comprise** (sessions SSH / Claude coupées).
- **Hors CI** (restent manuels, cf. README de l'app) : les releases **helm** n8n et OpenHands
  (l'opérateur MongoDB et le device plugin NVIDIA sont dans `deploy.yaml`), les **one-shot** (`mongodb/restore-*.yaml`,
  `openhands/llm-profiles.yaml`), et les objets **cluster-scoped sensibles** retirés par la
  racine (`ClusterRole`/`ClusterRoleBinding` `status-reader`, `RuntimeClass` `nvidia`).
- Une **nouvelle image** = nouveau tag = Deployment/StatefulSet modifié = restart au merge.

**Ajouter un manifest** à une app = l'ajouter à son `kustomization.yaml` (sinon la CI ne le
voit pas). **Ajouter une app** = son dossier + `kustomization.yaml` (Namespace compris), l'entrée dans la racine.

## Accès de la CI au cluster

Depuis la PR 5 du chantier « CI par brique », `kube/systems` est une brique de [`kube/deploy`](../deploy/README.md)
([`deploy.yaml`](deploy.yaml)) : la CI [`kube-deploy`](../../.github/workflows-desactives/kube-deploy.yml) la déploie avec
l'identité **`tag:ci-admin`** (identité fédérée OIDC bornée à `main` de ce repo, groupe `talos-infra-deployers` =
cluster-admin). L'ancienne identité `tag:ci` (sujet `repo:mathis-lab/homelab-talos:*`, groupe borné
`talos-systems-deployers`) n'est plus utilisée par ce repo : son RBAC et son grant ACL ont été retirés le 2026-12-21.

La CI déploie aussi les charts `community-operator` (MongoDB) et `nvidia-device-plugin` (helm diff, puis upgrade
seulement si le diff n'est pas vide). n8n et OpenHands restent manuels (README des apps).

Une **nouvelle app** n'a besoin d'aucun RBAC : son dossier, sa `kustomization.yaml`
(avec son `namespace.yaml` s'il en a un) et l'entrée dans la racine suffisent.

## Vérifier

```bash
# Ce que la CI appliquerait maintenant (vide si cluster et repo sont alignés)
kube/systems/deploy.sh diff          # toute la brique (charts compris)
kube/systems/deploy.sh diff devbox   # une app
```

Puis Actions → **kube-deploy** → *Run workflow* → `systems`.

