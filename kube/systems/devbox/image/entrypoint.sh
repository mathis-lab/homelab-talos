#!/usr/bin/env bash
# Entrypoint de la devbox : prépare le HOME persistant, les clés d'hôte SSH et
# l'environnement des sessions, puis passe la main à sshd (PID 1).
set -euo pipefail

HOME_DIR=/home/dev
ENV_FILE="$HOME_DIR/.devbox-env"
HOST_KEY_DIR="$HOME_DIR/.ssh/host_keys"

log() { printf '[devbox] %s\n' "$*" >&2; }

# --- 1. Semer le HOME (non destructif) ---------------------------------------
# Le PVC est monté SUR /home/dev : les dotfiles de l'image y sont masqués. On recopie
# le squelette SANS écraser (--update=none) : un home existant (ex. migré de l'ancienne
# devbox code-server) garde ses fichiers.
cp -a --update=none /opt/devbox/skel/. "$HOME_DIR/"
# Hook d'environnement EN TÊTE de ~/.bashrc : le .bashrc d'Ubuntu sort tôt pour les
# shells non interactifs (`ssh devbox 'cmd'`, scp, agents) → un hook ajouté en fin de
# fichier ne serait jamais lu dans ce cas. Login shells : /etc/profile.d suffit.
touch "$HOME_DIR/.bashrc"
if ! grep -q '/etc/profile.d/devbox.sh' "$HOME_DIR/.bashrc"; then
    sed -i '1i # --- devbox : env du pod (MONGO_URI, REDIS_*…) ---\n. /etc/profile.d/devbox.sh' "$HOME_DIR/.bashrc"
fi
# sshd (StrictModes) refuse une session si le HOME n'appartient pas à l'user ou est
# écrivable par le groupe. Pas de fsGroup sur le pod (devbox.yaml) : c'est ici que le
# HOME (PVC neuf = root:root) est donné à `dev`. Non récursif : instantané.
chown dev:dev "$HOME_DIR" "$HOME_DIR/.bashrc"
chmod 755 "$HOME_DIR"
install -d -m 700 -o dev -g dev "$HOME_DIR/.ssh"
# ~/.ssh privé : ssh IGNORE une clé privée lisible par le groupe (« UNPROTECTED PRIVATE
# KEY FILE ») et refuse un ~/.ssh/config écrivable par le groupe. Filet de sécurité
# (ex. PVC passé en g+rw par un ancien fsGroup, clé copiée à la main) : fichiers de
# ~/.ssh hors host_keys (traitées plus bas) en 600, sans le bit setgid du dossier.
chmod 700 "$HOME_DIR/.ssh"
find "$HOME_DIR/.ssh" -maxdepth 1 -type f -exec chmod 600 {} +
# ~/.claude privé (login Claude) et ~/.claude/bridge-spawn en 700 : Remote Control refuse
# d'y écrire la config des sessions lancées par un projet claude.ai (outils pour répondre
# dans le fil, consignes) si ce dossier est accessible au groupe (« bridge spawn root has
# unexpected owner or mode ») → session lancée sans, muette, mise en pause après 1 h.
# Même origine que ~/.ssh : g+rw laissé par l'ancien fsGroup (lesson.md § 44).
install -d -o dev -g dev "$HOME_DIR/.claude" "$HOME_DIR/.claude/bridge-spawn"
chmod 700 "$HOME_DIR/.claude" "$HOME_DIR/.claude/bridge-spawn"

# --- 2. Clés d'hôte SSH, persistées sur le PVC -------------------------------
install -d -m 700 "$HOST_KEY_DIR"
for t in ed25519 rsa; do
    key="$HOST_KEY_DIR/ssh_host_${t}_key"
    if [ ! -f "$key" ]; then
        log "génération de la clé d'hôte $t"
        ssh-keygen -q -t "$t" -N '' -f "$key"
    fi
done
# Les clés de l'ancienne devbox appartenaient à `coder` (même uid) : sshd exige root.
chown -R root:root "$HOST_KEY_DIR"
chmod 700 "$HOST_KEY_DIR"
chmod 600 "$HOST_KEY_DIR"/ssh_host_*_key
chmod 644 "$HOST_KEY_DIR"/ssh_host_*_key.pub

# --- 3. Environnement des sessions SSH ---------------------------------------
# sshd NE transmet PAS son environnement aux sessions : sans ce fichier, MONGO_URI /
# REDIS_* / CLAUDE_CODE_OAUTH_TOKEN (injectés par le pod) seraient invisibles en SSH.
# Liste BLANCHE : pas de KUBERNETES_* / *_SERVICE_HOST dans un shell de dev.
# Postgres : une variable PRÉFIXÉE par instance (DEVBOX_PG_URL, LEGIDATA_DATABASE_URL), jamais de
# PG* libpq génériques (on ne saurait pas quelle base ils visent).
PATTERN='^(TZ|LANG|LC_ALL|MONGO_[A-Z0-9_]+|REDIS_[A-Z0-9_]+|OLLAMA_[A-Z0-9_]+|LEGIDATA_[A-Z0-9_]+|DEVBOX_PG_[A-Z0-9_]+|CLAUDE_[A-Z0-9_]+|ANTHROPIC_[A-Z0-9_]+|DISABLE_AUTOUPDATER|GITHUB_TOKEN|GH_TOKEN|NPM_TOKEN|GIT_AUTHOR_[A-Z]+|GIT_COMMITTER_[A-Z]+)$'
: > "$ENV_FILE"
for name in $(compgen -e | grep -E "$PATTERN" | sort); do
    # %q échappe la valeur → sûr avec des mots de passe contenant $ ' " ou espaces.
    printf 'export %s=%q\n' "$name" "${!name}" >> "$ENV_FILE"
