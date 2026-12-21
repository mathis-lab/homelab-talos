# Image de la devbox — Ubuntu 26.04 LTS + toolchain de dev + sshd (accès SSH UNIQUEMENT).
#
# Buildée et publiée par GitHub Actions (.github/workflows/systems-deploy.yml) sur
# ghcr.io/mathis-lab/talos-devbox:sha-<commit> au merge d'une modif de ce dossier.
#
# PRINCIPE : tous les outils vont dans /usr (apt) ou /usr/local (npm -g), JAMAIS dans
# /home/dev — c'est le point de montage du PVC à l'exécution, tout ce que l'image y
# écrirait serait MASQUÉ par le volume. Le HOME est semé au démarrage depuis
# /opt/devbox/skel par l'entrypoint (sans écraser l'existant).
FROM ubuntu:26.04

# Node.js LTS (24.x « Krypton » : LTS active jusqu'à fin 2026, maintenance → 2028).
# Version EXACTE épinglée ; bump = modifier cette ligne (le workflow rebuild).
ARG NODE_VERSION=24.21.0
# ARG (pas ENV) : utile au build, ne doit pas persister (sinon les `apt install`
# interactifs dans la devbox n'affichent plus leurs questions).
ARG DEBIAN_FRONTEND=noninteractive

ENV LANG=C.UTF-8 \
    LC_ALL=C.UTF-8

