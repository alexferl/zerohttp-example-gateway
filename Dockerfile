FROM golang:1.27.4-alpine AS builder

WORKDIR /build

RUN apk add --no-cache git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG GOOS=linux
ARG GOARCH=amd64

ENV GOOS=$GOOS
ENV GOARCH=$GOARCH

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /build/gateway ./cmd/gateway && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /build/upstream ./cmd/upstream

# Distroless static includes CA certificates and a nonroot user, and has no
# shell or package manager to widen the attack surface.
FROM gcr.io/distroless/static-debian13:nonroot

WORKDIR /

COPY --from=builder /build/gateway /gateway
COPY --from=builder /build/upstream /upstream

EXPOSE 8080 9090

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/gateway", "--healthcheck"]

USER nonroot:nonroot

ENTRYPOINT ["/gateway"]
