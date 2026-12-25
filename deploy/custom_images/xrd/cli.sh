#!/bin/sh
# The router's own CLI as a session of its own: ssh into the router from its
# pod with the key the entrypoint gave its user, so no password is asked.
exec ip netns exec global-vrf ssh -i /etc/kubendt-ssh-key \
  -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  "$(cat /etc/kubendt-user)@127.0.0.1"
