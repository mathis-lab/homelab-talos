#!/usr/bin/env bash
# Build + push de l'image devbox sur ghcr.io (package PRIVÉ).
#
#   yarn devbox:build                # build + push :sha-<commit> (+ :latest, jamais déployé)
#   yarn devbox:build --no-push      # build local seulement
#
# Normalement inutile : la CI (kube-deploy.yml) construit l'image au merge. Le tag est
# celui de kube/systems/deploy.sh (dernier commit touchant image/), donc le même que la CI.
#
# Auth ghcr (HORS git) : variables d'environnement, ou fichier local `.devbox-build.env`
# (gitignore) contenant :
#   GHCR_USER=<ton user GitHub>
#   GHCR_TOKEN=<PAT classic, scope write:packages (+ read:packages)>
# Si rien n'est défini, on réutilise le `docker login ghcr.io` existant.
#
# Après un push : kube/systems/deploy.sh apply devbox
set -euo pipefail

cd "$(dirname "$0")/.."
[ -f .devbox-build.env ] && set -a && . ./.devbox-build.env && set +a

IMAGE="${DEVBOX_IMAGE:-ghcr.io/mathis-lab/talos-devbox}"
CONTEXT="kube/systems/devbox/image"
PUSH=1
[ "${1:-}" = "--no-push" ] && PUSH=0

TAG="$(kube/systems/deploy.sh tag devbox)"   # sha-<12>, suffixe -dirty si non commité
[ "$PUSH" = 0 ] || [[ "$TAG" != *-dirty ]] || { echo "contexte non commité : commiter avant de pousser" >&2; exit 1; }
TAGS=(-t "$IMAGE:$TAG" -t "$IMAGE:latest")   # latest : affichage ghcr seulement

if [ "$PUSH" = 1 ] && [ -n "${GHCR_TOKEN:-}" ]; then
  : "${GHCR_USER:?GHCR_USER requis avec GHCR_TOKEN}"
  printf '%s' "$GHCR_TOKEN" | docker login ghcr.io -u "$GHCR_USER" --password-stdin
fi

echo ">> build $IMAGE:$TAG — linux/amd64"
if [ "$PUSH" = 1 ]; then
  docker buildx build --platform linux/amd64 "${TAGS[@]}" --push "$CONTEXT"
  echo ">> poussé. Déployer : kube/systems/deploy.sh apply devbox"
else
  docker buildx build --platform linux/amd64 "${TAGS[@]}" --load "$CONTEXT"
fi
