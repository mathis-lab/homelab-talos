#!/usr/bin/env sh
# Post-renderer Helm pour n8n. Helm pipe les manifests rendus sur stdin ; on les
# patche via Kustomize (priorityClassName: systems-important sur le Deployment n8n)
# et on ré-émet le tout sur stdout. cf. kustomization.yaml + ../README.md.
#
# Marche pour les DEUX versions de Helm :
#   - Helm 3 : exécutable direct  → --post-renderer ./kube/systems/n8n/postrender/kustomize.sh
#   - Helm 4 : enveloppé par plugin.yaml (Helm 4 a supprimé les post-renderers
#     exécutables) → `helm plugin install ./kube/systems/n8n/postrender` puis
#     --post-renderer n8n-postrender
set -eu
DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
cat > "$DIR/all.yaml"
trap 'rm -f "$DIR/all.yaml"' EXIT
kubectl kustomize "$DIR"
