FROM reg.devxy.io/docker.io/library/golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH

WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
  --mount=type=cache,target=/go/pkg \
  apk add --no-cache -q just git bash && \
  just build

FROM reg.devxy.io/docker.io/library/alpine:3.24
ARG HOME=/app

ENV GODEBUG=netdns=go
ENV PLUGIN_HOME=$HOME

RUN mkdir -p $HOME && \
  apk add --no-cache ca-certificates git openssh curl git-lfs

COPY --from=build src/release/plugin-clone /bin/
RUN plugin-clone --version && \
  git --version && \
  git lfs version && \
  command -v ssh
ENTRYPOINT ["/bin/plugin-clone"]
