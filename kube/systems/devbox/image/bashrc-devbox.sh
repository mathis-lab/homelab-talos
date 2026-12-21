# Environnement des sessions de la devbox (sourcé par les shells de login ET, via
# ~/.bashrc, par les shells interactifs — cf. entrypoint ; zsh : via /etc/zsh/zshenv).
# Syntaxe POSIX : lu par bash ET zsh.
#
# Variables injectées par le pod (ConfigMap devbox-env + Secret devbox-secrets),
# re-exportées par l'entrypoint dans ~/.devbox-env : sshd ne transmet pas son env
# aux sessions.
[ -f "$HOME/.devbox-env" ] && . "$HOME/.devbox-env"
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac
alias fd=fdfind
alias bat=batcat
# corepack télécharge yarn/pnpm à la première utilisation : sans ça il POSE UNE QUESTION,
# qui bloque les shells non interactifs (Claude Code, scripts).
export COREPACK_ENABLE_DOWNLOAD_PROMPT=0

# Node 24 (/usr/local) par défaut ; 20 et 22 dans /opt/node/<majeur> (Dockerfile).
#   nodeuse 20    → Node 20 devant le PATH du shell courant (projets Node 20)
#   nodeuse 24    → retour au défaut
nodeuse() {
    PATH=$(printf '%s' "$PATH" | tr ':' '\n' | grep -v '^/opt/node/' | paste -sd: -)
    case "${1:-}" in
        24 | default | '') ;;
        *)
            if [ ! -x "/opt/node/$1/bin/node" ]; then
                echo "nodeuse : Node $1 absent (dispo : 24 $(ls /opt/node 2>/dev/null | tr '\n' ' '))" >&2
                export PATH
                return 1
            fi
            PATH="/opt/node/$1/bin:$PATH"
            ;;
    esac
    export PATH
    hash -r 2>/dev/null || true
    node --version
}

# Filet de sécurité : relance Claude Remote Control (tmux `rc`) s'il n'est plus là
# (session tmux tuée à la main…). Shells interactifs seulement ; no-op s'il tourne.
case $- in *i*) command -v devbox-rc >/dev/null && devbox-rc start || true ;; esac
