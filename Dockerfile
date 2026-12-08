# One image that runs the whole product: the Go server, the built web pages, and pdftotext.
#
#   docker build -t siteledger .
#   docker run -p 8080:8080 -e DATABASE_URL=... -v siteledger-data:/data siteledger
#
# Stage 1 builds the web pages, stage 2 builds the server, stage 3 is the small image that runs.

FROM node:22-alpine AS web
WORKDIR /web
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.25 AS server
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
# Static, so it runs on any base image. -trimpath and -s -w keep the binary small and free of build paths.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM debian:bookworm-slim
# poppler-utils provides pdftotext, which reads the text out of uploaded PDFs.
# ca-certificates lets the server make HTTPS calls to the model service.
RUN apt-get update \
 && apt-get install -y --no-install-recommends poppler-utils ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --no-create-home --uid 10001 siteledger

WORKDIR /app
COPY --from=server /out/server /app/server
COPY --from=web /web/dist /app/web
COPY deploy/entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh

# Uploaded PDFs live under /data. Mount a volume there, or they are lost when the container is replaced.
ENV STATIC_DIR=/app/web \
    STORAGE_DIR=/data/storage \
    PDFTOTEXT_PATH=pdftotext
VOLUME /data
EXPOSE 8080
# The entrypoint starts as root only to make the mounted volume writable, then runs the server as "siteledger".
ENTRYPOINT ["/app/entrypoint.sh"]
