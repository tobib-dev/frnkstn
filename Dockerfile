# syntax=docker/dockerfile:1
FROM golang:1.26-bookworm AS build
WORKDIR /src
ENV GOWORK=off GOPRIVATE=github.com/tobib-dev/frnkstn-proto CGO_ENABLED=0

COPY go.mod go.sum ./
RUN --mount=type=secret,id=netrc,target=/root/.netrc,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
RUN --mount=type=secret,id=netrc,target=/root/.netrc,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/api ./api && \
    go build -trimpath -o /out/tui ./ssh_server

RUN mkdir -p /runtime/api /runtime/logs /runtime/tui/.ssh && \
    touch /runtime/.env

FROM gcr.io/distroless/static-debian12:nonroot AS runtime
COPY --from=build --chown=65532:65532 /runtime/ /app/
ENV API_PORT=50051

FROM runtime AS tui
WORKDIR /app/tui
COPY --from=build /out/tui /usr/local/bin/tui
COPY ssh_server/banner.txt ./banner.txt
ENV TUI_PORT=2222 API_ADDRESS=localhost:50051
EXPOSE 2222
VOLUME ["/app/tui/.ssh"]
ENTRYPOINT ["/usr/local/bin/tui"]

FROM runtime AS api
WORKDIR /app/api
COPY --from=build /out/api /usr/local/bin/api
ENV LOGFILE=/app/logs/api.log
EXPOSE 50051
ENTRYPOINT ["/usr/local/bin/api"]
