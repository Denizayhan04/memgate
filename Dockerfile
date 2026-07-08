# Multi-stage build producing a static memgate binary.
FROM golang:1.25 AS build
WORKDIR /src

# Cache module downloads.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO off for a fully static binary.
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/memgate ./cmd/memgate

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/memgate /usr/local/bin/memgate
# Migrations and default policy are needed at runtime.
COPY migrations /app/migrations
COPY config /app/config

EXPOSE 8080
ENTRYPOINT ["memgate"]
CMD ["serve"]
