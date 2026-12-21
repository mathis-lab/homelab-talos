#!/usr/bin/env bash
# Déploiement des briques infra de kube/ (une brique = un dossier avec un deploy.yaml).
# Utilisé par .github/workflows/kube-deploy.yml, et à la main depuis la racine du repo (admin).
#
#   kube/deploy/deploy.sh modules               # briques connues : "brique mode", dans l'ordre de déploiement
#   kube/deploy/deploy.sh changed <base> <head> # briques `auto` touchées entre deux commits (une par ligne)
#   kube/deploy/deploy.sh render  <brique>      # contrôle hors cluster (YAML, pas de Secret, versions) + manifests
#   kube/deploy/deploy.sh diff    <brique>      # kubectl diff + helm diff (lecture seule)
#   kube/deploy/deploy.sh apply   <brique>      # pre → charts helm → kustomize → manifests → restarts déclarés
#   kube/deploy/deploy.sh images  [brique]      # images maison : "brique app image contexte tag" (une par ligne)
#   kube/deploy/deploy.sh tag     <brique> <app># tag figé d'une image maison (sha-<12 car.> du dernier commit du contexte)
#
# Brique kustomize (kube/systems, kube/mcp) : KUSTOMIZE_DIR=<dossier> restreint render/diff/apply à une
# sous-kustomization (une app), ex. KUSTOMIZE_DIR=kube/systems/devbox ; NO_HELM=1 saute les charts
# (c'est ce que font les wrappers kube/systems/deploy.sh et kube/mcp/deploy.sh avec une app).
#
# Par défaut, diff/apply ne traitent que les parties `auto`. DEPLOY_ALL=1 (workflow_dispatch) inclut les
# parties `manual` (brique en mode manual, ou chart marqué mode: manual). Les parties `local` (ce dont la CI
# dépend elle-même : CNI, operator Tailscale) ne sont JAMAIS traitées en CI (GITHUB_ACTIONS=true) : seulement
# à la main, depuis le PC admin, avec DEPLOY_ALL=1.
#
# Descripteur kube/<brique>/deploy.yaml (chemins relatifs au dossier de la brique) :
#
#   mode: auto              # auto = au merge sur main ; manual = workflow_dispatch ; local = PC admin seulement
#   pre:                    # manifests appliqués AVANT les charts (Namespace, Cluster CNPG…)
#     - namespace.yaml
#   helm:                   # releases, dans l'ordre ; toujours --version, jamais de --set
#     - release: kps
#       namespace: monitoring
#       chart: prometheus-community/kube-prometheus-stack   # <repo>/<chart> ou oci://…
#       repo: https://prometheus-community.github.io/helm-charts   # (absent pour oci://)
#       version: 92.3.0
#       values: [kube-prometheus-stack-values.yaml]
#       mode: manual        # optionnel : surcharge le mode de la brique pour ce chart (manual | local)
#   kustomize: .            # kustomization appliquée (kubectl apply -k, client-side) après les charts
#   paths: [kube/mcp-]      # préfixes de chemins qui déclenchent AUSSI la brique (en plus de kube/<brique>/)
#   images:                 # images maison $REGISTRY/talos-<app>, tag injecté dans la kustomization (jamais latest)
#     - app: devbox
#       context: kube/systems/devbox/image
#   manifests:              # manifests appliqués APRÈS les charts (objets des CRDs des charts)
#     - alert-rules
#   restart:                # ns/kind/nom redémarrés (rollout restart) si le diff des manifests n'est pas vide
#     - homepage/deployment/homepage
#
# Garde-fous : jamais de --prune ni de delete (une suppression reste une commande admin documentée),
# jamais de Secret (créés à la main, cf. README des briques). Helm : --version obligatoire, refus d'un
# downgrade, chart inchangé (helm diff vide) = aucun upgrade, --rollback-on-failure (attente des pods).
# Les CRDs des charts qui ne les mettent pas à jour (kps…) restent une étape manuelle du README.
# kube/systems et kube/mcp (+ kube/mcp-*, kube/ops-toolbox via paths:) sont des briques kustomize comme les autres.
set -euo pipefail

