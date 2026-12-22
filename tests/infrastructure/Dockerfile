FROM hashicorp/consul:1.21.5 AS consul
FROM golang:1.26-bookworm
COPY --from=consul /bin/consul /usr/local/bin/consul
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    postgresql postgresql-client libpq-dev jq rclone shellcheck unzip zip xz-utils zstd \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 tester
COPY suite.bash /usr/local/bin/suite.bash
USER tester
WORKDIR /home/tester
ENTRYPOINT ["bash", "/usr/local/bin/suite.bash"]
