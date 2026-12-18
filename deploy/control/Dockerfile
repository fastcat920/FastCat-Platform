# Only verified public configuration and static Go binaries enter this context.
ARG BASE=postgres:17-alpine
FROM ${BASE} AS storage
COPY init.sql /docker-entrypoint-initdb.d/10-fastcat.sql

FROM scratch AS platform
COPY --from=storage /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY server worker bootstrap.json /
USER 65532:65532
ENV FCP_OSS_BOOTSTRAP=/bootstrap.json
CMD ["/server","-container"]