cd "$(dirname "$0")/../.."

# Ordre de déploiement (dépendances : PriorityClasses et cert-manager d'abord, homepage en dernier).
# Une brique sans deploy.yaml est ignorée. Nouvelle brique = l'ajouter ici + son deploy.yaml.
ORDER=(
  priorityclasses
  cilium
  cert-manager
  gateway
  jellyfin
  tailscale
  longhorn
  metrics-server
  cloudnative-pg
  clickhouse-operator
  monitoring
  langfuse
  mcp
  systems
  homepage
)

HELM_TIMEOUT="${HELM_TIMEOUT:-10m}"
REGISTRY="${REGISTRY:-ghcr.io/mathis-lab}"

die() { echo "deploy.sh: $*" >&2; exit 1; }

desc() { echo "kube/$1/deploy.yaml"; }

known() {
  local m
  for m in "${ORDER[@]}"; do [ "$m" = "$1" ] && [ -f "$(desc "$m")" ] && return 0; done
  return 1
}

mode_of() { yq -r '.mode // "auto"' "$(desc "$1")"; }

# Une partie (brique ou chart) de mode <mode> est-elle traitée dans ce run ?
selected() {
  case "$1" in
    auto)   return 0 ;;
    manual) [ "${DEPLOY_ALL:-0}" = 1 ] ;;
    local)  [ "${DEPLOY_ALL:-0}" = 1 ] && [ "${GITHUB_ACTIONS:-}" != true ] ;;
    *)      return 1 ;;
  esac
}

# Comment lancer une partie non sélectionnée.
how() {
  case "$1" in
    local) echo "mode local : jamais en CI, depuis le PC admin : DEPLOY_ALL=1 kube/deploy/deploy.sh apply $2" ;;
    *)     echo "mode manual : workflow_dispatch module=$2 (ou DEPLOY_ALL=1 à la main)" ;;
  esac
}

# Arguments `-f <chemin>` d'une liste de manifests (pre | manifests), un par ligne.
manifest_args() {
  local m="$1" key="$2" p
  while IFS= read -r p; do
    [ -n "$p" ] || continue
    [ -e "kube/$m/$p" ] || die "$m : manifest introuvable kube/$m/$p"
    printf -- '-f\nkube/%s/%s\n' "$m" "$p"
  done < <(yq -r ".${key} // [] | .[]" "$(desc "$m")")
}

helm_count() { yq -r '.helm // [] | length' "$(desc "$1")"; }
hget() { yq -r ".helm[$2].$3 // \"\"" "$(desc "$1")"; }

