# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/meowcaller/go.mod third_party/meowcaller/go.sum ./third_party/meowcaller/
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /zapgate ./cmd/zapgate

FROM alpine:3.20
RUN apk add --no-cache ffmpeg ca-certificates tzdata
RUN adduser -D -u 10001 zapgate
COPY --from=build /zapgate /usr/local/bin/zapgate
USER zapgate
EXPOSE 8080
ENTRYPOINT ["zapgate"]
