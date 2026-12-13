FROM golang:1.25.0-bookworm AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG SERVICE=user-service
RUN CGO_ENABLED=0 go build -o /app/exe ./cmd/${SERVICE}

FROM alpine:3.23
WORKDIR /app
COPY --from=builder /app/exe /app/exe
CMD ["/app/exe"]