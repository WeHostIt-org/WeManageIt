FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /wemanageit ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /wmi ./cmd/wmi

FROM docker:28-cli
RUN apk add --no-cache git ca-certificates deno
WORKDIR /app
COPY --from=server /wemanageit /app/wemanageit
COPY --from=server /wmi /usr/local/bin/wmi
COPY --from=web /src/web/dist /app/web
ENV LISTEN_ADDR=0.0.0.0:8080 DATA_DIR=/data WEB_DIR=/app/web DENO_BIN=/usr/bin/deno
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/wemanageit"]
