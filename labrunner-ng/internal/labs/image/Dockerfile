FROM debian:bookworm-slim@sha256:311f7a192fd9a92b165a86b32fa3aae9005b11849bfb1db2d4fd784559ee464f
ARG BIRD_VERSION=3.3.4
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates wget \
 && wget -qO /usr/share/keyrings/cznic-labs-pkg.gpg https://pkg.labs.nic.cz/gpg \
 && echo "deb [signed-by=/usr/share/keyrings/cznic-labs-pkg.gpg] https://pkg.labs.nic.cz/bird3 bookworm main" \
      > /etc/apt/sources.list.d/cznic-labs-bird3.list \
 && apt-get update \
 && apt-get install -y --no-install-recommends "bird3=${BIRD_VERSION}-cznic.1~bookworm" \
      iproute2 supervisor openssl python3 bgpq4 iputils-ping traceroute \
 && rm -rf /var/lib/apt/lists/* \
 && install -d -o 101 -g 102 -m 0750 /var/lib/birdy

COPY image/entrypoint.sh /lab-entrypoint
COPY image/bootstrap.py /usr/local/bin/lab-bootstrap
COPY image/feed.py /usr/local/bin/lab-feed
COPY image/supervisord.conf /etc/lab-supervisord.conf
# Staged by labrunner-ng from the configured Birdy-ng source, binary or image.
COPY .build/birdy /usr/local/bin/birdy
RUN chmod 755 /lab-entrypoint /usr/local/bin/lab-bootstrap /usr/local/bin/lab-feed /usr/local/bin/birdy \
 && birdy version

COPY nodes/ /opt/lab/nodes/
RUN for dir in /opt/lab/nodes/*/; do \
      node=$(basename "$dir"); \
      find "$dir" -name '*.conf' -exec sed -i "s|/etc/bird/|/opt/lab/nodes/$node/|g" {} + || exit; \
    done \
 && for config in /opt/lab/nodes/*/bird.conf; do bird -p -c "$config" || exit; done
ENTRYPOINT ["/lab-entrypoint"]
