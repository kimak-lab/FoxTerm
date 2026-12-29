#!/bin/sh
# Asks what the server needs to know, and writes .env with new passwords. It never replaces one.
set -eu
cd "$(dirname "$0")"
if [ -e .env ]; then
  echo ".env is there already. Edit it, or move it away: its passwords belong to the data of this server." >&2
  exit 1
fi
command -v openssl >/dev/null || { echo "Install openssl first." >&2; exit 1; }

ask() { # ask VARIABLE QUESTION
  eval "value=\${$1:-}"
  while [ -z "$value" ]; do
    printf '%s: ' "$2" >&2
    IFS= read -r value
  done
  case $value in *[\'\$\\]*) echo "This cannot have ', \$, or \\ in it." >&2; exit 1 ;; esac
  eval "$1=\$value"
}

ask FOXTERM_URL "Address of this server, such as https://foxterm.example.com"
FOXTERM_URL=${FOXTERM_URL%/}
echo "At your login provider, make an application (web, confidential) that sends people back to:" >&2
echo "  $FOXTERM_URL/callback" >&2
ask FOXTERM_OIDC_ISSUER "Address of the provider, such as https://accounts.google.com"
ask FOXTERM_OIDC_CLIENT_ID "Client ID"
ask FOXTERM_OIDC_CLIENT_SECRET "Client secret"

umask 077
cat > .env <<END
FOXTERM_URL='$FOXTERM_URL'
FOXTERM_OIDC_ISSUER='$FOXTERM_OIDC_ISSUER'
FOXTERM_OIDC_CLIENT_ID='$FOXTERM_OIDC_CLIENT_ID'
FOXTERM_OIDC_CLIENT_SECRET='$FOXTERM_OIDC_CLIENT_SECRET'

# Get a certificate from Let's Encrypt. See the guide for your own certificate, or a reverse proxy.
FOXTERM_TLS=${FOXTERM_TLS-auto}

# Made by setup.sh. The last one opens the keys of the organizations: keep a copy of it, away from the backups.
DB_OWNER_PASSWORD=$(openssl rand -hex 24)
DB_API_PASSWORD=$(openssl rand -hex 24)
FOXTERM_KEYS_SECRET=$(openssl rand -hex 32)
FOXTERM_RELAY_SECRET=$(openssl rand -hex 32)

# To connect computers over the internet, see the guide: remove the # and open this port too.
#FOXTERM_RELAY_URL='${FOXTERM_URL%:[0-9]*}:8443'
#COMPOSE_PROFILES=relay
END
echo "Wrote .env. Start the server with: docker compose up -d" >&2
