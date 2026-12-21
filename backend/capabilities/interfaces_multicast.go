package capabilities

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// MulticastReceiverCapable is a node that joins multicast groups as a host
// does, with a receiver: a process that listens for the group on an
// interface, which is what makes the node a member, and counts what each
// stream sent to the group brought.
type MulticastReceiverCapable interface {
	MulticastJoin(iface, group string) [][]string
	MulticastLeave(iface, group string) [][]string
}

// MulticastPort is the UDP port every receiver listens on, iperf's own.
const MulticastPort = 5001

// The groups of 224.0.0.0/24 never leave their network, no router forwards
// them, and a host is in the first of them without asking.
func multicastGroup(a types.ActionEntry) (string, error) {
	ip := net.ParseIP(a.MulticastGroup).To4()
	if ip == nil || !ip.IsMulticast() || ip.IsLinkLocalMulticast() {
		return "", fmt.Errorf("%s: multicast_group is an IPv4 group a router forwards, from 224.0.1.0 to 239.255.255.255, got %q", a.Type, a.MulticastGroup)
	}
	return ip.String(), nil
}

func keyMulticastGroup(a types.ActionEntry) string { return a.Iface + " " + a.MulticastGroup }

func init() {
	actions.Register[MulticastReceiverCapable](
		actions.Capability{ID: "MulticastReceiverCapable", Family: actions.FamilyInterfaces, Label: "Multicast receiver", Description: "A node that joins multicast groups over IPv4: a receiver listens for the group on an interface, UDP port 5001, which makes the node a member its router hears, and counts the datagrams of each stream sent to the group. It runs iperf 2, in the toolbox when the image has none."},
		actions.Action[MulticastReceiverCapable]{Type: "multicast_join", Label: "Join group", Params: actions.P(actions.Iface, actions.MulticastGroup), State: "multicast_group", Key: keyMulticastGroup,
			Run: func(c MulticastReceiverCapable, a types.ActionEntry) ([][]string, error) {
				group, err := multicastGroup(a)
				if err != nil {
					return nil, err
				}
				return c.MulticastJoin(a.Iface, group), nil
			}},
		actions.Action[MulticastReceiverCapable]{Type: "multicast_leave", Label: "Leave group", Params: actions.P(actions.Iface, actions.MulticastGroup), State: "multicast_group", Key: keyMulticastGroup, Clears: true,
			Run: func(c MulticastReceiverCapable, a types.ActionEntry) ([][]string, error) {
				group, err := multicastGroup(a)
				if err != nil {
					return nil, err
				}
				return c.MulticastLeave(a.Iface, group), nil
			}},
	)
}

// MulticastReceiverBase is the receiver of a Linux node, iperf 2 as a UDP
// server bound to the group on the interface, which runs in the toolbox
// when the image has none. Its files are named after it, which is also what
// sends every command of a receiver to the same container.
type MulticastReceiverBase struct{}

const multicastFiles = "/tmp/kubendt-mcast"

// multicastStop ends the receiver of $f and waits for it: iperf takes a
// moment over a signal, and does not always go.
const multicastStop = `if [ -f $f.pid ]; then p=$(cat $f.pid); kill "$p" 2>/dev/null; n=0; while kill -0 "$p" 2>/dev/null && [ $n -lt 15 ]; do sleep 0.2; n=$((n+1)); done; kill -9 "$p" 2>/dev/null; fi; rm -f $f.pid $f.log`

// MulticastJoin starts a receiver in the place of one that was there: an
// interface made anew under its name has lost the membership, which only a
// new receiver takes again.
func (MulticastReceiverBase) MulticastJoin(iface, group string) [][]string {
	return [][]string{{"sh", "-c", "i=" + iface + "; g=" + group + "; f=" + multicastFiles + "-$i-$g\n" +
		`ip link show "$i" >/dev/null 2>&1 || { echo "$i is not an interface of the node"; exit 1; }` + "\n" +
		multicastStop + "\n" +
		`nohup iperf -s -u -B "$g%$i" -y C > $f.log 2>&1 < /dev/null &` + "\n" +
		`echo $! > $f.pid; sleep 0.5` + "\n" +
		`kill -0 "$(cat $f.pid)" 2>/dev/null || { echo "the receiver of $g did not start on $i: $(cat $f.log)"; rm -f $f.pid $f.log; exit 1; }`}}
}

func (MulticastReceiverBase) MulticastLeave(iface, group string) [][]string {
	return [][]string{{"sh", "-c", "f=" + multicastFiles + "-" + iface + "-" + group + "; " + multicastStop}}
}

// ReleaseReceivers is for an interface that went with receivers on it, which
// would stay listening on nothing.
func (MulticastReceiverBase) ReleaseReceivers(iface string) [][]string {
	return [][]string{{"sh", "-c", `for p in ` + multicastFiles + `-` + iface + `-*.pid; do [ -f "$p" ] || continue; f=${p%.pid}; ` + multicastStop + `; done`}}
}

// multicastRead prints, per receiver that runs on an interface still there,
// a line with its interface and its group and then what it wrote, a line of
// CSV per stream that ended.
var multicastRead = []string{"sh", "-c", `for p in ` + multicastFiles + `-*.pid; do [ -f "$p" ] || continue; f=${p%.pid}; k=${f#` + multicastFiles + `-}; ` +
	`kill -0 "$(cat $p)" 2>/dev/null || continue; [ -d "/sys/class/net/${k%-*}" ] || continue; echo "== ${k%-*} ${k##*-}"; cat $f.log 2>/dev/null; done`}

// MulticastGroups lists the groups the node is a member of through a
// receiver, with what the streams to each brought.
func (MulticastReceiverBase) MulticastGroups(namespace, pod string) (Rows, error) {
	out, err := netnsReader(namespace, pod)(multicastRead)
	if err != nil {
		return nil, err
	}
	return parseMulticastGroups(string(out)), nil
}

// A stream's line: time, source, its port, group, port, id, interval, bytes,
// bits per second, jitter, lost, total, and two more.
func parseMulticastGroups(out string) Rows {
	rows := Rows{}
	var cur map[string]string
	var streams, received, lost int
	flush := func() {
		if cur != nil {
			cur["streams"], cur["received"], cur["lost"] = strconv.Itoa(streams), strconv.Itoa(received), strconv.Itoa(lost)
			rows = append(rows, cur)
		}
		cur, streams, received, lost = nil, 0, 0, 0
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if f := strings.Fields(line); len(f) == 3 && f[0] == "==" {
			flush()
			cur = map[string]string{"interface": f[1], "group": f[2], "source": ""}
			continue
		}
		f := strings.Split(line, ",")
		if cur == nil || len(f) < 12 {
			continue
		}
		gone, err1 := strconv.Atoi(f[10])
		total, err2 := strconv.Atoi(f[11])
		if err1 != nil || err2 != nil {
			continue
		}
		streams, received, lost = streams+1, received+total-gone, lost+gone
		cur["source"] = f[1]
	}
	flush()
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i]["interface"] != rows[j]["interface"] {
			return rows[i]["interface"] < rows[j]["interface"]
		}
		return rows[i]["group"] < rows[j]["group"]
	})
	return rows
}
