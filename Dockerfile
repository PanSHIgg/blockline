FROM node:22-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/index.html web/tsconfig.json web/vite.config.ts ./
COPY web/public ./public
COPY web/src ./src
RUN npm run build

FROM golang:1.26 AS builder
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=$GOPROXY
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/*.go ./web/
COPY --from=frontend /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -tags embed_ui -trimpath -ldflags="-s -w" -o /out/defi-indexer ./cmd/defi-indexer

FROM alpine:3
WORKDIR /app
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /out/defi-indexer /app/defi-indexer
COPY configs ./configs
USER 65532:65532
EXPOSE 18080
ENTRYPOINT ["/app/defi-indexer"]
CMD ["-mode", "serve"]
