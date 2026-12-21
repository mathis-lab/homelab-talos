#!/usr/bin/env bash
# Raccourci vers kube/deploy/deploy.sh pour la brique `systems` (descripteur kube/systems/deploy.yaml). La CI est
# .github/workflows/kube-deploy.yml ; ce script garde l'usage historique, à la main depuis la racine du repo :
#
#   kube/systems/deploy.sh images            # "app image contexte tag" de chaque image maison
#   kube/systems/deploy.sh tag <app>         # tag de l'image de l'app (ex. sha-1a2b3c4d5e6f)
#   kube/systems/deploy.sh render [app]      # manifests rendus (kustomize + tags), sur stdout
#   kube/systems/deploy.sh diff   [app]      # kubectl diff (+ helm diff sans [app]) — lecture seule
#   kube/systems/deploy.sh apply  [app]      # apply (client-side, sans --prune ; charts sans [app])
#
# Sans [app] : toute la brique (comme la CI). Avec [app] (devbox…) : seulement sa kustomization
# (KUSTOMIZE_DIR), les charts helm de la brique ne sont alors pas traités.
set -euo pipefail
cd "$(dirname "$0")/../.."
D=kube/deploy/deploy.sh
cmd="${1:-}"; shift || true
case "$cmd" in
  images) "$D" images systems | cut -d' ' -f2- ;;
  tag)    [ $# -eq 1 ] || { echo "usage : $0 tag <app>" >&2; exit 1; }; "$D" tag systems "$1" ;;
  render|diff|apply)
    if [ -n "${1:-}" ]; then
      [ -f "kube/systems/$1/kustomization.yaml" ] || { echo "$0 : app inconnue : $1" >&2; exit 1; }
      KUSTOMIZE_DIR="kube/systems/$1" NO_HELM=1 "$D" "$cmd" systems
    else
      "$D" "$cmd" systems
    fi ;;
  *) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
