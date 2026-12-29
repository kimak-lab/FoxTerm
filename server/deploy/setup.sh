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

echo "To use this server only on this computer, enter http://localhost:8080 as its address." >&2
ask FOXTERM_URL "Address of this server, such as https://foxterm.example.com"
FOXTERM_URL=${FOXTERM_URL%/}
port='' tls=${FOXTERM_TLS-auto}
case $FOXTERM_URL in
http://localhost | http://127.0.0.1) port=127.0.0.1:80 ;;
http://localhost:* | http://127.0.0.1:*) port=127.0.0.1:${FOXTERM_URL##*:} ;;
http://*) echo "Only http://localhost works without HTTPS. Other computers need an address with https://." >&2; exit 1 ;;
esac
[ -z "$port" ] || tls=''

echo "At your login provider, make an application (web, confidential) that sends people back to:" >&2
echo "  $FOXTERM_URL/callback" >&2
ask FOXTERM_OIDC_ISSUER "Address of the provider, such as https://accounts.google.com, or github"
ask FOXTERM_OIDC_CLIENT_ID "Client ID"
ask FOXTERM_OIDC_CLIENT_SECRET "Client secret"

umask 077
{
  echo "FOXTERM_URL='$FOXTERM_URL'"
  if [ "$FOXTERM_OIDC_ISSUER" = github ]; then
    echo "FOXTERM_GITHUB_CLIENT_ID='$FOXTERM_OIDC_CLIENT_ID'"
    echo "FOXTERM_GITHUB_CLIENT_SECRET='$FOXTERM_OIDC_CLIENT_SECRET'"
  else
    echo "FOXTERM_OIDC_ISSUER='$FOXTERM_OIDC_ISSUER'"
    echo "FOXTERM_OIDC_CLIENT_ID='$FOXTERM_OIDC_CLIENT_ID'"
    echo "FOXTERM_OIDC_CLIENT_SECRET='$FOXTERM_OIDC_CLIENT_SECRET'"
  fi
  if [ -n "$port" ]; then
    cat <<END

# Only this computer can use the server. It has no HTTPS, so never open this port to others.
FOXTERM_PORT=$port
END
  else
    cat <<END

# Get a certificate from Let's Encrypt. See the guide for your own certificate, or a reverse proxy.
FOXTERM_TLS=$tls
END
  fi
  cat <<END

# Made by setup.sh. FOXTERM_KEYS_SECRET opens the keys of the organizations: keep a copy of it, away from the backups.
DB_OWNER_PASSWORD=$(openssl rand -hex 24)
DB_API_PASSWORD=$(openssl rand -hex 24)
FOXTERM_KEYS_SECRET=$(openssl rand -hex 32)
FOXTERM_RELAY_SECRET=$(openssl rand -hex 32)
END
  if [ -z "$port" ]; then
    cat <<END

# To connect computers over the internet, see the guide: remove the # and open this port too.
#FOXTERM_RELAY_URL='${FOXTERM_URL%:[0-9]*}:8443'
#COMPOSE_PROFILES=relay
END
  fi
} > .env
echo "Wrote .env. Start the server with: docker compose up -d" >&2
