#!/bin/sh
# Clone le repo talos (lecture seule, clé de déploiement) dans /repo, puis attend : le pod ne sert qu'à `exec`.
# Se placer sur une branche à présenter / déployer : /usr/local/bin/entrypoint.sh n'est PAS à relancer,
#   git -C /repo fetch --quiet origin && git -C /repo checkout --quiet --detach origin/<branche>
set -u
REPO_URL="${REPO_URL:-git@github.com:mathis-lab/homelab-talos.git}"
if [ -r /etc/ops-toolbox/git/id_ed25519 ]; then
  # ssh refuse une clé lisible par le groupe (montage du Secret) : copie privée en 0600 dans le HOME.
  mkdir -p "$HOME/.ssh" && install -m 0600 /etc/ops-toolbox/git/id_ed25519 "$HOME/.ssh/id_ed25519"
  if [ -d /repo/.git ]; then
    git -C /repo fetch --quiet origin && git -C /repo checkout --quiet --detach origin/main
  else
    git clone --quiet "$REPO_URL" /repo
  fi || echo "ops-toolbox: clone du repo impossible (clé, réseau ?), on continue sans" >&2
else
  echo "ops-toolbox: pas de clé de déploiement montée, /repo reste vide" >&2
fi
echo "ops-toolbox prêt : kubectl $(kubectl version --client -o json | jq -r .clientVersion.gitVersion), $(talosctl version --client --short 2>/dev/null | tail -1), helm $(helm version --short), hubble $(hubble version 2>/dev/null)"
exec sleep infinity
