FROM golang:1.25-alpine AS builder

WORKDIR /go/src/app
COPY . .

RUN cd habridge/cmd && GOARCH=arm GOARM=6 go build -ldflags="-w -s" -o /habridge

FROM balenalib/raspberry-pi-alpine:3.17-run

COPY --from=builder /habridge /habridge
COPY habridge/cmd/habridge.yaml /habridge.yaml
COPY habridge/run.sh /run.sh

# Only one service can own the radio. HEATING_CONTROLLER (a balena device
# variable) picks it: "control" (the default) or "habridge".
CMD ["/bin/sh", "/run.sh"]
