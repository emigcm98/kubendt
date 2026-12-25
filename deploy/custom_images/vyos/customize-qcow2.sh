#!/bin/sh
# Inject the kubendt-specific assets into a VyOS qcow2 produced by Phase 1 of
# README-vyos.md (i.e. straight out of `install image`, no manual edits).
#
# This replaces the prior virt-customize-based approach because libguestfs'
# inspect-os does not recognise VyOS' SquashFS+overlayfs layout (the rootfs
# lives inside /boot/<version>/<version>.squashfs and there's no /etc/os-release
# at the top of any partition). virt-customize aborts with
# "no operating systems were found in the guest image".
#
# guestfish does not run inspect-os, it just mounts whatever we tell it.
#
# What we inject and where (paths as the guest will see them at runtime):
#   - /usr/local/bin/kubendt-seed and its unit, enabled: copies the per-pod
#       config.boot and management key from the seed CD-ROM before VyOS
#       starts, which names the NICs from the config's hw-id lines
#   - /usr/local/bin/kubendt-sshd-port, its unit, enabled, and
#       /etc/kubendt/sshd_config: the sshd behind the virtio-serial port that
#       the pod's ssh_qemu uses
#   - /etc/kubendt/nat-in.nft and the unit that loads it, enabled: what a
#       port forward on eth0 sends into the lab leaves masqueraded
#   - /usr/local/bin/iperf3                   (the static iperf3 the throughput
#       test needs, built by Dockerfile.kubendt; VyOS's own is too old)
#   - the en_US.UTF-8 locale and the UTC time zone, as a first boot leaves
#       them, so no pod has to generate them again
#
# All of them live on /dev/sda3 inside /boot/<version>/rw/, which is the upper
# layer of the overlayfs that VyOS mounts as / at runtime. <version> is
# detected dynamically so this script keeps working across VyOS releases.
#
# The kernel command line of the image's GRUB entry is patched too, see below.
#
# Asset files (the ones named above, plus locale-archive and locale.gen from
# Dockerfile.kubendt) are read from the current working directory.

set -eu

QCOW2="${1:?Usage: $0 <qcow2-path>}"

if [ ! -f "$QCOW2" ]; then
    echo "ERROR: qcow2 not found: $QCOW2" >&2
    exit 1
fi

for f in kubendt-seed kubendt-seed.service kubendt-sshd-port kubendt-sshd-port.service kubendt-sshd_config kubendt-nat-in.nft kubendt-nat-in.service iperf3 locale-archive locale.gen; do
    if [ ! -f "$f" ]; then
        echo "ERROR: asset not found in CWD: $f" >&2
        exit 1
    fi
done

# Detect the version dir under /boot. A fresh `install image` creates exactly
# one such directory; the other entries (efi, grub, lost+found) are static.
VERSION_DIR=$(guestfish --ro -a "$QCOW2" -m /dev/sda3 ls /boot \
    | grep -Ev '^(efi|grub|lost\+found)$' \
    | head -n1)

if [ -z "$VERSION_DIR" ]; then
    echo "ERROR: could not detect VyOS version dir under /boot in $QCOW2" >&2
    echo "       /boot contents:" >&2
    guestfish --ro -a "$QCOW2" -m /dev/sda3 ls /boot >&2 || true
    exit 1
fi

RW="/boot/${VERSION_DIR}/rw"
echo "Injecting kubendt assets into ${QCOW2}"
echo "  detected VyOS version dir: ${VERSION_DIR}"
echo "  writing under:              ${RW}"

# Drop the 5s GRUB boot-menu timeout. The image has a single entry and the
# menu is non-interactive in our deployment, so any timeout is pure dead
# time on every pod start. Where the timeout lives depends on the release
# (older ones keep it in grub.cfg, recent rolling moved it to
# grub.cfg.d/20-vyos-defaults-autoload.cfg), so patch whichever files exist
# and actually contain a timeout line.
TMPDIR=$(mktemp -d)
trap 'rm -rf "${TMPDIR}"' EXIT

GRUB_UPLOADS=""
n=0
for cfg in /boot/grub/grub.cfg /boot/grub/grub.cfg.d/20-vyos-defaults-autoload.cfg; do
    [ "$(guestfish --ro -a "$QCOW2" -m /dev/sda3 is-file "$cfg")" = "true" ] || continue
    n=$((n + 1))
    copy="${TMPDIR}/grub-${n}.cfg"
    guestfish --ro -a "$QCOW2" -m /dev/sda3 download "$cfg" "$copy"
    grep -q '^set timeout=' "$copy" || continue
    echo "  patching ${cfg}: timeout → 0"
    sed -i 's/^set timeout=.*/set timeout="0"/' "$copy"
    GRUB_UPLOADS="${GRUB_UPLOADS}upload ${copy} ${cfg}
