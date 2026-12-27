#!/bin/sh
set -eu

as_birdy() {
    # BIRD creates its CLI sockets as root:root 0660, so uid 101 needs GID 0.
    # Whether writes are allowed is decided by Birdy's own mode (--read-only).
    exec setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs birdy "$@"
}

case "${1:-}" in
    init)
        shift
        as_birdy init "$@"
        ;;
    serve)
        set -- server --bird-mode=3 --socket /run/bird/bird.ctl \
            --listen "${BIRDY_LISTEN:-0.0.0.0:8080}" \
            --bird-conf "$LAB_BIRD_CONFIG" --bird-binary /usr/sbin/bird \
            --peeringdb=false --metrics=false --drift-check-interval=0
        if [ "$LAB_NODE" = central ]; then
            set -- "$@" --tls-cert /var/lib/birdy/ui.crt --tls-key /var/lib/birdy/ui.key
        fi
        if [ "${BIRDY_READ_ONLY:-1}" = 1 ]; then
            set -- "$@" --read-only
        fi
        as_birdy "$@"
        ;;
esac

LAB_NODE=${1:-}
KEPT_CONFIG=0
if [ -z "$LAB_NODE" ] || [ ! -f "/opt/lab/nodes/$LAB_NODE/bird.conf" ]; then
    printf 'Unknown lab node: %s\n' "$LAB_NODE" >&2
    exit 1
fi

META=/opt/lab/nodes/$LAB_NODE/meta.env
if [ -f "$META" ]; then
    set -a
    . "$META"
    set +a
fi

BIRDY_LAN_IP=${BIRDY_LAN_IP:-127.0.0.1}
BIRDY_LISTEN=${BIRDY_LISTEN:-0.0.0.0:8080}
BIRDY_INIT_PASSWORD=${BIRDY_INIT_PASSWORD:-birdy-lab}
LAB_TOKEN_SEED=${LAB_TOKEN_SEED:-birdy-lab-remote-observer}
export LAB_TOKEN_SEED

if [ "$LAB_NODE" = central ]; then
    install -d -o 101 -g 102 -m 0750 /var/lib/birdy/config
    LAB_BIRD_CONFIG=/var/lib/birdy/config/bird.conf
    SHIPPED=/opt/lab/nodes/central/bird.conf
    LAST_SHIPPED=/var/lib/birdy/.lab-bird.conf
    # The file lives in the volume because Birdy-ng may change it. Only an
    # untouched one follows the topology. Volumes from before the collector
    # sessions have no copy to compare with, without BGP they hold no peers.
    if [ ! -e "$LAB_BIRD_CONFIG" ] || cmp -s "$LAB_BIRD_CONFIG" "$LAST_SHIPPED" ||
        { [ ! -e "$LAST_SHIPPED" ] && ! grep -q 'protocol bgp' "$LAB_BIRD_CONFIG"; }; then
        if [ -e "$LAB_BIRD_CONFIG" ] && ! cmp -s "$LAB_BIRD_CONFIG" "$SHIPPED"; then
            cp -p "$LAB_BIRD_CONFIG" /var/lib/birdy/bird.conf.bak
        fi
        install -o 101 -g 102 -m 0640 "$SHIPPED" "$LAB_BIRD_CONFIG"
        install -o 101 -g 102 -m 0640 "$SHIPPED" "$LAST_SHIPPED"
    elif ! cmp -s "$SHIPPED" "$LAST_SHIPPED"; then
        KEPT_CONFIG=1
        echo "WARN: the BIRD config of the central UI has own changes, new collector sessions were not added" >&2
    fi
else
    SRC_CONFIG_DIR=/opt/lab/nodes/$LAB_NODE
    if [ "${BIRDY_WRITABLE_COPY:-0}" = 1 ]; then
        WRITABLE_DIR=/run/birdy/config
        if [ ! -e "$WRITABLE_DIR/bird.conf" ]; then
            staging=$WRITABLE_DIR.staging
            rm -rf "$staging"
            install -d -m 0755 /run/birdy
            install -d -o 101 -g 102 -m 0750 "$staging"
            cp -R "$SRC_CONFIG_DIR/." "$staging/"
            find "$staging" -name '*.conf' -exec \
                sed -i "s|$SRC_CONFIG_DIR/|$WRITABLE_DIR/|g" {} +
            chown -R 101:102 "$staging"
            chmod -R u=rwX,g=rX,o= "$staging"
            rm -rf "$WRITABLE_DIR"
            mv "$staging" "$WRITABLE_DIR"
        fi
        LAB_BIRD_CONFIG=$WRITABLE_DIR/bird.conf
    else
        LAB_BIRD_CONFIG=$SRC_CONFIG_DIR/bird.conf
    fi
