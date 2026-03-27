ARG BASE_IMAGE
# Build stage
FROM docker.io/library/golang:1.22 AS build

WORKDIR /go/src/yashandb_exporter
COPY . .

# Download dependencies
RUN go mod download

ARG VERSION
ENV VERSION ${VERSION:-0.1.0}

ARG CGO_ENABLED
ENV CGO_ENABLED ${CGO_ENABLED:-1}

# Build the exporter
RUN CGO_ENABLED=${CGO_ENABLED} GOOS=linux GOARCH=amd64 go build -v -ldflags "-X main.Version=${VERSION} -s -w"

# Final stage
FROM ${BASE_IMAGE} as exporter
LABEL org.opencontainers.image.authors="YashanDB Technologies"
LABEL org.opencontainers.image.description="YashanDB Prometheus Exporter"

ENV VERSION ${VERSION:-0.1.0}
ENV DEBIAN_FRONTEND=noninteractive

# Install required packages for Ubuntu/Debian based images
RUN if [ "${BASE_IMAGE}" != "scratch" ]; then \
        apt-get update && apt-get install -y --no-install-recommends \
            ca-certificates \
            libaio1 \
        && rm -rf /var/lib/apt/lists/*; \
    fi

# Copy the binary and config
COPY --from=build /go/src/yashandb_exporter/yashandb_exporter /yashandb_exporter
ADD ./default-metrics.toml /default-metrics.toml

# Default environment variables
ENV DATA_SOURCE_NAME "sys/password@localhost:1688"

# Expose default port
EXPOSE 9162

# Use non-root user for security
USER 1000

ENTRYPOINT ["/yashandb_exporter"]
