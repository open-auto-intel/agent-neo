FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /neo ./cmd/neo/

FROM alpine:3.20
RUN apk add --no-cache git openssh-client curl
COPY --from=builder /neo /usr/local/bin/neo
ENTRYPOINT ["neo"]
