# Boîte à outils d'exploitation du cluster (cf. ../README.md) : les CLI que Claude lance via
# `pods_exec sh -c "…"` du connecteur mcp-kube. Buildée par .github/workflows/ops-toolbox-image.yml.
#
# Versions alignées sur kube/README.md (table des versions) : kubectl = version du cluster,
# talosctl = version de Talos. Changer une version ici = bumper aussi ./VERSION (tag d'image déployé).
FROM alpine:3.25

ARG KUBECTL_VERSION=v1.36.6
ARG TALOSCTL_VERSION=v1.14.5
ARG HELM_VERSION=v4.3.3
ARG HELM_DIFF_VERSION=v3.15.16
ARG HUBBLE_VERSION=v1.20.5

# Base : shell, git (repo cloné en lecture), filtres de sortie (jq, yq ; grep/awk/sort de busybox).
RUN apk add --no-cache bash ca-certificates coreutils curl diffutils git jq less openssh-client yq

WORKDIR /tmp/dl
# Chaque binaire est vérifié par la somme SHA-256 publiée par son projet.
RUN set -eux; \
    curl -fsSLO "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl"; \
    echo "$(curl -fsSL "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl.sha256")  kubectl" | sha256sum -c -; \
    install -m 0755 kubectl /usr/local/bin/kubectl; \
    \
    curl -fsSLO "https://github.com/siderolabs/talos/releases/download/${TALOSCTL_VERSION}/talosctl-linux-amd64"; \
    curl -fsSLO "https://github.com/siderolabs/talos/releases/download/${TALOSCTL_VERSION}/sha256sum.txt"; \
    grep ' talosctl-linux-amd64$' sha256sum.txt | sha256sum -c -; \
    install -m 0755 talosctl-linux-amd64 /usr/local/bin/talosctl; \
    \
    curl -fsSLO "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz"; \
    echo "$(curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz.sha256sum" | cut -d' ' -f1)  helm-${HELM_VERSION}-linux-amd64.tar.gz" | sha256sum -c -; \
    tar -xzf "helm-${HELM_VERSION}-linux-amd64.tar.gz"; \
    install -m 0755 linux-amd64/helm /usr/local/bin/helm; \
    \
    curl -fsSLO "https://github.com/cilium/hubble/releases/download/${HUBBLE_VERSION}/hubble-linux-amd64.tar.gz"; \
    curl -fsSLO "https://github.com/cilium/hubble/releases/download/${HUBBLE_VERSION}/hubble-linux-amd64.tar.gz.sha256sum"; \
    sha256sum -c hubble-linux-amd64.tar.gz.sha256sum; \
    tar -xzf hubble-linux-amd64.tar.gz; \
    install -m 0755 hubble /usr/local/bin/hubble; \
    \
    cd / && rm -rf /tmp/dl

# Plugin helm-diff dans un chemin fixe de l'image (le HOME du pod est un emptyDir).
# Helm 4 vérifie les plugins par défaut ; helm-diff ne publie pas toujours de .prov → --verify=false.
ENV HELM_PLUGINS=/opt/helm/plugins
RUN helm plugin install https://github.com/databus23/helm-diff --version "${HELM_DIFF_VERSION}" --verify=false \
    && helm diff version

# Repos Helm des briques (mêmes noms que les `helm repo add` des README), en config fixe de l'image.
# Les index se téléchargent à l'usage : `helm repo update` (cache dans le HOME). Ajouter un repo ici = l'ouvrir
# aussi dans ../networkpolicy.yaml (toFQDNs).
ENV HELM_REPOSITORY_CONFIG=/opt/helm/repositories.yaml
RUN set -eux; \
    helm repo add cilium https://helm.cilium.io/; \
    helm repo add cnpg https://cloudnative-pg.github.io/charts; \
    helm repo add community-charts https://community-charts.github.io/helm-charts; \
    helm repo add grafana https://grafana.github.io/helm-charts; \
    helm repo add grafana-community https://grafana-community.github.io/helm-charts; \
    helm repo add jetstack https://charts.jetstack.io; \
    helm repo add langfuse https://langfuse.github.io/langfuse-k8s; \
    helm repo add longhorn https://charts.longhorn.io; \
    helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server/; \
    helm repo add mongodb https://mongodb.github.io/helm-charts; \
    helm repo add nvdp https://nvidia.github.io/k8s-device-plugin; \
    helm repo add prometheus-community https://prometheus-community.github.io/helm-charts; \
    helm repo add tailscale https://pkgs.tailscale.com/helmcharts; \
    chmod -R a+rX /opt/helm

# Clé d'hôte publiée par GitHub :
# https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints
RUN mkdir -p /etc/ssh && printf '%s\n' \
    'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' \
    > /etc/ssh/ssh_known_hosts

COPY --chmod=0755 entrypoint.sh /usr/local/bin/entrypoint.sh

# /repo est un emptyDir appartenant à root (groupe fsGroup) : sans ça, git refuse le clone fait par l'uid 65532
# (« detected dubious ownership »). Config système, le HOME du pod étant un emptyDir.
RUN git config --system --add safe.directory /repo

RUN adduser -D -u 65532 -h /home/ops ops
USER 65532:65532
WORKDIR /repo
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
