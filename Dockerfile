ARG BUILD_FROM
FROM ${BUILD_FROM}

# HA Supervisor sets BUILD_VERSION to the add-on's config.yaml version; falls
# back to "dev" for local builds.
ARG BUILD_VERSION=dev

# Install runtime dependencies and build tools
RUN apk add --no-cache \
    postgresql18 \
    postgresql18-client \
    ca-certificates \
    tzdata \
    bash \
    nodejs \
    npm \
    wget

# Install Go from official tarball (Alpine's packaged version is too old),
# checked against the SHA-256 that https://go.dev/dl/ lists for it: a new
# GO_VERSION needs the four checksums of that release. Should go.mod name a
# newer toolchain than this one, the go command fetches and verifies it.
ARG GO_VERSION=1.27.5
RUN ARCH=$(uname -m) && \
    case "${ARCH}" in \
      x86_64) GOARCH=amd64 ;; \
      aarch64) GOARCH=arm64 ;; \
      armv7l) GOARCH=armv6l ;; \
      i686|i386) GOARCH=386 ;; \
      *) GOARCH=amd64 ;; \
    esac && \
    case "${GOARCH}" in \
      amd64) GO_SHA256=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;; \
      arm64) GO_SHA256=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;; \
      armv6l) GO_SHA256=405cb7f96e3be002c3751cff0ee4ac18a64358e3bb7c4a33321e91efbaca8b66 ;; \
      386) GO_SHA256=55e419f43a03c4e560658ffc0ba28b4c7c1e0b7b609305bfc3afebf0f996e1c1 ;; \
    esac && \
    wget -q "https://go.dev/dl/go${GO_VERSION}.linux-${GOARCH}.tar.gz" -O /tmp/go.tar.gz && \
    echo "${GO_SHA256}  /tmp/go.tar.gz" | sha256sum -c - && \
    tar -C /usr/local -xzf /tmp/go.tar.gz && \
    rm /tmp/go.tar.gz
ENV PATH="/usr/local/go/bin:${PATH}"

# Build frontend
WORKDIR /tmp/frontend
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci --production=false
COPY frontend/ ./
RUN npm run build

# Build Go binary
WORKDIR /tmp/build
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# Copy the *contents* of dist into the embed dir. The trailing "/." matters:
# busybox cp (Alpine) treats `cp -r dist/ static/` as "copy the dist dir into
# static", producing static/dist/ with no index.html at the embed root — the
# server then shows a directory listing instead of the app. `dist/.` copies the
# contents so index.html + assets land directly in static/.
RUN cp -r /tmp/frontend/dist/. ./internal/router/static/ && \
    CGO_ENABLED=0 go build -trimpath \
        -ldflags="-s -w -X 'github.com/mbentancour/babytracker/internal/version.Version=${BUILD_VERSION}'" \
        -o /usr/local/bin/babytracker ./cmd/babytracker/

# Clean up build tools and source
RUN rm -rf /usr/local/go /tmp/frontend /tmp/build /root/go /root/.cache && \
    apk del nodejs npm wget

# Setup PostgreSQL runtime directory (data dir is created in /data/ at runtime for persistence)
RUN mkdir -p /run/postgresql && \
    chown postgres:postgres /run/postgresql

# Copy run script
COPY run.sh /run.sh
RUN chmod a+x /run.sh

CMD [ "/run.sh" ]
