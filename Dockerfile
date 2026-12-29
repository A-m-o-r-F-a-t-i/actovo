# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0 AS build

ARG BUILD_COMMIT=unknown
ARG BUILD_DATE=unknown
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum go.work ./
COPY protocol ./protocol
COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath \
      -ldflags="-s -w -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.Commit=${BUILD_COMMIT} -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.BuildDate=${BUILD_DATE}" \
      -o /out/actovo ./cmd/actovo
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags='-s -w' -o /out/actovo-migrate ./cmd/actovo-migrate

FROM node:22.17.0-bookworm-slim@sha256:b04ce4ae4e95b522112c2e5c52f781471a5cbc3b594527bcddedee9bc48c03a0 AS runtime-base

ARG ACTOVO_UID=10001
ARG ACTOVO_GID=10001

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
      bash \
      ca-certificates \
      curl \
      fd-find \
      git \
      jq \
      make \
      openssh-client \
      python3 \
      python3-pip \
      ripgrep \
      tar \
      tini \
      unzip \
      wget \
    && npm install --global pnpm@10.28.0 \
    && ln -s /usr/bin/fdfind /usr/local/bin/fd \
    && groupadd --gid "${ACTOVO_GID}" actovo \
    && useradd --uid "${ACTOVO_UID}" --gid "${ACTOVO_GID}" --create-home --home-dir /home/actovo --shell /bin/bash actovo \
    && install -d -o actovo -g actovo -m 0700 \
      /home/actovo/.actovo \
      /home/actovo/ACTOVO \
    && install -d -m 0755 /etc/actovo \
    && npm cache clean --force \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build --chmod=0755 /out/actovo /usr/local/bin/actovo
COPY --from=build --chmod=0755 /out/actovo-migrate /usr/local/bin/actovo-migrate
COPY --chmod=0444 packaging/docker/config.toml /etc/actovo/config.toml
COPY --chmod=0755 docker-entrypoint.sh /usr/local/bin/actovo-entrypoint
COPY --chmod=0755 packaging/docker/docker-healthcheck.sh /usr/local/bin/actovo-healthcheck
COPY core-skills /tmp/actovo-bundle/core-skills
COPY packaging/build-core-skill-bundle.py /tmp/actovo-bundle/build-core-skill-bundle.py
RUN python3 /tmp/actovo-bundle/build-core-skill-bundle.py \
      --repo-root /tmp/actovo-bundle \
      --output /usr/local/share/actovo/core-skills \
    && rm -rf /tmp/actovo-bundle

ENV HOME=/home/actovo \
    ACTOVO_CONFIG=/etc/actovo/config.toml

USER actovo:actovo
WORKDIR /home/actovo/ACTOVO
EXPOSE 8765

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["actovo-healthcheck"]
ENTRYPOINT ["/usr/bin/tini", "--", "actovo-entrypoint"]
CMD ["actovo", "serve"]

FROM runtime-base AS dev

USER root
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
      build-essential \
      pkg-config \
    && install -d -o actovo -g actovo /home/actovo/go \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /usr/local/go /usr/local/go

ENV PATH=/usr/local/go/bin:${PATH} \
    GOPATH=/home/actovo/go

USER actovo:actovo

FROM runtime-base AS runtime
