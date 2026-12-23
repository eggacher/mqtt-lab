#!/bin/sh
# Copy the configuration as the same user that will run coturn. A private
# snapshot prevents coturn from silently falling back if the bind mount is
# unreadable or replaced between the check and startup.
set -eu
config=${TURN_CONFIG_PATH:-/etc/coturn/turnserver.conf}
if [ ! -f "$config" ] || [ ! -r "$config" ]; then
    echo "coturn: configuration is missing or unreadable: $config" >&2
    exit 1
fi
umask 077
snapshot=$(mktemp /tmp/turnserver.XXXXXX)
if ! cat "$config" > "$snapshot"; then
    echo "coturn: could not read configuration: $config" >&2
    rm -f "$snapshot"
    exit 1
fi
# Force authentication even if an operator accidentally omits lt-cred-mech.
exec turnserver -c "$snapshot" --lt-cred-mech --log-file=stdout
