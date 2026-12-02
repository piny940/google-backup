FROM golang:1.27.1-trixie AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/google-backup ./cmd/backup

FROM golang:1.27.1-trixie AS exiftool
ARG EXIFTOOL_VERSION=13.55
RUN curl -fsSL -o /tmp/exiftool.tar.gz "https://github.com/exiftool/exiftool/archive/refs/tags/${EXIFTOOL_VERSION}.tar.gz" \
    && mkdir -p /opt/exiftool \
    && tar -xzf /tmp/exiftool.tar.gz -C /opt/exiftool --strip-components=1

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends perl ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=exiftool /opt/exiftool /opt/exiftool
ENV PATH=/opt/exiftool:$PATH
COPY --from=builder /out/google-backup /usr/local/bin/google-backup
ENTRYPOINT ["google-backup"]
