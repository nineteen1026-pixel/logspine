# benzhi build image for logspine.
#
# The image keeps the full Go toolchain on purpose: reviewers need to run
# `go build ./...`, `go vet ./...` and `go test ./...` inside the container,
# which a multi stage image that ships only the binary cannot do.
FROM golang:1.22

ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local \
    GOFLAGS=-mod=mod

WORKDIR /src

# The project depends on the standard library only, so there is no go.sum and
# no `go mod download` step. Copying go.mod first still keeps the layer cache
# useful when only sources change.
COPY go.mod ./
COPY . .

RUN go build ./... && go vet ./... && go test ./...

RUN go build -o /usr/local/bin/logspine ./cmd/logspine

ENV LOGSPINE_DIR=/var/lib/logspine
RUN mkdir -p "$LOGSPINE_DIR"

EXPOSE 8717

CMD ["logspine", "-dir", "/var/lib/logspine", "-addr", "0.0.0.0:8717"]
