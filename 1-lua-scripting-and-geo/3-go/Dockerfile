# syntax=docker/dockerfile:1
# ---- build stage ----
FROM golang:1.22-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY lua ./lua
RUN CGO_ENABLED=0 go build -o /geo-api .

# ---- runtime stage ----
FROM alpine:3.20 AS runtime
WORKDIR /app
COPY --from=build /geo-api /geo-api
EXPOSE 3000
ENTRYPOINT ["/geo-api"]