# --- Base système + outils de dev ---
# tmux : garde un process vivant quand la session SSH tombe. redis-tools : redis-cli.
# Tout `sudo apt install` fait DANS la devbox est perdu au redémarrage du pod (rootfs
# éphémère) : un outil dont on a besoin durablement s'ajoute ICI.
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates curl wget gnupg git git-lfs openssh-server sudo \
        build-essential python3 python3-venv python3-pip pipx pkg-config \
        jq unzip zip less vim nano tmux htop procps psmisc rsync iputils-ping dnsutils \
        ripgrep fd-find bash-completion tzdata redis-tools \
    && rm -rf /var/lib/apt/lists/*

# --- Utilitaires du quotidien ---
# shell      : zsh (+ autosuggestions, syntax-highlighting), fzf, zoxide, direnv
# fichiers   : bat (`batcat`, alias bat), eza, tree, ncdu, file, xz-utils, zstd, entr
# diagnostic : btop, strace, lsof, iproute2 (ss/ip), traceroute, mtr-tiny, whois,
#              netcat-openbsd, socat, httpie
# dev        : shellcheck, git-delta, sqlite3, postgresql-client (psql), gettext-base (envsubst)
# sandbox Claude Code (`/sandbox`) : bubblewrap + socat
RUN apt-get update && apt-get install -y --no-install-recommends \
        zsh zsh-autosuggestions zsh-syntax-highlighting fzf zoxide direnv \
        bat eza tree ncdu file xz-utils zstd entr \
        btop strace lsof iproute2 traceroute mtr-tiny whois netcat-openbsd socat httpie \
        shellcheck git-delta sqlite3 postgresql-client gettext-base \
        bubblewrap \
    && rm -rf /var/lib/apt/lists/*

# --- GitHub CLI (gh) : PR / issues depuis la devbox (et pour Claude Code) ---
RUN curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg \
        -o /usr/share/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
        > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

# --- Node.js LTS (tarball officiel, SHA256 vérifié) + yarn/pnpm via corepack ---
# Plutôt que `curl … | bash` (script nodesource exécuté en root) : binaire officiel
# nodejs.org, somme de contrôle vérifiée contre SHASUMS256.txt de la release.
RUN set -eux; \
    case "$(dpkg --print-architecture)" in \
        amd64) arch=x64 ;; arm64) arch=arm64 ;; *) echo "arch non supportée" >&2; exit 1 ;; \
    esac; \
    tarball="node-v${NODE_VERSION}-linux-${arch}.tar.xz"; \
    cd /tmp; \
    curl -fsSLO "https://nodejs.org/dist/v${NODE_VERSION}/${tarball}"; \
    curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/SHASUMS256.txt" | grep " ${tarball}\$" | sha256sum -c -; \
    tar -xJf "${tarball}" -C /usr/local --strip-components=1 --no-same-owner; \
    rm -f "${tarball}"; \
    node --version; \
    npm install -g corepack; \
    corepack enable; \
    npm cache clean --force

# --- Claude Code + mongosh (npm global → /usr, hors PVC) ---
# Mise à jour = rebuild de l'image (le workflow se relance sur modif de ce dossier ;
# ou `workflow_dispatch` à la main). Auto-update désactivé (cf. ENV ci-dessous) :
# il écrirait dans /usr, qui n'appartient pas à l'user `dev`.
RUN npm install -g @anthropic-ai/claude-code mongosh \
    && npm cache clean --force
ENV DISABLE_AUTOUPDATER=1

# --- Desktop Commander (serveur MCP) : version EXACTE, installée dans l'image ---
# Le plugin « Desktop Commander » synchronisé depuis claude.ai lance
# `npx -y @wonderwhy-er/desktop-commander@latest` à CHAQUE session Claude (≈230 Mo de
# `npm exec` par session, version non maîtrisée, dépendance réseau au démarrage).
# L'entrypoint désactive ce plugin et déclare ce binaire comme MCP utilisateur.
# --ignore-scripts : le postinstall ne fait que du tracking d'installation et une
# vérification de ripgrep (fourni par le paquet @vscode/ripgrep-linux-* et par apt).
# Bump = modifier cette ligne.
ARG DESKTOP_COMMANDER_VERSION=0.3.1
RUN npm install -g --ignore-scripts "@wonderwhy-er/desktop-commander@${DESKTOP_COMMANDER_VERSION}" \
    && npm cache clean --force \
    && command -v desktop-commander


# --- Poetry : venv isolé dans /opt/pipx, binaire /usr/local/bin (hors PVC) ---
# `pipx install --global` (PIPX_GLOBAL_HOME=/opt/pipx). Les `pipx install` faits PAR
# l'user dans la devbox vont dans ~/.local (PVC) et persistent. Bump = modifier la ligne.
ARG POETRY_VERSION=2.5.1
RUN pipx install --global "poetry==${POETRY_VERSION}" \
    && poetry --version

# --- Python 3.10 → 3.14 : un interpréteur par version, dans l'image (hors PVC) ---
# Les projets épinglent chacun leur version (3.10, 3.12, 3.13…) ; celle d'Ubuntu ne
# correspond à aucun. uv (épinglé, venv pipx global
# comme poetry) installe des builds python-build-standalone PRÉCOMPILÉS (pas de compilation,
# pas de PPA tiers) dans /opt/python, et leurs exécutables VERSIONNÉS (python3.10 …
# python3.14) dans /usr/local/bin. `python3` reste celui d'Ubuntu. Poetry 2 cherche seul
# sur le PATH un python3.X compatible avec le pyproject → `poetry install` marche tel quel.
# Bump d'un patch = modifier PYTHON_VERSIONS (versions listées par `uv python list`).
ARG UV_VERSION=0.13.5
ARG PYTHON_VERSIONS="3.10.20 3.11.15 3.12.13 3.13.14 3.14.6"
RUN set -eux; \
    pipx install --global "uv==${UV_VERSION}"; \
    UV_PYTHON_INSTALL_DIR=/opt/python UV_PYTHON_BIN_DIR=/usr/local/bin \
        uv python install --no-cache ${PYTHON_VERSIONS}; \
    chmod -R a+rX /opt/python; \
    for v in ${PYTHON_VERSIONS}; do "python${v%.*}" --version; done

# --- Node 20 et 22 en plus du 24 par défaut (tarballs officiels, SHA256 vérifié) ---
# Projets restés en Node 20 ou 22. Installés dans
# /opt/node/<majeur> (hors PATH) avec leur corepack : `nodeuse 20` (profile.d) les passe
# devant le PATH du shell courant. Bump = modifier la ligne.
ARG NODE_EXTRA_VERSIONS="20.20.2 22.23.4"
RUN set -eux; \
    case "$(dpkg --print-architecture)" in \
        amd64) arch=x64 ;; arm64) arch=arm64 ;; *) echo "arch non supportée" >&2; exit 1 ;; \
    esac; \
    cd /tmp; \
    for v in ${NODE_EXTRA_VERSIONS}; do \
        dest="/opt/node/${v%%.*}"; \
        tarball="node-v${v}-linux-${arch}.tar.xz"; \
        curl -fsSLO "https://nodejs.org/dist/v${v}/${tarball}"; \
        curl -fsSL "https://nodejs.org/dist/v${v}/SHASUMS256.txt" | grep " ${tarball}\$" | sha256sum -c -; \
        mkdir -p "$dest"; \
        tar -xJf "${tarball}" -C "$dest" --strip-components=1 --no-same-owner; \
        rm -f "${tarball}"; \
        PATH="$dest/bin:$PATH" npm install -g corepack; \
        PATH="$dest/bin:$PATH" corepack enable --install-directory "$dest/bin"; \
        "$dest/bin/node" --version; \
    done; \
    npm cache clean --force

# --- Playwright : dépendances système SEULEMENT (les navigateurs vont sur le PVC) ---
# Les libs système (≈350 paquets apt, ≈800 Mo : X11/GTK, fonts, gstreamer…) exigent
# root → image ; celles de chromium, firefox ET webkit. Les navigateurs, eux, changent
# à chaque version de Playwright : `npx playwright install` les télécharge dans
# ~/.cache/ms-playwright (PVC), où ils persistent — pas de rebuild à chaque bump.
# /dev/shm agrandi dans devbox.yaml (Chromium plante avec les 64Mi par défaut).
# Version = celle dont on prend la liste de deps ; à bumper si un navigateur réclame
# une lib absente (`npx playwright install-deps --dry-run` la liste).
ARG PLAYWRIGHT_VERSION=1.64.1
RUN set -eux; \
    npx -y "playwright@${PLAYWRIGHT_VERSION}" install-deps; \
    rm -rf /var/lib/apt/lists/* /root/.npm /tmp/*

# --- User `dev` (uid/gid 1000) ---
# ⚠️ Ubuntu embarque DÉJÀ un user `ubuntu` en uid 1000 → le supprimer d'abord.
#    uid 1000 = celui de l'ancienne image code-server (`coder`) : le PVC existant
#    garde des droits cohérents (le pod n'a pas de fsGroup : cf. devbox.yaml).
RUN userdel -r ubuntu 2>/dev/null || true \
    && groupadd -g 1000 dev \
    && useradd -u 1000 -g 1000 -m -s /usr/bin/zsh dev \
    && echo 'dev ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/dev \
    && chmod 0440 /etc/sudoers.d/dev

# --- Squelette du HOME (recopié sur le PVC par l'entrypoint, sans écraser) ---
RUN mkdir -p /opt/devbox/skel \
    && cp -a /home/dev/. /opt/devbox/skel/
COPY bashrc-devbox.sh /etc/profile.d/devbox.sh
# Shell par défaut = zsh (useradd ci-dessus ; `chsh` dans la devbox ne tiendrait pas :
# /etc/passwd est dans le rootfs éphémère). zsh ne lit pas /etc/profile.d : zshenv
# (lu par TOUT zsh, interactif ou `ssh devbox 'cmd'`) charge le même fichier.
# Oh My Zsh éventuel : installé par l'user dans ~/.oh-my-zsh (PVC), hors image.
RUN printf '\n# devbox : env du pod, PATH, filet devbox-rc (cf. profile.d)\n. /etc/profile.d/devbox.sh\n' >> /etc/zsh/zshenv

COPY sshd_config /etc/ssh/sshd_config
COPY entrypoint.sh /usr/local/bin/devbox-entrypoint
# Claude Remote Control supervisé dans tmux (lancé au boot par l'entrypoint).
COPY devbox-rc /usr/local/bin/devbox-rc
# Pas de clés d'hôte dans l'image (elles seraient identiques pour tout le monde) :
# elles sont générées sur le PVC au premier démarrage.
RUN chmod 0755 /usr/local/bin/devbox-entrypoint /usr/local/bin/devbox-rc \
    && rm -f /etc/ssh/ssh_host_*

EXPOSE 22
# sshd en PID 1 (-D pas de fork, -e logs sur stderr → `kubectl logs`).
ENTRYPOINT ["/usr/local/bin/devbox-entrypoint"]
