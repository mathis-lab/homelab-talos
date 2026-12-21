#!/usr/bin/env bash
# Policy tailnet (kube/tailscale/acl-policy.jsonc) poussée depuis le PC admin par l'API Tailscale, sans CI.
#
#   kube/tailscale/acl.sh diff    # policy en ligne ↔ repo (lecture seule ; montre aussi les modifs console)
#   kube/tailscale/acl.sh test    # validation par l'API (syntaxe, tags, tests) sans rien appliquer
#   kube/tailscale/acl.sh apply   # diff + validation, puis pousse le fichier TEL QUEL
#
# Règle n°1 : `diff` se présente avant `apply`. L'apply utilise l'ETag lu au début du même run (If-Match) :
# si la policy a changé entre-temps (console), l'API répond 412 et rien n'est écrasé.
#
# Accès : client OAuth Tailscale, scope `policy_file` (écriture) SEUL, valeurs dans secrets.txt :
#   export TS_OAUTH_ID=… TS_OAUTH_SECRET=…        # (ou TS_API_KEY=tskey-api-… à défaut)
# Dépendances : bash, curl, jq, diff, python3 (HuJSON → JSON). Depuis la racine du repo.
# Comparaison SÉMANTIQUE (JSON normalisé, sans commentaires) : Tailscale réécrit le HuJSON à sa façon
# (tabulations, virgules finales), un diff texte ne serait jamais vide.
set -euo pipefail

cd "$(dirname "$0")/../.."
POLICY="kube/tailscale/acl-policy.jsonc"
API="https://api.tailscale.com/api/v2/tailnet/${TS_TAILNET:--}"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

die() { echo "acl.sh: $*" >&2; exit 1; }

token() {
  if [ -n "${TS_OAUTH_ID:-}" ] && [ -n "${TS_OAUTH_SECRET:-}" ]; then
    curl -fsS https://api.tailscale.com/api/v2/oauth/token \
      --data-urlencode "client_id=$TS_OAUTH_ID" --data-urlencode "client_secret=$TS_OAUTH_SECRET" \
      | jq -er .access_token
  elif [ -n "${TS_API_KEY:-}" ]; then
    echo "$TS_API_KEY"
  else
    die "définir TS_OAUTH_ID + TS_OAUTH_SECRET (client OAuth, scope policy_file) ou TS_API_KEY"
  fi
}

# Policy en ligne (HuJSON, commentaires compris) + son ETag.
fetch() {
  curl -fsS -H "Authorization: Bearer $TOKEN" -H "Accept: application/hujson" \
    -D "$TMP/headers" -o "$TMP/live.jsonc" "$API/acl"
  ETAG="$(grep -i '^etag:' "$TMP/headers" | cut -d' ' -f2- | tr -d '\r')"
  [ -n "$ETAG" ] || die "pas d'ETag dans la réponse"
}

# HuJSON (commentaires //, /* */, virgules finales) → JSON trié, pour comparer les règles et pas le formatage.
normalize() {
  python3 -I -c '
import json, re, sys
src = open(sys.argv[1], encoding="utf-8").read()
out, i, n = [], 0, len(src)
while i < n:
    c = src[i]
    if c == "\"":                      # chaîne : copiée telle quelle (peut contenir // ou /*)
        j = i + 1
        while j < n and src[j] != "\"":
            j += 2 if src[j] == "\\" else 1
        out.append(src[i:j + 1]); i = j + 1
    elif src.startswith("//", i):
        i = src.find("\n", i); i = n if i < 0 else i
    elif src.startswith("/*", i):
        i = src.index("*/", i) + 2
    else:
        out.append(c); i += 1
txt = re.sub(r",(\s*[\]}])", r"\1", "".join(out))
json.dump(json.loads(txt), sys.stdout, indent=2, sort_keys=True, ensure_ascii=False)
' "$1"
}

show_diff() {
  normalize "$TMP/live.jsonc" > "$TMP/live.json"
  normalize "$POLICY" > "$TMP/repo.json"
  if diff -u --label "tailscale (en ligne, JSON normalisé)" --label "$POLICY (repo, JSON normalisé)" \
      "$TMP/live.json" "$TMP/repo.json"; then
    echo "acl.sh: policy en ligne = repo (règles identiques ; formatage et commentaires ignorés)"; return 0
  fi
  return 1
}

validate() {
  local code
  code="$(curl -sS -o "$TMP/validate.json" -w '%{http_code}' -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: application/hujson" --data-binary "@$POLICY" "$API/acl/validate")"
  # Valide = HTTP 200 sans `message` ni `data` (sinon : erreur de syntaxe ou test ACL en échec).
  if [ "$code" != 200 ] || jq -e '(.message // "") != "" or ((.data // []) | length) > 0' "$TMP/validate.json" >/dev/null 2>&1; then
    cat "$TMP/validate.json" >&2; echo >&2
    die "policy refusée par l'API (HTTP $code), rien n'a été appliqué"
  fi
  echo "acl.sh: policy valide"
}

cmd="${1:-}"
case "$cmd" in
  diff|test|apply) ;;
  *) sed -n '2,6p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
TOKEN="$(token)"
fetch
case "$cmd" in
  diff)  show_diff || true ;;
  test)  validate ;;
  apply)
    if show_diff; then exit 0; fi
    validate
    code="$(curl -sS -o "$TMP/apply.json" -w '%{http_code}' -X POST \
      -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/hujson" -H "If-Match: $ETAG" \
      --data-binary "@$POLICY" "$API/acl")"
    case "$code" in
      200) echo "acl.sh: policy appliquée" ;;
      412) die "la policy a changé en ligne depuis la lecture (console ?) : relancer diff, rien n'a été écrasé" ;;
      *)   cat "$TMP/apply.json" >&2; die "échec de l'apply (HTTP $code)" ;;
    esac ;;
esac
