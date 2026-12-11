#!/bin/sh
# Starts the Home Assistant bridge if it owns the radio, otherwise idles so
# the control service can have it. Switch with the HEATING_CONTROLLER device
# variable: "habridge" or "control" (the default).
if [ "${HEATING_CONTROLLER:-control}" != "habridge" ]; then
	echo "HEATING_CONTROLLER is '${HEATING_CONTROLLER:-control}', not habridge: idling"
	while true; do sleep 3600; done
fi
exec /habridge -config /habridge.yaml
