#!/usr/bin/env bash
# This init file was inspired by https://github.com/kazazes/balena-tailscale/blob/master/init
# and https://github.com/klutchell/balena-wireguard/blob/152b37e3a080102925c61ec8863851fe24f54c9f/insmod.sh

set -me

# if lsmod | grep wireguard >/dev/null 2>&1
# then
#     echo -n "wireguard version: "
#     cat /sys/module/wireguard/version
# else
#     echo "modprobe udp_tunnel..."
#     modprobe udp_tunnel

#     echo "modprobe ip6_udp_tunnel..."
#     modprobe ip6_udp_tunnel

#     modpath="/wireguard/wireguard.ko"

#     echo "modinfo wireguard..."
#     modinfo "${modpath}"

#     echo "insmod wireguard..."
#     if ! insmod "${modpath}"
#     then
#         dmesg | grep wireguard
#     fi
# fi

if [ -z "${TAILSCALE_KEY}" ]; then
    echo "Missing TAILSCALE_KEY env variable."
    exit 1
fi

if [ -z "${TAILSCALE_HOSTNAME}" ]; then
    export TAILSCALE_HOSTNAME=${BALENA_DEVICE_NAME_AT_INIT}
fi

# Kernel mode needs the TUN device. Older balenaOS images don't always
# create the node, so make it if it's missing.
modprobe tun 2>/dev/null || true
if [ ! -c /dev/net/tun ]; then
    mkdir -p /dev/net
    mknod /dev/net/tun c 10 200
fi

echo 'Starting tailscaled'
# Kernel networking (tailscale0) rather than userspace, so other host-network
# services such as habridge can connect to tailnet peers like the MQTT broker.
tailscaled --state=/var/lib/tailscale/tailscaled.state &
echo 'Polling for tailscaled to start'
# tailscale status --json returns 0 when tailscaled is running, otherwise 1.
while ! tailscale status --json >/dev/null 2>&1; do sleep 1; done

echo 'Starting tailscale'
tailscale up \
	--authkey "${TAILSCALE_KEY}" \
	--hostname "${TAILSCALE_HOSTNAME}" \
	--advertise-tags "${TAILSCALE_TAGS}" \
	--netfilter-mode=off \
	--accept-dns=false \
	$@
echo 'Tailscale started'

if [ "${TAILSCALE_IP}" = true ]; then
    IP_ADDRESS=$(tailscale ip -4)
    DEVICE_ID=$(curl -X GET "https://api.balena-cloud.com/v5/device?\$filter=uuid%20eq%20'${BALENA_DEVICE_UUID}'&\$select=id" -H "Content-Type: application/json" -H "Authorization: Bearer ${BALENA_API_KEY}" -s | jq -r '.d | .[] | .id')

    curl -X POST \
    "https://api.balena-cloud.com/v6/device_tag?\$filter=device/uuid%20eq%20'${BALENA_DEVICE_UUID}'" \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer ${BALENA_API_KEY}" \
    --data '{
        "device": "'${DEVICE_ID}'",
        "tag_key": "TAILSCALE_IP",
        "value": "'${IP_ADDRESS}'"
    }' \
    -s

    curl -X PATCH \
    "https://api.balena-cloud.com/v6/device_tag?\$filter=device/uuid%20eq%20'${BALENA_DEVICE_UUID}'" \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer ${BALENA_API_KEY}" \
    --data '{
        "tag_key": "TAILSCALE_IP",
        "value": "'${IP_ADDRESS}'"
    }'
fi

fg