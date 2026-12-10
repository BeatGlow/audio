# CI image for the Checks workflow. Build from the repository root:
#   docker buildx build --platform linux/amd64 -f ci/image/Dockerfile \
#     -t git.maze.io/beatglow/audio-ci:go1.27.4-trixie-YYYYMMDD --push .
# Tag every build with the Go version, Debian release and build date, then update the
# container images in .gitea/workflows/checks.yaml. Keep the versions in step
# with .pre-commit-config.yaml.
FROM golang:1.27.4-trixie AS go
FROM node:24.12.0-trixie-slim AS node

FROM python:3.12-slim-trixie
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl gcc git git-lfs libc6-dev qemu-user xz-utils \
 && rm -rf /var/lib/apt/lists/* \
 && git lfs install --system
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
ENV GOPATH=/opt/go GOTOOLCHAIN=local PRE_COMMIT_HOME=/opt/pre-commit
ENV PATH=/opt/go/bin:/usr/local/go/bin:$PATH
RUN pip install --no-cache-dir pre-commit==4.7.0 \
 && go install golang.org/x/tools/cmd/goimports@v0.52.0 \
 && go install golang.org/x/vuln/cmd/govulncheck@v1.10.0 \
 && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
# Prepare the hook environments and download modules, so jobs fetch neither.
WORKDIR /tmp/prepare
COPY go.mod go.sum .pre-commit-config.yaml ./
RUN git init -q && go mod download && pre-commit install-hooks \
 && rm -rf /tmp/prepare /root/.cache/go-build \
 && chmod -R a+rwX /opt/go /opt/pre-commit
WORKDIR /
