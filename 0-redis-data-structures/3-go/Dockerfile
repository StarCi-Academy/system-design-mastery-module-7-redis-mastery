# ───── Stage 1: build ─────
FROM golang:1.22-alpine AS build
WORKDIR /app
COPY go.mod ./
COPY go.sum ./
RUN go mod download
COPY main.go ./
RUN CGO_ENABLED=0 go build -o /redis-demo-api .

# ───── Stage 2: runtime ─────
FROM gcr.io/distroless/static-debian12
COPY --from=build /redis-demo-api /redis-demo-api
EXPOSE 3000
ENTRYPOINT ["/redis-demo-api"]
