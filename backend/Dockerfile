# One image for the API (serve), the scheduler (daemon) and one-off scrapes (index, prices, scrape).
# Build from the repository root: docker build -f backend/Dockerfile .
FROM golang:1.25-alpine AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/shopping ./cmd/shopping

FROM alpine:3.22
RUN adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/shopping /app/shopping
COPY db/migrations /app/db/migrations
COPY web /app/web
USER app
ENV PORT=8080 MIGRATIONS_DIR=/app/db/migrations WEB_DIR=/app/web
EXPOSE 8080
ENTRYPOINT ["/app/shopping"]
CMD ["serve"]