done
chown dev:dev "$ENV_FILE"
chmod 600 "$ENV_FILE"
log "$(wc -l < "$ENV_FILE") variables exportées dans $ENV_FILE"

# --- 4. Claude Code : config utilisateur reproductible ------------------------
# Écrite à chaque boot (idempotent, jq) AVANT tout lancement de `claude` : sinon ces
# réglages ne vivraient que dans ~/.claude*.json sur le PVC, modifiés à la main.
#   - desktop-commander : MCP utilisateur → binaire épinglé de l'image (Dockerfile) ;
#   - plugin claude.ai « desktop-commander@synced » désactivé : il lancerait
#     `npx …@latest` à chaque session (le binaire ci-dessus le remplace) ;
#   - mode `auto` par défaut : pas de prompt de permission, un classifieur bloque les
#     actions risquées (README). Déjà le défaut de Claude Code ≥ 2.1.283 : écrit
#     explicitement pour ne pas dépendre d'un changement de défaut ;
#   - dossier de RC ($CLAUDE_RC_DIR) marqué de confiance : RC ne bloque plus au
#     premier boot sur « Trust …/workspace? ».
# Non bloquant : une erreur ici ne doit jamais empêcher sshd de démarrer.
as_dev() { runuser -u dev -- "$@"; }
jq_edit() {  # jq_edit <fichier> <filtre> : réécrit le JSON (créé à {} si absent)
    local f="$1" tmp
    [ -s "$f" ] || echo '{}' | as_dev tee "$f" >/dev/null
    tmp="$(as_dev mktemp "$f.XXXXXX")"
    if as_dev jq "$2" "$f" | as_dev tee "$tmp" >/dev/null; then
        as_dev mv "$tmp" "$f"
    else
        rm -f "$tmp"; return 1
    fi
}
if {
    as_dev mkdir -p "$HOME_DIR/.claude" &&
    jq_edit "$HOME_DIR/.claude.json" \
        '.mcpServers["desktop-commander"] = {"type":"stdio","command":"/usr/local/bin/desktop-commander","args":[],"env":{}}' &&
    jq_edit "$HOME_DIR/.claude.json" \
        ".projects[\"${CLAUDE_RC_DIR:-$HOME_DIR/workspace}\"].hasTrustDialogAccepted = true" &&
    jq_edit "$HOME_DIR/.claude/settings.json" \
        '.enabledPlugins["desktop-commander@synced"] = false
         | .permissions.defaultMode = "auto"'
}; then
    log "Claude Code : desktop-commander épinglé, plugin @latest désactivé, mode auto"
else
    log "ATTENTION : config Claude Code non appliquée (voir ci-dessus)"
fi

# --- 5. Claude Remote Control supervisé --------------------------------------
# Lancé ici (et non depuis un shell SSH) : il survit aux déconnexions et redémarre
# s'il s'arrête (boucle tmux de devbox-rc). Login shell → ~/.devbox-env chargé.
# Pas encore connecté (`claude auth login` jamais fait) : la boucle réessaie toutes
# les 10 s sans gêner le reste.
if runuser -l dev -c 'devbox-rc start'; then
    log "Claude Remote Control lancé (tmux a -t rc ; devbox-rc status)"
else
    log "ATTENTION : Claude Remote Control non lancé"
fi
# Arrêts de RC + ses WARN/ERROR recopiés dans les logs du pod (`kubectl logs`, Loki,
# préfixe `[rc]`) : une session muette se diagnostique sans exec. Reste en fond, enfant
# de sshd après l'exec ci-dessous.
runuser -l dev -c 'devbox-rc logs' >&2 &

# --- 6. Garde-fou : pas de clé publique = pas de connexion possible ----------
# On démarre quand même (diagnostic via `kubectl exec`), mais on le dit fort.
if [ ! -s /etc/devbox/authorized_keys ]; then
    log "ATTENTION : /etc/devbox/authorized_keys absent ou vide → aucune connexion SSH"
    log "            → créer le Secret devbox-ssh (cf. kube/systems/devbox/README.md)"
fi

# --- 7. sshd en PID 1 -------------------------------------------------------
mkdir -p /run/sshd
/usr/sbin/sshd -t
log "sshd prêt (port 22)"
exec /usr/sbin/sshd -D -e
