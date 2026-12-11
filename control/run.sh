#!/bin/sh
# Starts the heating controller if it owns the radio, otherwise idles so
# the habridge service can have it. Switch with the HEATING_CONTROLLER
# device variable: "control" (the default) or "habridge".
if [ "${HEATING_CONTROLLER:-control}" != "control" ]; then
	echo "HEATING_CONTROLLER is '${HEATING_CONTROLLER}', not control: idling"
	while true; do sleep 3600; done
fi
exec /server -config /config.textproto -port 80 -logtostderr
