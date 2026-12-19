# syntax=docker/dockerfile:1
ARG GO_IMAGE=golang:1.25.4
ARG SLIM_IMAGE=debian:bookworm-slim

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go/go.mod go/go.sum ./
RUN go mod download && go mod verify
COPY go/ ./
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -o /out/eagent ./cmd/eagent

FROM build AS test
RUN --network=none go vet ./... && go test -race -count=1 -v ./...

FROM ${SLIM_IMAGE} AS runtime-slim
ARG UID=10001
ARG GID=10001
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid "${GID}" eagent \
    && useradd --uid "${UID}" --gid "${GID}" --create-home --home-dir /home/eagent --shell /bin/bash eagent \
    && install -d -o eagent -g eagent -m 0755 /workspace /home/eagent/.config \
    && install -d -o eagent -g eagent -m 0700 /home/eagent/.config/eagent
ENV HOME=/home/eagent \
    XDG_CONFIG_HOME=/home/eagent/.config \
    TERM=xterm-256color \
    COLORTERM=truecolor \
    OPENAI_BASE_URL=https://api.deepseek.com \
    OPENAI_MODEL=deepseek-v4-flash \
    EAGENT_STREAM=1
COPY --from=build --chmod=0755 /out/eagent /usr/local/lib/eagent
COPY --chmod=0755 deploy/docker/entrypoint.sh /usr/local/bin/eagent
WORKDIR /workspace
USER ${UID}:${GID}
ENTRYPOINT ["eagent"]

FROM ${GO_IMAGE} AS runtime
ARG UID=10001
ARG GID=10001
RUN groupadd --gid "${GID}" eagent \
    && useradd --uid "${UID}" --gid "${GID}" --create-home --home-dir /home/eagent --shell /bin/bash eagent \
    && install -d -o eagent -g eagent -m 0755 /workspace /home/eagent/.config /home/eagent/.cache/go-build /home/eagent/go \
    && install -d -o eagent -g eagent -m 0700 /home/eagent/.config/eagent
ENV HOME=/home/eagent \
    XDG_CONFIG_HOME=/home/eagent/.config \
    XDG_CACHE_HOME=/home/eagent/.cache \
    GOPATH=/home/eagent/go \
    GOCACHE=/home/eagent/.cache/go-build \
    PATH="/home/eagent/go/bin:${PATH}" \
    TERM=xterm-256color \
    COLORTERM=truecolor \
    OPENAI_BASE_URL=https://api.deepseek.com \
    OPENAI_MODEL=deepseek-v4-flash \
    EAGENT_STREAM=1
COPY --from=build --chmod=0755 /out/eagent /usr/local/lib/eagent
COPY --chmod=0755 deploy/docker/entrypoint.sh /usr/local/bin/eagent
WORKDIR /workspace
USER ${UID}:${GID}
ENTRYPOINT ["eagent"]
