FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/tracepulse ./cmd/tracepulse
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/testbed ./cmd/testbed

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /out/tracepulse /usr/local/bin/tracepulse
COPY --from=builder /out/testbed /usr/local/bin/testbed
EXPOSE 4317 4318 8080 6060
ENTRYPOINT ["/usr/local/bin/tracepulse"]
