# Image for the Prompts on the Job MCP server.
#
#   docker build -f Containerfile -t potj/gomcp:dev .
#
# Runs as a non-root numeric UID (65532, distroless "nonroot") and needs no
# writable filesystem, so it works with readOnlyRootFilesystem: true.

ARG GO_IMAGE=docker.io/library/golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

FROM ${GO_IMAGE} AS build
# Set by buildx for cross builds; empty means the build host's platform.
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/mcp .

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/mcp /usr/local/bin/mcp
COPY skills /data/skills
USER 65532:65532
ENV TRANSPORT=sse \
    PORT=8000
# 9464 serves the metrics.
EXPOSE 8000 9464
ENTRYPOINT ["/usr/local/bin/mcp"]
