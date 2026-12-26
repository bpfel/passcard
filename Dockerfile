# Build: docker build -t passcard .
# Run:   docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/example/content:/content:ro" -v passcard-data:/data passcard
FROM golang:1.27-alpine AS build
# Honour the toolchain pinned in go.mod (security fixes) even if the base image is older.
ENV GOTOOLCHAIN=auto
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/passcard ./cmd/passcard && mkdir -p /out/data

FROM scratch
# The image is empty: without this list, no mail or push server can be verified.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/passcard /passcard
COPY --from=build --chown=10001:10001 /out/data /data
USER 10001:10001
EXPOSE 8080
VOLUME /data
ENV PASSCARD_CONTENT=/content PASSCARD_DATA=/data PASSCARD_LISTEN=:8080
HEALTHCHECK --interval=30s --timeout=5s CMD ["/passcard", "healthcheck"]
ENTRYPOINT ["/passcard"]
