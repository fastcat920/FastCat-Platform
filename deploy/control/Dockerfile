# Only verified public configuration and static Go binaries enter this context.
ARG BASE=postgres:17-alpine
ARG PHP=php:8.4-cli-alpine
FROM ${BASE} AS storage
COPY init.sql /docker-entrypoint-initdb.d/10-fastcat.sql

FROM ${PHP} AS platform
ENTRYPOINT []
ENV FCP_CLOUD_PHP=/usr/local/bin/php
COPY server worker bootstrap.json /
RUN apk add --no-cache python3 && mkdir -p /var/lib/fastcat/geo && chown 65532:65532 /var/lib/fastcat/geo
USER 65532:65532
ENV FCP_OSS_BOOTSTRAP=/bootstrap.json
CMD ["/server","-container"]
