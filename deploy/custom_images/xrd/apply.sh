#!/bin/sh
# Commits the configuration lines on its standard input through the router's
# own gNMI service, all of them or none. "kubendt-apply check" only asks
# whether the service answers. It logs in as the account the entrypoint made
# for the platform.
{
  read -r GNMIC_USERNAME
  read -r GNMIC_PASSWORD
} </etc/kubendt-login
export GNMIC_USERNAME GNMIC_PASSWORD

# The service listens in the router's own network namespace.
g() { ip netns exec global-vrf gnmic -a 127.0.0.1:57400 --insecure --timeout 60s "$@"; }

if [ "$1" = check ]; then
  g capabilities >/dev/null 2>&1
  exit
fi
g -e ascii set --update-path "cli:/" --update-value "$(cat)" >/dev/null
