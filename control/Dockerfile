FROM golang:1.25-alpine AS builder

WORKDIR /go/src/app
COPY . .

RUN cd control/cmd && GOARCH=arm GOARM=6 go build -ldflags="-w -s"

FROM balenalib/raspberry-pi-alpine:3.17-run

COPY --from=builder /go/src/app/control/cmd/cmd /server
COPY control/cmd/config.textproto /
COPY control/cmd/*.html /
COPY control/run.sh /run.sh

# Only one service can own the radio. HEATING_CONTROLLER (a balena device
# variable) picks it: "control" (the default) or "habridge".
CMD ["/bin/sh", "/run.sh"]

EXPOSE 80 8082

HEALTHCHECK --interval=30s --timeout=30s --start-period=60s --retries=3 CMD [ "${HEATING_CONTROLLER:-control}" != "control" ] || curl http://localhost:80/healthz