# Valide le descripteur ici : un die dans une substitution de processus n'arrêterait pas le script.
check() {
  local m="$1" mode i n f
  known "$m" || die "brique inconnue ou sans deploy.yaml : $m (connues : $(modules | cut -d' ' -f1 | xargs))"
  mode="$(mode_of "$m")"
  case "$mode" in auto|manual|local) ;; *) die "$m : mode '$mode' invalide (auto|manual|local)";; esac
  manifest_args "$m" pre > /dev/null
  manifest_args "$m" manifests > /dev/null
  f="$(kdir "$m")"
  [ -z "$f" ] || [ -f "$f/kustomization.yaml" ] || die "$m : pas de kustomization.yaml dans $f"
  while read -r f; do
    [ -z "$f" ] || [ -d "$f" ] || die "$m : contexte d'image introuvable : $f"
  done < <(yq -r '.images // [] | .[].context' "$(desc "$m")")
  n="$(helm_count "$m")"
  for ((i = 0; i < n; i++)); do
    for f in release namespace chart version; do
      [ -n "$(hget "$m" "$i" "$f")" ] || die "$m : helm[$i].$f manquant"
    done
    case "$(hget "$m" "$i" chart)" in
      oci://*) ;;
      */*) [ -n "$(hget "$m" "$i" repo)" ] || die "$m : helm[$i].repo manquant" ;;
      *) die "$m : helm[$i].chart doit être <repo>/<chart> ou oci://…" ;;
    esac
    case "$(hget "$m" "$i" mode)" in ""|auto|manual|local) ;; *) die "$m : helm[$i].mode invalide";; esac
    while IFS= read -r f; do
      [ -z "$f" ] || [ -f "kube/$m/$f" ] || die "$m : values introuvable kube/$m/$f"
    done < <(yq -r ".helm[$i].values // [] | .[]" "$(desc "$m")")
  done
}

modules() {
  local m
  for m in "${ORDER[@]}"; do
    [ -f "$(desc "$m")" ] && echo "$m $(mode_of "$m")"
  done
  return 0
}

# Briques touchées entre <base> et <head> : 2e composant du chemin sous kube/, *.md exclus.
# Les briques `manual` touchées sont signalées sur stderr (à lancer par workflow_dispatch), pas listées.
changed() {
  local base="$1" head="$2" touched m p hit
  git cat-file -e "$head^{commit}" 2>/dev/null || die "commit inconnu : $head"
  if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
    # Push sans parent connu (branche neuve, historique réécrit) : on compare au parent de head.
    echo "deploy.sh: base $base inconnue, comparaison à $head~1" >&2
    base="$head~1"
  fi
  touched="$(git diff --name-only "$base" "$head" -- kube/ | grep -v '\.md$' || true)"
  for m in "${ORDER[@]}"; do
    [ -f "$(desc "$m")" ] || continue
    hit=0
    while IFS= read -r p; do
      [ -n "$p" ] && grep -q "^${p}" <<<"$touched" && hit=1
    done < <(echo "kube/$m/"; yq -r '.paths // [] | .[]' "$(desc "$m")")
    [ "$hit" -eq 1 ] || continue
    if [ "$(mode_of "$m")" = auto ]; then
      echo "$m"
    else
      echo "deploy.sh: $m modifiée mais non déployée au merge, $(how "$(mode_of "$m")" "$m")" >&2
    fi
  done
}

render_list() {
  local m="$1" key="$2" f i
  local -a args
  mapfile -t args < <(manifest_args "$m" "$key")
  for ((i = 1; i < ${#args[@]}; i += 2)); do
    f="${args[$i]}"
    if [ -d "$f" ]; then set -- "$f"/*.yaml; else set -- "$f"; fi
    for f in "$@"; do
      yq -e 'true' "$f" > /dev/null || die "$m : YAML invalide : $f"
      if yq -r '.kind // ""' "$f" | grep -qx Secret; then die "$m : Secret dans $f (interdit, cf. CLAUDE.md)"; fi
      echo "---"; echo "# Source: $f"; cat "$f"
    done
  done
}

# Dossier kustomize de la brique (vide si aucune), surchargeable par KUSTOMIZE_DIR (une sous-kustomization).
kdir() {
  local k
  k="$(yq -r '.kustomize // ""' "$(desc "$1")")"
  [ -n "$k" ] || return 0
  if [ -n "${KUSTOMIZE_DIR:-}" ]; then
    case "${KUSTOMIZE_DIR%/}/" in kube/*) echo "${KUSTOMIZE_DIR%/}" ;; *) die "KUSTOMIZE_DIR hors de kube/ : $KUSTOMIZE_DIR" ;; esac
  else
    realpath -m --relative-to=. "kube/$1/$k"
  fi
}

# Tag d'une image = sha- + 12 caractères du DERNIER commit qui a touché son contexte : il ne change que si
# l'image change (un merge qui ne touche pas le contexte ne redémarre rien). -dirty si le contexte a des
# modifications non commitées (refusé par diff/apply). Historique git complet requis (CI : fetch-depth: 0).
tag_of() {
  local ctx="$1" sha
  [ "$(git rev-parse --is-shallow-repository)" = false ] \
    || die "clone superficiel : historique complet requis (git fetch --unshallow)"
  sha="$(git log -1 --format=%H -- "$ctx")"
  [ -n "$sha" ] || die "aucun commit ne touche $ctx"
  if [ -n "$(git status --porcelain -- "$ctx")" ]; then echo "sha-${sha:0:12}-dirty"; else echo "sha-${sha:0:12}"; fi
}

images() {
  local m app ctx tag
  for m in "${ORDER[@]}"; do
    [ -f "$(desc "$m")" ] || continue
    [ -z "${1:-}" ] || [ "$1" = "$m" ] || continue
    while read -r app ctx; do
      [ -n "$app" ] || continue
      tag="$(tag_of "$ctx")" || exit 1
      echo "$m $app $REGISTRY/talos-$app $ctx $tag"
    done < <(yq -r '.images // [] | .[] | .app + " " + .context' "$(desc "$m")")
  done
}

# kubectl kustomize/diff/apply -k via un overlay temporaire qui injecte les tags des images maison.
# <action> : render | diff | apply. diff : 0 = aligné, 1 = différences.
kustomize_() {
  local m="$1" action="$2" dir ov app ctx tag rc=0
  dir="$(kdir "$m")"; [ -n "$dir" ] || return 0
  ov="$(mktemp -d kube/.render-XXXXXX)"   # sous kube/, hors de la cible (cycle kustomize sinon)
  RENDER_DIR="$ov"; trap 'rm -rf "$RENDER_DIR"' EXIT
  {
    echo "apiVersion: kustomize.config.k8s.io/v1beta1"
    echo "kind: Kustomization"
    echo "resources:"
    echo "  - ../${dir#kube/}"
    echo "images:"
    while read -r app ctx; do
      [ -n "$app" ] || continue
      tag="$(tag_of "$ctx")"
      [ "$action" = render ] || [[ "$tag" != *-dirty ]] || die "$m : $app, contexte non commité ($tag), commiter avant de déployer"
      echo "  - name: $REGISTRY/talos-$app"
      echo "    newTag: $tag"
    done < <(yq -r '.images // [] | .[] | .app + " " + .context' "$(desc "$m")")
  } > "$ov/kustomization.yaml"
  case "$action" in
    render)
      kubectl kustomize "$ov" > "$ov/out.yaml"
      # Images maison : jamais latest, jamais sans tag, toujours le tag injecté
      if grep -nE "image: ${REGISTRY//./\.}/[^:]+(:latest|:set-by-deploy-sh)?\s*\$" "$ov/out.yaml"; then
        die "$m : image maison en latest / sans tag / tag non injecté"
      fi
      if yq -r 'select(.kind == "Secret") | .metadata.name' "$ov/out.yaml" | grep -q .; then
        die "$m : Secret dans la kustomization (interdit, cf. CLAUDE.md)"
      fi
      cat "$ov/out.yaml" ;;
    diff)  kubectl diff -k "$ov" || rc=$?; [ "$rc" -le 1 ] || die "$m : kubectl diff -k en erreur ($rc)" ;;
    apply)
      kubectl diff -k "$ov" > /dev/null || rc=$?
      [ "$rc" -le 1 ] || die "$m : kubectl diff -k en erreur ($rc)"
      if [ "$rc" -eq 0 ]; then echo "$m : kustomization ${dir} déjà alignée"
      else kubectl apply -k "$ov" || die "$m : kubectl apply -k en échec"; fi ;;
  esac
  rm -rf "$ov"; trap - EXIT
  [ "$action" != diff ] || return "$rc"
}

render() {
  local m="$1" i n
  render_list "$m" pre
  kustomize_ "$m" render
  render_list "$m" manifests
  n="$(helm_count "$m")"
  for ((i = 0; i < n; i++)); do
    echo "# helm: $(hget "$m" "$i" release) $(hget "$m" "$i" chart) --version $(hget "$m" "$i" version)" \
      "-n $(hget "$m" "$i" namespace) ($(hget "$m" "$i" mode | sed 's/^$/'"$(mode_of "$m")"'/'))"
  done
}

# kubectl diff d'une liste : 0 = aligné, 1 = différences, >1 = erreur.
kdiff() {
  local m="$1" key="$2" rc=0
  local -a args
  mapfile -t args < <(manifest_args "$m" "$key")
  [ ${#args[@]} -gt 0 ] || return 0
  kubectl diff "${args[@]}" || rc=$?
  [ "$rc" -le 1 ] || die "$m : kubectl diff ($key) en erreur ($rc)"
  return "$rc"
}

# Applique une liste si son diff n'est pas vide ; retourne 10 si quelque chose a été appliqué.
# (Appelée dans un `||` : set -e n'y joue plus, d'où les `|| die` explicites.)
kapply() {
  local m="$1" key="$2" rc=0
  local -a args
  mapfile -t args < <(manifest_args "$m" "$key")
  [ ${#args[@]} -gt 0 ] || return 0
  kdiff "$m" "$key" > /dev/null || rc=$?
  if [ "$rc" -eq 0 ]; then echo "$m : $key déjà alignés"; return 0; fi
  kubectl apply "${args[@]}" || die "$m : kubectl apply ($key) en échec"
  return 10
}

# Arguments communs helm (chart, ns, version, values) du chart <i>, un par ligne.
helm_args() {
  local m="$1" i="$2" v
  printf '%s\n' "$(hget "$m" "$i" release)" "$(hget "$m" "$i" chart)" \
    -n "$(hget "$m" "$i" namespace)" --version "$(hget "$m" "$i" version)"
  while IFS= read -r v; do
    [ -n "$v" ] && printf -- '-f\nkube/%s/%s\n' "$m" "$v"
  done < <(yq -r ".helm[$i].values // [] | .[]" "$(desc "$m")")
}

helm_repo() {
  local m="$1" i="$2" chart repo name url
  chart="$(hget "$m" "$i" chart)"
  case "$chart" in oci://*) return 0 ;; esac
  name="${chart%%/*}"; repo="$(hget "$m" "$i" repo)"
  url="$(helm repo list -o json 2>/dev/null | jq -r --arg n "$name" '.[] | select(.name == $n) | .url' || true)"
  if [ -z "$url" ]; then
    helm repo add "$name" "$repo" > /dev/null
  elif [ "${url%/}" != "${repo%/}" ]; then
    die "$m : repo helm '$name' = $url, deploy.yaml dit $repo"
  fi
  helm repo update "$name" > /dev/null
}

# Refuse un downgrade : version installée > version du code.
helm_guard() {
  local m="$1" i="$2" rel ns want have
  rel="$(hget "$m" "$i" release)"; ns="$(hget "$m" "$i" namespace)"; want="$(hget "$m" "$i" version)"
  have="$(helm list -n "$ns" -f "^${rel}\$" -o json | jq -r '.[0].chart // ""' | sed -E 's/^.*-(v?[0-9][^-]*(-[^-]+)?)$/\1/')"
  [ -n "$have" ] || { echo "$m : $rel absent, installation en $want"; return 0; }
  if [ "${have#v}" != "${want#v}" ] && [ "$(printf '%s\n%s\n' "${have#v}" "${want#v}" | sort -V | tail -1)" = "${have#v}" ]; then
    die "$m : $rel installé en $have, plus récent que $want du code (downgrade refusé)"
  fi
}

# helm diff du chart <i> : 0 = aligné, 2 = différences (--detailed-exitcode), sinon erreur.
hdiff() {
  local m="$1" i="$2" rc=0
  local -a args
  mapfile -t args < <(helm_args "$m" "$i")
  helm diff upgrade "${args[@]}" --allow-unreleased --detailed-exitcode --no-color || rc=$?
  case "$rc" in 0|2) return "$rc" ;; *) die "$m : helm diff $(hget "$m" "$i" release) en erreur ($rc)" ;; esac
}

helm_parts() {
  local m="$1" action="$2" i n mode rel rc
  local -a args
  [ "${NO_HELM:-0}" != 1 ] || return 0   # une seule app d'une brique kustomize (wrappers) : pas ses charts
  n="$(helm_count "$m")"
  for ((i = 0; i < n; i++)); do
    rel="$(hget "$m" "$i" release)"
    mode="$(hget "$m" "$i" mode)"; mode="${mode:-$(mode_of "$m")}"
    if ! selected "$mode"; then
      echo "::warning::$m : chart $rel non traité, $(how "$mode" "$m")"
      continue
    fi
    helm_repo "$m" "$i"
    helm_guard "$m" "$i"
    if [ "$action" = diff ]; then
      echo "# helm diff $rel"; hdiff "$m" "$i" || true
      continue
    fi
    rc=0; hdiff "$m" "$i" > /dev/null || rc=$?
    if [ "$rc" -eq 0 ]; then echo "$m : chart $rel déjà aligné"; continue; fi
    mapfile -t args < <(helm_args "$m" "$i")
    echo "$m : helm upgrade --install ${args[*]}"
    helm upgrade --install "${args[@]}" --rollback-on-failure --wait --timeout "$HELM_TIMEOUT"
  done
}

diff_() {
  local m="$1"
  selected "$(mode_of "$m")" || { echo "$m : non traité, $(how "$(mode_of "$m")" "$m")"; return 0; }
  kdiff "$m" pre || true
  # helm_parts sait sauter un chart manual d'une brique auto ; une brique manual l'est entière.
  helm_parts "$m" diff
  kustomize_ "$m" diff || true
  kdiff "$m" manifests || true
}

apply() {
  local m="$1" rc=0 r ns kind name
  if ! selected "$(mode_of "$m")"; then
    # En CI, une brique demandée mais jamais déployable ici doit faire échouer le run (pas un faux vert).
    [ "$(mode_of "$m")" = local ] && [ "${GITHUB_ACTIONS:-}" = true ] && die "$m : $(how local "$m")"
    echo "$m : non traité, $(how "$(mode_of "$m")" "$m")"; return 0
  fi
  kapply "$m" pre || [ $? -eq 10 ]
  helm_parts "$m" apply
  kustomize_ "$m" apply
  kapply "$m" manifests || rc=$?
  [ "$rc" -eq 10 ] || return 0
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    IFS=/ read -r ns kind name <<<"$r"
    echo "$m : rollout restart $kind/$name -n $ns (manifests modifiés)"
    kubectl -n "$ns" rollout restart "$kind/$name"
    kubectl -n "$ns" rollout status "$kind/$name" --timeout=5m
  done < <(yq -r '.restart // [] | .[]' "$(desc "$m")")
}

cmd="${1:-}"; shift || true
case "$cmd" in
  modules) modules ;;
  images)  images "${1:-}" ;;
  tag)     [ $# -eq 2 ] || die "usage : deploy.sh tag <brique> <app>"
           known "$1" || die "brique inconnue : $1"
           ctx="$(yq -r '.images // [] | .[] | .app + " " + .context' "$(desc "$1")" | awk -v a="$2" '$1 == a {print $2}')"
           [ -n "$ctx" ] || die "$1 : pas d'image maison '$2'"; tag_of "$ctx" ;;
  changed) [ $# -eq 2 ] || die "usage : deploy.sh changed <base> <head>"; changed "$1" "$2" ;;
  render)  [ $# -eq 1 ] || die "usage : deploy.sh render <brique>"; check "$1"; render "$1" ;;
  diff)    [ $# -eq 1 ] || die "usage : deploy.sh diff <brique>"; check "$1"; diff_ "$1" ;;
  apply)   [ $# -eq 1 ] || die "usage : deploy.sh apply <brique>"; check "$1"; apply "$1" ;;
  *) sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
