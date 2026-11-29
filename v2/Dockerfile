# build context は v2/（docker build -f v2/Dockerfile v2）
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tsumugi-server ./cmd/tsumugi-server

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/archfill/tsumugi"
COPY --from=build /out/tsumugi-server /usr/local/bin/tsumugi-server
# /data は永続化する場所（volume を nonroot で書けるようにする）
COPY --from=build --chown=nonroot:nonroot /tmp /data
ENV TSUMUGI_DB=/data/tsumugi.db \
    TSUMUGI_LISTEN=:8080 \
    TSUMUGI_UI_LISTEN=:8081
EXPOSE 8080 8081
USER nonroot
ENTRYPOINT ["/usr/local/bin/tsumugi-server"]
CMD ["serve"]
