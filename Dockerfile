FROM golang:1.26

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod download

COPY *.go ./

COPY internal/ ./internal

# Commit SHA, reported as the service.version telemetry attribute.
ARG VERSION=dev

RUN CGO_ENABLED=0 GOOS=linux go build -ldflags "-X main.version=${VERSION}" -o /dudosapi

EXPOSE 8080

CMD ["/dudosapi"]