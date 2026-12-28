# Build it first in the root of the repository: docker build -t birdy-ng:dev .
# It already contains BIRD 3.3.4, bgpq4, ping and traceroute.
ARG BIRDY_IMAGE=birdy-ng:dev
FROM ${BIRDY_IMAGE}
USER root
RUN apt-get update \
 && apt-get install -y --no-install-recommends iproute2 tcpdump \
 && rm -rf /var/lib/apt/lists/*
COPY entrypoint.sh /entrypoint.sh
COPY configs/ /configs/
ENTRYPOINT ["sh", "/entrypoint.sh"]
CMD []
