FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/seed  ./cmd/seed

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
USER nobody:nobody
COPY --from=build /out/server /keyloop-server
COPY --from=build /out/seed    /keyloop-seed
EXPOSE 8080
ENTRYPOINT ["/keyloop-server"]
