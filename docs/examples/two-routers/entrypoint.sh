#!/bin/sh
# Starts BIRD with the files of this router, and birdy-ng if ROUTER_ID is set.
set -eu
NODE=$(hostname)

# birdy-ng changes the files in the container. They survive a restart, a new
# container starts again from configs/.
if [ ! -e /etc/bird/.lab ]; then
    # Compose hands the database of the previous container to the new one.
    rm -rf /etc/bird /var/lib/birdy/*
    cp -R "/configs/$NODE/." /
    touch /etc/bird/.lab
    chown -R birdy:birdy /etc/bird
fi

for address in ${LOOPBACK:-}; do
    ip address replace "$address" dev lo
done

mkdir -p /run/bird
bird -p -c /etc/bird/bird.conf

# BIRD creates its socket as root:root 0660, so birdy-ng needs group 0.
as_birdy() { setpriv --reuid=birdy --regid=birdy --groups=0 --no-new-privs birdy "$@"; }

if [ -n "${ROUTER_ID:-}" ]; then
    [ -e /var/lib/birdy/birdy.db ] || as_birdy init --asn "$ASN" --router-id "$ROUTER_ID" \
        --label "$NODE" --password "$BIRDY_PASSWORD" --config-mode adaptive
    (
        while :; do
            as_birdy server --listen 0.0.0.0:8080 || true
            sleep 2
        done
    ) &
fi

exec bird -f -c /etc/bird/bird.conf
