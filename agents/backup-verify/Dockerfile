# deploy-stage — binary is built by `make build-linux`
FROM ubuntu:22.04 AS deploy-stage

RUN apt-get -y update \
 && apt-get -y install --no-install-recommends \
    ca-certificates \
    curl \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY bin/backup-verify-agent ./backup-verify-agent

EXPOSE 8090

HEALTHCHECK --interval=30s --start-period=15s --timeout=10s --retries=3 \
    CMD curl --silent --fail --fail-early http://127.0.0.1:8090/health || exit 1

ENTRYPOINT ["./backup-verify-agent"]
CMD ["--listen", ":8090"]
