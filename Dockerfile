# syntax=docker/dockerfile:1

ARG VERSION=dev

FROM golang:1.26-alpine AS build
ARG VERSION
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/tplink-switch-mcp .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tplink-switch-mcp /usr/local/bin/tplink-switch-mcp
EXPOSE 8766
ENTRYPOINT ["/usr/local/bin/tplink-switch-mcp"]
CMD ["--http", "0.0.0.0:8766"]