"
done

# Two fixed waits of the initramfs go, five seconds each on every pod start:
# rootdelay sleeps before looking for a disk that virtio has there at once,
# and live-boot waits for USB storage to show up unless quickusbmodules is
# set. VyOS writes this file again on its first boot, which is the only one
# a pod's disk sees. The build stops if the line is not the expected one.
VERCFG="/boot/grub/grub.cfg.d/vyos-versions/${VERSION_DIR}.cfg"
guestfish --ro -a "$QCOW2" -m /dev/sda3 download "$VERCFG" "${TMPDIR}/version.cfg"
if ! grep -q 'set boot_opts="boot=live rootdelay=[0-9]* ' "${TMPDIR}/version.cfg"; then
    echo "ERROR: ${VERCFG} has no 'boot=live rootdelay=N' kernel line to patch" >&2
    exit 1
fi
echo "  patching ${VERCFG}: no rootdelay, quickusbmodules"
sed -i 's/set boot_opts="boot=live rootdelay=[0-9]* /set boot_opts="boot=live quickusbmodules /' "${TMPDIR}/version.cfg"

# The locale and the time zone go in as live-config leaves them on a first
# boot, with its state files, so it skips both on every pod start: generating
# them was most of what that service took.
#
# The units are enabled by their symlinks, as systemctl enable would leave them.
guestfish --rw -a "$QCOW2" -m /dev/sda3 <<EOF
mkdir-p ${RW}/usr/local/bin
upload kubendt-seed ${RW}/usr/local/bin/kubendt-seed
chmod 0755 ${RW}/usr/local/bin/kubendt-seed
upload kubendt-sshd-port ${RW}/usr/local/bin/kubendt-sshd-port
chmod 0755 ${RW}/usr/local/bin/kubendt-sshd-port
upload iperf3 ${RW}/usr/local/bin/iperf3
chmod 0755 ${RW}/usr/local/bin/iperf3

mkdir-p ${RW}/etc/kubendt
upload kubendt-sshd_config ${RW}/etc/kubendt/sshd_config
chmod 0644 ${RW}/etc/kubendt/sshd_config
upload kubendt-nat-in.nft ${RW}/etc/kubendt/nat-in.nft
chmod 0644 ${RW}/etc/kubendt/nat-in.nft

mkdir-p ${RW}/etc/systemd/system/sysinit.target.wants
mkdir-p ${RW}/etc/systemd/system/multi-user.target.wants
upload kubendt-seed.service ${RW}/etc/systemd/system/kubendt-seed.service
chmod 0644 ${RW}/etc/systemd/system/kubendt-seed.service
ln-sf /etc/systemd/system/kubendt-seed.service ${RW}/etc/systemd/system/sysinit.target.wants/kubendt-seed.service
upload kubendt-sshd-port.service ${RW}/etc/systemd/system/kubendt-sshd-port.service
chmod 0644 ${RW}/etc/systemd/system/kubendt-sshd-port.service
ln-sf /etc/systemd/system/kubendt-sshd-port.service ${RW}/etc/systemd/system/multi-user.target.wants/kubendt-sshd-port.service
upload kubendt-nat-in.service ${RW}/etc/systemd/system/kubendt-nat-in.service
chmod 0644 ${RW}/etc/systemd/system/kubendt-nat-in.service
ln-sf /etc/systemd/system/kubendt-nat-in.service ${RW}/etc/systemd/system/multi-user.target.wants/kubendt-nat-in.service

${GRUB_UPLOADS}
upload ${TMPDIR}/version.cfg ${VERCFG}

mkdir-p ${RW}/usr/lib/locale
upload locale-archive ${RW}/usr/lib/locale/locale-archive
chmod 0644 ${RW}/usr/lib/locale/locale-archive
mkdir-p ${RW}/etc/default
upload locale.gen ${RW}/etc/locale.gen
chmod 0644 ${RW}/etc/locale.gen
write ${RW}/etc/default/locale "LANG=en_US.UTF-8\n"
write ${RW}/etc/timezone "Etc/UTC\n"
ln-sf /usr/share/zoneinfo/Etc/UTC ${RW}/etc/localtime
mkdir-p ${RW}/var/lib/live/config
touch ${RW}/var/lib/live/config/locales
touch ${RW}/var/lib/live/config/tzdata
EOF

echo "Done."