fi

mkdir -p /run/bird /run/birdy
# Docker numbers the interfaces in an order of its own, and it can change with
# every start.
if [ -n "${LAB_INTERFACES:-}" ]; then
    for pair in $LAB_INTERFACES; do
        name=$(ip -o addr show to "${pair#*=}" | awk '{ print $2; exit }')
        if [ -z "$name" ]; then
            echo "no interface has the address ${pair#*=}" >&2
            exit 1
        fi
        echo "define ${pair%%=*} = \"$name\";"
    done > /run/birdy/interfaces.conf
    cat /run/birdy/interfaces.conf > "$(dirname "$LAB_BIRD_CONFIG")/interfaces.conf"
fi
for address in ${LAB_LOOPBACK:-}; do
    ip addr replace "$address" dev lo
done
if [ "$LAB_NODE" = central ]; then
    if [ ! -e /var/lib/birdy/ui.crt ] && [ ! -e /var/lib/birdy/ui.key ]; then
        setpriv --reuid=101 --regid=102 --clear-groups --no-new-privs \
            openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
            -subj "/CN=$BIRDY_LAN_IP" -addext "subjectAltName=IP:$BIRDY_LAN_IP" \
            -keyout /var/lib/birdy/ui.key -out /var/lib/birdy/ui.crt
    fi
fi

if [ ! -e /var/lib/birdy/birdy.db ]; then
    setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs \
        birdy init --db /var/lib/birdy/birdy.db \
        --asn "$BIRDY_INIT_ASN" --router-id "$BIRDY_ROUTER_ID" \
        --label "$BIRDY_INIT_LABEL" --password "$BIRDY_INIT_PASSWORD" \
        --socket /run/bird/bird.ctl --listen "$BIRDY_LISTEN" \
        --config-mode adaptive --root / --bird-conf "$LAB_BIRD_CONFIG"
fi

# The database outlives the image. After a config change it would still show the
# old ASN and report the new files as drift.
FINGERPRINT_FILE=/var/lib/birdy/.lab-config
fingerprint=$(cd "/opt/lab/nodes/$LAB_NODE" && find . -type f -exec sha256sum {} + | sort | sha256sum | cut -d' ' -f1)
if [ "$(cat "$FINGERPRINT_FILE" 2>/dev/null)" != "$fingerprint" ]; then
    setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs \
        python3 /usr/local/bin/lab-bootstrap identity /var/lib/birdy/birdy.db \
        "$BIRDY_INIT_ASN" "$BIRDY_ROUTER_ID"
    if [ "$KEPT_CONFIG" = 0 ]; then
        setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs \
            birdy config-mode adaptive --db /var/lib/birdy/birdy.db \
            --root / --bird-conf "$LAB_BIRD_CONFIG" --yes >/dev/null
    fi
    echo "$fingerprint" > "$FINGERPRINT_FILE"
fi

if [ "$LAB_NODE" = central ]; then
    setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs \
        python3 /usr/local/bin/lab-bootstrap central \
        /var/lib/birdy/birdy.db /opt/lab/nodes/central/instances.json
    python3 /usr/local/bin/lab-bootstrap wait \
        /opt/lab/nodes/central/instances.json 20
else
    setpriv --reuid=101 --regid=102 --groups=0 --no-new-privs \
        python3 /usr/local/bin/lab-bootstrap router \
        "$LAB_NODE" /var/lib/birdy/birdy.db
fi

bird -p -c "$LAB_BIRD_CONFIG"

if [ -n "${LAB_FEED:-}" ]; then
    LAB_FEED=true
else
    LAB_FEED=false
fi
export LAB_FEED BIRDY_INIT_ASN
export LAB_NODE LAB_BIRD_CONFIG BIRDY_LISTEN BIRDY_READ_ONLY BIRDY_WRITABLE_COPY
exec supervisord -c /etc/lab-supervisord.conf
