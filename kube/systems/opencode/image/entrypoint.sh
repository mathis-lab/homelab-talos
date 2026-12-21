#!/bin/sh
# Démarre l'UI web d'opencode sur :4096, dans ~/workspace (sur le PVC).
# Les repos se clonent dans ~/workspace/<repo> ; l'UI ouvre un projet par dossier.
set -eu
mkdir -p "$HOME/workspace"
cd "$HOME/workspace"
# OPENCODE_SERVER_PASSWORD (Secret opencode-auth) active le basic auth (user `opencode`).
# Sans lui, opencode démarre quand même : on refuse, l'UI exécute du code.
[ -n "${OPENCODE_SERVER_PASSWORD:-}" ] || { echo "OPENCODE_SERVER_PASSWORD absent (Secret opencode-auth)" >&2; exit 1; }
exec opencode web --hostname 0.0.0.0 --port 4096 "$@"
