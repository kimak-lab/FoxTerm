#!/bin/sh
# Gives an organization a new key: new-key.sh ORG, or new-key.sh ORG leaked if somebody else may have the old one.
# The server is off for a few seconds. Nobody is signed out.
set -eu
cd "$(dirname "$0")"
case "$#:${2:-}" in 1: | 2:leaked) ;; *) echo "Use: new-key.sh ORG [leaked]. FoxTerm shows the ID of an organization to whoever runs the server." >&2; exit 1 ;; esac

docker compose stop api signer
trap 'docker compose up -d' EXIT
if ! docker compose run --rm -T signer new-key "$@" > new-key.json; then
  echo "The key was not changed." >&2
  exit 1
fi
# The file has no secret. Without this step, the server would answer with the old key and sign with the new one.
tries=0
until docker compose run --rm -T migrate set-key < new-key.json; do
  tries=$((tries + 1))
  if [ $tries = 5 ]; then
    echo "The database does not know the new key, so nobody can connect. Once it works again: docker compose run --rm -T migrate set-key < $PWD/new-key.json" >&2
    exit 1
  fi
  sleep 3
done
rm new-key.json
echo "The organization has a new key. Make a new backup of the keys now: the last one has the old key."
