ARG GO_IMAGE=golang:1.25.4
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go/go.mod go/go.sum ./
RUN go mod download && go mod verify
COPY go/ ./
RUN go build -mod=readonly -trimpath -buildvcs=false -o /out/eagent ./cmd/eagent

FROM build AS test
RUN --network=none go vet ./... && go test -race -count=1 -v ./...

FROM ${GO_IMAGE} AS runtime
ENV OPENAI_BASE_URL=https://api.deepseek.com OPENAI_MODEL=deepseek-v4-flash EAGENT_STREAM=1 XDG_CONFIG_HOME=/root/.config
COPY --from=build /out/eagent /usr/local/lib/eagent
COPY --chmod=0755 deploy/docker/entrypoint.sh /usr/local/bin/eagent
WORKDIR /workspace
ENTRYPOINT ["eagent"]
