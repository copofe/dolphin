FROM node:22-alpine AS ui
WORKDIR /src
COPY web/package*.json web/
RUN npm ci --prefix web --no-audit --no-fund
COPY web web
RUN npm --prefix web run build

FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -o /voice-gateway ./cmd/voice-gateway

FROM alpine:3.23
RUN apk add --no-cache ca-certificates ffmpeg python3 && adduser -D -u 10001 gateway && mkdir -p /app/data /app/plugins && chown -R gateway /app
WORKDIR /app
COPY --from=builder /voice-gateway /usr/local/bin/voice-gateway
COPY gateway.yaml .
USER gateway
ENV VG_SERVER_LISTEN_BUSINESS=:8080 VG_SERVER_LISTEN_ADMIN=:8081
EXPOSE 8080 8081
ENTRYPOINT ["voice-gateway"]
