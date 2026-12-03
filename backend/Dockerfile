# Build from the repository root: docker build -f backend/Dockerfile .
FROM golang:1.25-alpine AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

FROM alpine:3.22
RUN adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/api /app/api
COPY db/migrations /app/db/migrations
COPY web /app/web
USER app
ENV PORT=8080 MIGRATIONS_DIR=/app/db/migrations WEB_DIR=/app/web
EXPOSE 8080
ENTRYPOINT ["/app/api"]
