# Image d'opencode — image OFFICIELLE (alpine + binaire opencode + ripgrep) + outils de dev.
#
# Buildée et publiée par GitHub Actions (.github/workflows/systems-deploy.yml) sur
# ghcr.io/mathis-lab/talos-opencode:sha-<commit> au merge d'une modif de ce dossier.
#
# Pourquoi pas l'image officielle telle quelle : elle tourne en root et n'a ni git, ni bash,
# ni node/python. L'agent ne pourrait ni cloner un repo ni lancer des tests.
#
# Version EXACTE épinglée (tag + digest de l'index multi-arch). Bump = modifier cette ligne
# (le workflow rebuild au merge). Releases : https://github.com/anomalyco/opencode/releases
FROM ghcr.io/anomalyco/opencode:1.19.6@sha256:de0dcdfb45b47080f9c01770cdd1c7af514cc2fb3dcd6cc3253b792fadb92dfa

# Tout va dans /usr (apk), JAMAIS dans /home/opencode : c'est le point de montage du PVC,
# ce que l'image y écrirait serait masqué. Un `apk add` à chaud est impossible (non-root) :
# un outil dont l'agent a besoin durablement s'ajoute ICI.
RUN apk add --no-cache \
        bash ca-certificates curl git git-lfs openssh-client jq less tzdata \
        nodejs npm python3 py3-pip make g++ \
    && addgroup -g 10001 opencode \
    && adduser -D -u 10001 -G opencode -h /home/opencode -s /bin/bash opencode

COPY --chmod=0755 entrypoint.sh /usr/local/bin/opencode-entrypoint

ENV HOME=/home/opencode \
    SHELL=/bin/bash
USER 10001:10001
WORKDIR /home/opencode
ENTRYPOINT ["/usr/local/bin/opencode-entrypoint"]
