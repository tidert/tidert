FROM golang:1.27-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends gcc g++ && rm -rf /var/lib/apt/lists/*
# Built from the repository root: the daemon also needs the harness module beside the runtime.
WORKDIR /src/runtime
COPY runtime/go.mod runtime/go.sum ./
RUN go mod download
COPY runtime/ ./
COPY harness/ ../harness/
ENV CGO_ENABLED=1
ARG BUILD_JOBS=4
RUN set -e; for c in fluxrtd fluxrt fluxrt-worker fluxrt-worker-llm fluxrt-worker-embeddings fluxrt-worker-tokenizer fluxrt-background; do \
      if [ -f cmd/$c/go.mod ]; then go build -C cmd/$c -p "$BUILD_JOBS" -trimpath -tags treesitter -ldflags "-s -w" -o /out/$c .; \
      else go build -p "$BUILD_JOBS" -trimpath -tags treesitter -ldflags "-s -w" -o /out/$c ./cmd/$c; fi; \
    done

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tini curl git \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 1001 --home /data --shell /usr/sbin/nologin fluxrt \
 && mkdir -p /data /opt/fluxrt && chown fluxrt:fluxrt /data
COPY --from=builder /out/ /opt/fluxrt/
USER fluxrt
WORKDIR /data
ENV HOME=/data FLUXRT_SERVER__HOST=0.0.0.0 FLUXRT_SERVER__PORT=8000
EXPOSE 8000
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["/opt/fluxrt/fluxrtd", "run"]
