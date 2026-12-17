FROM node:24-bookworm-slim AS ui
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY web/embed.go web/
COPY --from=ui /src/web/dist/ web/dist/
RUN CGO_ENABLED=0 go build -trimpath -o /out/gateway ./cmd/gateway && \
    CGO_ENABLED=0 go build -trimpath -o /out/migrate ./cmd/migrate

FROM debian:bookworm-slim
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /usr/share/zoneinfo/ /usr/share/zoneinfo/
COPY --from=build /out/ /usr/local/bin/
WORKDIR /app
COPY config.example.yaml config.yaml
COPY LICENSE ./
USER 65532:65532
EXPOSE 8080 8081
ENTRYPOINT ["/usr/local/bin/gateway"]
