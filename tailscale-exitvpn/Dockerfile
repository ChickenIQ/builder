FROM golang:alpine AS build

WORKDIR /src
COPY main.go ./
RUN go mod init exitvpn && go get tailscale.com@latest && go mod tidy
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tailscale-exitvpn .
RUN mkdir /out/data

FROM scratch AS release

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/tailscale-exitvpn /tailscale-exitvpn
COPY --from=build --chown=65532:65532 /out/data /data

USER 65532:65532

ENTRYPOINT ["/tailscale-exitvpn"]
