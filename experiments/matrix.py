#!/usr/bin/env python3
"""The test matrix: what an event does to each kind of node, and whether the lab is whole after it.

One lab with a node of every kind. Each has a neighbour on its own worker and one on another, so
both a veth and a VXLAN link reach it, and a third host that a link is given to and taken from
while everything runs. Where the cluster takes link kinds the VXLAN link is an ethernet one, whose
10 Mbit/s the daemon must show on both ends after every event. Each event is taken through each kind, and after every event the same four
things are checked on every kind: the wiring and what the Meshnet daemon says of it, what the node
was configured with, the traffic through it, and that nothing was left behind.

It is not the regression: that one walks the examples as a user would, this one walks the events.
It needs a cluster and a backend, so it is not part of CI.

  python3 matrix.py                              # every kind whose image the cluster has, the events any cluster takes
  python3 matrix.py --kinds host,frr,vyos        # some kinds
  python3 matrix.py --events deploy,link,restart # some events
  python3 matrix.py --nodes ssh                  # also the event that needs the workers (a container stopped)
  python3 matrix.py --daemon --move              # also the events that reach beyond the lab (see --help)
  python3 matrix.py --reboot 'ssh {} sudo reboot' # and the first worker restarted, with every pod on it
  python3 matrix.py --keep                       # leave the lab deployed

Environment: KUBENDT_URL, KUBENDT_PASSWORD or KUBENDT_TOKEN, KUBECONFIG and KUBECTL_CONTEXT."""
import json
import os
import re
import shlex
import subprocess
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import common as C

P4_FILE = os.path.join(C.EXAMPLES, "11-test-p4", "files", "basic.json")
VM_IFACE = lambda pod, cmd: f"ssh_qemu {json.dumps(cmd)}"

# role: how its neighbours reach each other through it. end: they reach the node itself; l3: it
# routes between their subnets; l2: it bridges one subnet; p4: it forwards by table, as basic.p4.
KINDS = {
    "host": dict(id="ho", role="end", spec={"image": C.HOST_IMAGE, "type": "host", "commands": C.SLEEP}),
    "lrouter": dict(id="lr", role="l3", spec={"image": C.HOST_IMAGE, "type": "router", "driver": "LinuxRouterDriver"}),
    "frr": dict(id="fr", role="l3", spec={"image": C.FRR_IMAGE, "type": "router", "driver": "FRRRouterDriver"}),
    "bridge": dict(id="br", role="l2", spec={"image": C.HOST_IMAGE, "type": "switch", "driver": "LinuxSwitchDriver"}),
    "ovs": dict(id="ov", role="l2", spec={"image": "ghcr.io/emigcm98/kubendt-ovs:3.7.1", "type": "switch", "driver": "OpenVSwitchDriver"}),
    "p4": dict(id="p4", role="p4", spec={"image": "ghcr.io/emigcm98/kubendt-p4:1.15.8", "type": "switch", "driver": "P4SwitchDriver"}),
    "vyos": dict(id="vy", role="l3", vm=True, spec={"image": C.site_image("localhost/vyos-router:dev"), "type": "router", "driver": "VyOSRouterDriver"}),
    "exos": dict(id="ex", role="l2", vm=True, spec={"image": C.site_image("localhost/exos-switch:dev"), "type": "switch", "driver": "EXOSSwitchDriver"}),
}
EVENTS = ["deploy", "link", "shaping", "attributes", "restart", "deleted", "evicted", "container", "moved", "daemon", "reboot", "interface"]
# container, moved, daemon and reboot only run when asked for (--nodes, --move, --daemon, --reboot):
# the first needs the workers, the others reach beyond the lab. interface only by name in --events:
# it deletes an interface inside each node, which only a backend that watches interfaces puts right.


class Lab:
    def __init__(self, cl, ns, kinds, w_near, w_far, nodes="", reboot_cmd=""):
        self.cl, self.ns, self.kinds, self.near, self.far, self.nodes, self.reboot_cmd = cl, ns, kinds, w_near, w_far, nodes, reboot_cmd
        self.linked = set()  # the kinds whose third host is linked now
        self.moved = False  # the nodes under test sit on the far worker
        meshnet = (cl.cluster_status()[1] or {}).get("meshnet") or {}
        self.fork = meshnet.get("path") == "fork"
        self.cable = self.fork and bool((cl.api("GET", "/network/link-kinds")[1] or {}).get("supported"))
        C.log(f"Meshnet: {meshnet.get('flavour')} {meshnet.get('image')}, the {meshnet.get('path')} path{', link kinds' if self.cable else ''}")
        self.grid = {}  # event -> kind -> list of what failed
        self.extras = {}  # pod -> the interfaces it has that no link declares, read after the deploy
        self.indexes = {}  # pod -> (its uid, the index of each of its interfaces), as last seen

    # -- naming and addressing ------------------------------------------------
    def k(self, kind):
        return KINDS[kind]["id"]

    def port(self, kind, n):
        """The node under test's name for its nth link end: an EXOS switch names them after its ports."""
        return f"port{n}" if kind == "exos" else f"eth{n}"

    def pod(self, kind, who=""):
        return f"{self.k(kind)}{who}-0"

    def net(self, kind):
        return 21 + list(KINDS).index(kind)

    def host_ip(self, kind, who):
        """The address of neighbour a, b or c of a kind."""
        n = self.net(kind)
        if KINDS[kind]["role"] == "l2":
            return f"10.{n}.1.{10 + 'abc'.index(who)}"
        if KINDS[kind]["role"] == "p4":
            return f"10.{n}.{1 + 'abc'.index(who)}.{1 + 'abc'.index(who)}"
        return f"10.{n}.{1 + 'abc'.index(who)}.10"

    def node_ip(self, kind, who):
        """The address the node under test has towards neighbour a, b or c, where it has one."""
        return f"10.{self.net(kind)}.{1 + 'abc'.index(who)}.1" if KINDS[kind]["role"] in ("end", "l3") else ""

    def mac(self, kind, who):
        return f"08:00:00:{self.net(kind):02x}:00:{1 + 'abc'.index(who):02x}"

    def link(self, kind, who):
        iface = self.port(kind, 1 + 'abc'.index(who))
        peer_ip = self.node_ip(kind, who)
        link = {"node": self.pod(kind, who), "localIntf": "eth1", "peerNode": self.pod(kind), "peerIntf": iface,
                "localIp": f"{self.host_ip(kind, who)}/24", "peerIp": f"{peer_ip}/24" if peer_ip else ""}
        if who == "b" and self.cable:
            link["kind"] = "ethernet"
        return link

    def ifaces(self, kind):
        return [self.port(kind, 1), self.port(kind, 2)] + ([self.port(kind, 3)] if kind in self.linked else [])

    # -- the lab ---------------------------------------------------------------
    def topology(self):
        nodes, links = [], []
        for kind in self.kinds:
            nodes.append(dict(KINDS[kind]["spec"], name=self.k(kind), replicas=1, nodeName=self.near))
            for who, worker in (("a", self.near), ("b", self.far), ("c", self.far)):
                nodes.append({"name": self.k(kind) + who, "image": C.HOST_IMAGE, "type": "host", "replicas": 1, "commands": C.SLEEP, "nodeName": worker})
            links += [self.link(kind, "a"), self.link(kind, "b")]
        return {"nodes": nodes, "links": links}

    def host_actions(self, kind, who):
        """What a neighbour needs to use the node: a gateway, and for P4 the tutorials' fixed MACs."""
        role, n = KINDS[kind]["role"], self.net(kind)
        if role == "l3":
            return [{"type": "set_default_route", "gateway": self.node_ip(kind, who)}]
        if role == "p4":
            gw = f"10.{n}.{1 + 'abc'.index(who)}.254"
            return [{"type": "set_mac", "iface": "eth1", "mac": self.mac(kind, who)}, {"type": "set_default_route", "gateway": gw},
                    {"type": "add_static_neighbor", "iface": "eth1", "neighbor": gw, "mac": f"08:00:00:{n:02x}:ff:00"}]
        return []

    def p4_entry(self, kind, who):
        return {"type": "table_add", "table": "MyIngress.ipv4_lpm", "action": "MyIngress.ipv4_forward",
                "match": f"{self.host_ip(kind, who)}/32", "params": f"{self.mac(kind, who)} {1 + 'abc'.index(who)}"}

    def node_actions(self, kind):
        """What the node under test carries from the start, so there is something to lose."""
        role, n = KINDS[kind]["role"], self.net(kind)
        if role == "l2":
            return [{"type": "setup_bridge", "bridge": "br0", "ifaces": [self.port(kind, 1), self.port(kind, 2)]}]
        if role == "p4":
            return [{"type": "setup_bridge", "bridge": "sw", "ifaces": ["eth1", "eth2"]}, {"type": "load_program", "file": "basic.json"},
                    {"type": "table_set_default", "table": "MyIngress.ipv4_lpm", "action": "MyIngress.drop"}, self.p4_entry(kind, "a"), self.p4_entry(kind, "b")]
        if kind in ("frr", "vyos"):
            return [{"type": "ospf_add_network", "cidr": f"10.{n}.1.0/24", "ospf_area": "0"}]
        return [{"type": "add_static_route", "dst_cidr": f"10.99.{n}.0/24", "gateway": self.host_ip(kind, "a")}]

    def third_actions(self, kind):
        """What makes the link to the third host carry traffic: on a switch the port has to be put in."""
        role = KINDS[kind]["role"]
        if role == "l2":
            return [{"type": "add_interface_to_bridge", "bridge": "br0", "iface": self.port(kind, 3)}]
        if role == "p4":
            return [{"type": "add_interface_to_bridge", "bridge": "sw", "iface": "eth3"}, self.p4_entry(kind, "c")]
        if kind in ("frr", "vyos"):
            # A setting of the router's own that names the interface: it has to go with the link.
            return [{"type": "ospf_set_cost", "iface": "eth3", "cost": 30}]
        return []

    def configure(self, targets, what):
        targets = [t for t in targets if t["actions"]]
        if not targets:
            return True, ""
        st, r, _ = self.cl.configure(self.ns, {"targets": targets})
        r = r or {}
        errors = [f"{a.get('pod')}: {str(a.get('error'))[:120]}" for a in r.get("action_results") or [] if a.get("error")]
        return st == 200 and not r.get("failures"), f"{what}: {st} {errors or r.get('error') or ''}"

    # -- what must hold --------------------------------------------------------
    def sh(self, pod, cmd, timeout=40):
        return C.kexec(self.ns, pod, cmd, timeout)

    def configured(self, kind):
        """Whether the node still carries what it was told, read from the node itself."""
        pod, role, n = self.pod(kind), KINDS[kind]["role"], self.net(kind)
        want = sorted(self.ifaces(kind))
        if kind == "bridge":
            got = sorted(self.sh(pod, "ls /sys/class/net/br0/brif 2>/dev/null")[1].split())
            return got == want, f"bridge ports {got}, want {want}"
        if kind == "ovs":
            got = sorted(self.sh(pod, "ovs-vsctl list-ports br0 2>/dev/null")[1].split())
            return got == want, f"ovs ports {got}, want {want}"
        if role == "p4":
            st, r = self.cl.api("GET", f"/pods/inspect/{self.ns}/{pod}?what=p4_ports")
            up = sorted(str(row.get("interface") or row.get("iface") or row.get("name")) for row in (r or {}).get("rows") or [] if row.get("status") == "up")
            st, r = self.cl.api("GET", f"/pods/inspect/{self.ns}/{pod}?what=p4_entries")
            entries = len((r or {}).get("rows") or [])
            # One entry per neighbour and the table's default.
            return up == want and entries == len(want) + 1, f"p4 ports up {up}, want {want}; {entries} entries, want {len(want) + 1}"
        if kind == "frr":
            out = self.sh(pod, "vtysh -c 'show running-config'")[1]
            # Its ethernet link's speed, which the platform tells the router, is part of what it carries.
            told = not self.cable or bool(re.search(r"^interface eth2\n(?: .*\n)*? bandwidth 10$", out, re.M))
            has = f"network 10.{n}.1.0/24 area" in out
            return has and told, "the OSPF network in the running config" + ("" if has else " is gone") + ("" if told else "; it was not told its ethernet link's bandwidth")
        if kind == "vyos":
            out = self.sh(pod, VM_IFACE(pod, "ip -br addr; /opt/vyatta/bin/vyatta-op-cmd-wrapper show configuration commands | grep 'ospf area' || true"))[1]
            got = sorted(l.split()[0] for l in out.splitlines() if l.startswith("eth") and l.split()[0] != "eth0")
            ok = got == want and f"10.{n}.1.0/24" in out and f"10.{n}.1.1/24" in out
            return ok, f"guest interfaces {got}, want {want}; the OSPF network {'there' if f'10.{n}.1.0/24' in out.split('ospf')[-1] else 'gone'}"
        if kind == "exos":
            st, r = self.cl.api("GET", f"/pods/inspect/{self.ns}/{pod}?what=vlan_ports")
            return st == 200, f"vlan_ports {st}"
        out = self.sh(pod, "ip route")[1]
        return f"10.99.{n}.0/24 via" in out, "its static route" + ("" if f"10.99.{n}.0/24 via" in out else " is gone")

    def traffic(self, kind):
        role = KINDS[kind]["role"]
        pairs = []
        if role == "end":
            pairs = [(who, self.node_ip(kind, who)) for who in "ab"] + ([("c", self.node_ip(kind, "c"))] if kind in self.linked else [])
        else:
            pairs = [("a", self.host_ip(kind, "b"))] + ([("c", self.host_ip(kind, "a"))] if kind in self.linked else [])
        lost = [f"{self.pod(kind, who)} to {ip}" for who, ip in pairs if not C.retry(lambda: (self.sh(self.pod(kind, who), f"ping -c 2 -W 2 {ip}", 20)[0] == 0, ""), 45, every=3)[0]]
        return not lost, f"no answer: {lost}" if lost else f"{len(pairs)} path(s)"

    def daemon_rows(self):
        """What the daemon says of each pod's link ends: pod -> interface -> its status row."""
        rc, out, _ = C.kubectl(["-n", self.ns, "get", "topologies.networkop.co.uk", "-o", "json"])
        try:
            items = json.loads(out).get("items", [])
        except ValueError:
            return {}
        return {t["metadata"]["name"]: {l.get("local_intf"): l for l in (t.get("status") or {}).get("links") or []} for t in items}

    def wiring(self, kind, links, rows):
        """Every link of the kind is in the lab's links, up at both ends, and where the daemon keeps
        a status its row agrees with the pod: the transport the placement gives, the interface's
        own index."""
        here = self.far if self.moved else self.near
        want = {who: "veth" if worker == here else "vxlan" for who, worker in (("a", self.near), ("b", self.far), ("c", self.far)) if who != "c" or kind in self.linked}
        bad = []
        for who, transport in want.items():
            mine = [l for l in links if {l.get("node"), l.get("peerNode")} == {self.pod(kind, who), self.pod(kind)}]
            if len(mine) != 1:
                bad.append(f"{who}: {len(mine)} link(s)")
                continue
            l = mine[0]
            kind_of = l.get("realization")
            states = [l.get("nodeState"), l.get("peerState")]
            if kind_of != transport or any(s not in (None, "up") for s in states) or l.get("nodeError") or l.get("peerError"):
                bad.append(f"{who}: {kind_of} {states} {l.get('nodeError') or l.get('peerError') or ''}")
        extra = [l for l in links if self.pod(kind) in (l.get("node"), l.get("peerNode"))]
        if len(extra) != len(want):
            bad.append(f"{len(extra)} links on the node, want {len(want)}")
        if self.fork:
            mine = rows.get(self.pod(kind), {})
            indexes = self.indexes.get(self.pod(kind), (None, {}))[1]
            for who, transport in want.items():
                iface = self.port(kind, 1 + 'abc'.index(who))
                row = mine.get(iface)
                if not row:
                    bad.append(f"no status row for {iface}")
                    continue
                if row.get("transport") != transport or row.get("state") != "up":
                    bad.append(f"the daemon says {iface} is {row.get('transport')} {row.get('state')}, want {transport} up")
                if row.get("ifindex") is not None and iface in indexes and str(row["ifindex"]) != indexes[iface]:
                    bad.append(f"the daemon says {iface} has index {row['ifindex']}, the pod has {indexes[iface]}")
                if who == "b" and self.cable:
                    far = rows.get(self.pod(kind, "b"), {}).get("eth1") or {}
                    if row.get("peer_line_rate") != "10mbit" or far.get("peer_line_rate") != "10mbit":
                        bad.append(f"the ethernet link carries {row.get('peer_line_rate')} one way and {far.get('peer_line_rate')} the other, want 10mbit")
        return not bad, "; ".join(bad) or f"{len(want)} link(s) up"

    def interfaces(self, pod):
        return set(self.sh(pod, "ls /sys/class/net")[1].split()) - {"lo", "eth0"}

    def same_interfaces(self, kind, pods):
        """A pod that was not recreated still has the interfaces it had: the daemon making one anew
        takes with it what the node carried on it, and says nothing."""
        remade = []
        for who in ("", "a", "b", "c"):
            pod = self.pod(kind, who)
            uid = (pods.get(pod) or {}).get("metadata", {}).get("uid")
            out = self.sh(pod, "for i in /sys/class/net/eth[1-9]* /sys/class/net/port[1-9]*; do [ -e $i/ifindex ] && echo ${i##*/}=$(cat $i/ifindex); done")[1]
            now = dict(l.split("=") for l in out.split() if "=" in l and "-" not in l)
            was_uid, was = self.indexes.get(pod, (None, {}))
            if uid == was_uid:
                remade += [f"{pod} {i}" for i in now if i in was and was[i] != now[i]]
            self.indexes[pod] = (uid, now)
        return not remade, f"made anew in a pod that was not: {remade}" if remade else "the same"

    def derived(self, kind, iface):
        """The interfaces a node makes of its own for one of its links."""
        if kind == "vyos" or kind == "exos":
            return {"tap" + re.sub(r"\D", "", iface)}
        if kind == "p4":
            return {f"{iface}-tc", f"{iface}-p4"}
        return set()

    def leftovers(self, kind, pods):
        """Nothing the lab does not declare: interfaces in the pods, pods not Ready or restarted, stamps missing."""
        bad = []
        for who in ("", "a", "b", "c"):
            pod = self.pod(kind, who)
            declared = set(self.ifaces(kind)) if who == "" else ({"eth1"} if who in "ab" or kind in self.linked else set())
            want = declared | set().union(*[self.derived(kind, i) for i in declared]) if who == "" else declared
            got = self.interfaces(pod) - self.extras.get(pod, set())
            if got != want:
                bad.append(f"{pod} has {sorted(got - want) or ''} too many, lacks {sorted(want - got) or ''}")
            p = pods.get(pod)
            if not p:
                bad.append(f"{pod} is gone")
                continue
            cs = (p["status"].get("containerStatuses") or [{}])[0]
            if not cs.get("ready"):
                bad.append(f"{pod} not Ready")
            if not str((p["metadata"].get("annotations") or {}).get("kubendt/applied", "")).isdigit():
                bad.append(f"{pod} not stamped")
        return not bad, "; ".join(bad) or "clean"

    def verify(self, event, only=None):
        """The four checks on every kind, after an event."""
        pods = {p["metadata"]["name"]: p for p in C.pods_json(self.ns)}
        links = self.cl.links(self.ns) or []
        rows = self.daemon_rows() if self.fork else {}
        row = self.grid.setdefault(event, {})
        for kind in self.kinds:
            failed = []
            # The interfaces are read first: the wiring check compares the daemon's rows with them.
            # On the stock Meshnet a neighbour's end goes with the pod it faced, by design, and
            # the backend puts back what it carried: nothing to hold it to there.
            same = self.same_interfaces(kind, pods) if self.fork else (True, "")
            for name, (ok, detail) in (("wiring", self.wiring(kind, links, rows)), ("configured", self.configured(kind)), ("traffic", self.traffic(kind)), ("left behind", self.leftovers(kind, pods)),
                                       ("same interfaces", same)):
                if not ok:
                    failed.append(f"{name}: {detail}")
            row[kind] = row.get(kind, []) + failed
            C.log(f"  [{'OK ' if not failed else 'BAD'}] {event}: {kind} {'; '.join(failed)}")
        rc, out, _ = C.kubectl(["-n", self.ns, "get", "leases", "-o", "name"])
        if out.strip():
            row.setdefault("lab", []).append(f"leases left: {out.split()}")
            C.log(f"  [BAD] {event}: leases left in the namespace: {out.split()}")
        topologies = set(C.kubectl(["-n", self.ns, "get", "topologies.networkop.co.uk", "-o", "jsonpath={.items[*].metadata.name}"])[1].split())
        if topologies != set(pods):
            row.setdefault("lab", []).append(f"Topologies and pods differ: {sorted(topologies ^ set(pods))}")
            C.log(f"  [BAD] {event}: Topologies and pods differ: {sorted(topologies ^ set(pods))}")

    def fail(self, event, kind, what):
        self.grid.setdefault(event, {}).setdefault(kind, []).append(what)
        C.log(f"  [BAD] {event}: {kind} {what}")

    # -- the events ------------------------------------------------------------
    def deploy(self):
        self.cl.fresh_namespace(self.ns)
        if "p4" in self.kinds:
            self.cl.upload(self.ns, "basic.json", P4_FILE)
        st, r, took = self.cl.deploy(self.ns, self.topology())
        C.log(f"deploy {st} in {took:.0f}s {(r or {}).get('error') or ''} {[w.get('kind') for w in (r or {}).get('warnings') or []]}")
        if st != 200:
            raise SystemExit(f"the lab did not deploy: {json.dumps(r)[:600]}")
        for kind in self.kinds:
            if KINDS[kind].get("vm"):
                C.retry(lambda: (self.sh(self.pod(kind), "ssh_qemu echo ok")[0] == 0, ""), 180, every=5)
        # What each pod has of its own before anything is configured on it.
        for kind in self.kinds:
            for who in ("", "a", "b", "c"):
                pod = self.pod(kind, who)
                declared = {self.port(kind, 1), self.port(kind, 2)} if who == "" else ({"eth1"} if who in "ab" else set())
                derived = set().union(*[self.derived(kind, i) for i in declared]) if who == "" else set()
                self.extras[pod] = self.interfaces(pod) - declared - derived
        targets = []
        for kind in self.kinds:
            targets += [{"pod": self.pod(kind, who), "actions": self.host_actions(kind, who)} for who in "ab"]
            targets.append({"pod": self.pod(kind), "actions": self.node_actions(kind)})
        ok, detail = self.configure(targets, "configure")
        if not ok:
            raise SystemExit(detail)
        # A bridge and a switch make interfaces of their own when configured.
        for kind in self.kinds:
            pod = self.pod(kind)
            own = {self.port(kind, 1), self.port(kind, 2)}
            self.extras[pod] = self.interfaces(pod) - own - set().union(*[self.derived(kind, i) for i in own])
        self.verify("deploy")

    def uid(self, kind):
        return C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])["metadata"]["uid"]

    def link_event(self, suffix=""):
        """A link given to each node while it runs, then taken away."""
        added, removed = "link added" + suffix, "link removed" + suffix
        before = {kind: self.uid(kind) for kind in self.kinds}
        st, r, took = self.cl.modify(self.ns, {"add": {"links": [self.link(kind, "c") for kind in self.kinds]}})
        r = r or {}
        C.log(f"links added: modify {st} in {took:.0f}s, restarted {r.get('restarted_pods')}, warnings {[(w.get('kind'), w.get('node')) for w in r.get('warnings') or []]} {r.get('error') or ''}")
        self.linked = set(self.kinds)
        if st != 200:
            self.fail(added, "lab", f"modify {st} {r.get('error')}")
        targets = []
        for kind in self.kinds:
            targets.append({"pod": self.pod(kind, "c"), "actions": self.host_actions(kind, "c")})
            targets.append({"pod": self.pod(kind), "actions": self.third_actions(kind)})
        ok, detail = self.configure(targets, "configure the new links")
        if not ok:
            self.fail(added, "lab", detail)
        for kind in self.kinds:

            # Only KubeNDT Meshnet wires a running pod. On the stock one an end of every new
            # link is recreated, which end is the backend's to choose.
            live = kind != "exos"
            if self.fork and (self.uid(kind) == before[kind]) != live:
                self.fail(added, kind, "recreated" if live else "not recreated, and it binds its interfaces at start")
        self.verify(added)
        # A table entry names a port by its number, so it is the user's to take out with the link.
        self.configure([{"pod": self.pod(kind), "actions": [{"type": "table_delete", "table": "MyIngress.ipv4_lpm", "match": f"{self.host_ip(kind, 'c')}/32"}]}
                        for kind in self.kinds if KINDS[kind]["role"] == "p4"], "the entry of the third host")
        before = {kind: self.uid(kind) for kind in self.kinds}
        st, r, took = self.cl.modify(self.ns, {"delete": {"links": [self.link(kind, "c") for kind in self.kinds]}})
        r = r or {}
        C.log(f"links removed: modify {st} in {took:.0f}s, restarted {r.get('restarted_pods')}, warnings {[(w.get('kind'), w.get('node')) for w in r.get('warnings') or []]} {r.get('error') or ''}")
        self.linked = set()
        if st != 200:
            self.fail(removed, "lab", f"modify {st} {r.get('error')}")
        for kind in self.kinds:

            if self.fork and (self.uid(kind) == before[kind]) != (kind != "exos"):
                self.fail(removed, kind, "recreated")
            if [w for w in r.get("warnings") or [] if w.get("node") == self.pod(kind) and w.get("kind") in ("interface_not_released", "interface_not_attached")]:
                self.fail(removed, kind, "the node did not let the interface go")
        # A router's OSPF still takes a change once the link is gone with what was set on it: a
        # guest left naming the interface refuses every commit of the protocol.
        for kind in self.kinds:
            if kind in ("frr", "vyos"):
                for action in ({"type": "ospf_set_cost", "iface": "eth1", "cost": 20}, {"type": "ospf_remove_cost", "iface": "eth1"}):
                    ok, detail = self.configure([{"pod": self.pod(kind), "actions": [action]}], "OSPF after the link went")
                    if not ok:
                        self.fail(removed, kind, detail)
        self.verify(removed)

    def shaping(self):
        """A delay on a running link, seen in the round trip, and gone again: on the host's end of
        each link, then on the node's own, where the del runs in a pod of every kind."""
        for what, end, iface in (("shaping", lambda kind: self.pod(kind, "a"), lambda kind: "eth1"),
                                 ("shaping the node's end", lambda kind: self.pod(kind), lambda kind: self.port(kind, 1))):
            def trip(kind):
                dst = self.node_ip(kind, "a") if KINDS[kind]["role"] == "end" else self.host_ip(kind, "b")
                out = self.sh(self.pod(kind, "a"), f"ping -c 3 -W 2 {dst} | tail -1", 20)[1]
                found = re.search(r"= *[\d.]+/([\d.]+)/", out)
                return float(found.group(1)) if found else 0
            targets = [{"pod": end(kind), "actions": [{"type": "add_qdisc", "iface": iface(kind), "tcparams": {"delay": "40ms"}}]} for kind in self.kinds]
            ok, detail = self.configure(targets, what)
            for kind in self.kinds:
                def slow():
                    avg = trip(kind)
                    return avg >= 35, f"round trip {avg} ms"
                good, det, _ = C.retry(slow, 30, every=3)
                if not ok or not good:
                    self.fail("shaping", kind, f"{what}: {detail if not ok else ''} the delay does not show: {det}")
            ok, detail = self.configure([{"pod": end(kind), "actions": [{"type": "del_qdisc", "iface": iface(kind)}]} for kind in self.kinds], "un" + what)
            if not ok:
                self.fail("shaping", "lab", detail)
            for kind in self.kinds:
                def quick():
                    avg = trip(kind)
                    return 0 < avg < 35, f"round trip {avg} ms"
                good, det, _ = C.retry(quick, 30, every=3)
                if not good:
                    self.fail("shaping", kind, f"{what}: the delay stays after the del: {det}")
        self.verify("shaping")

    def attributes(self):
        """A running link given another MTU and one of its ends a second address, then both put back:
        the interfaces stay the ones they were."""
        ends = {kind: [(self.pod(kind, "b"), "eth1"), (self.pod(kind), self.port(kind, 2))] for kind in self.kinds}
        extra = {kind: f"10.{self.net(kind)}.9.10/24" for kind in self.kinds}

        def mtus(kind):
            return [self.sh(pod, f"cat /sys/class/net/{iface}/mtu")[1].strip() for pod, iface in ends[kind]]

        def send(what, mtu, action):
            body = {"links": [{"node": self.pod(kind, "b"), "localIntf": "eth1", "mtu": mtu} for kind in self.kinds],
                    "targets": [{"pod": self.pod(kind, "a"), "actions": [{"type": action, "iface": "eth1", "cidr": extra[kind]}]} for kind in self.kinds]}
            st, r, _ = self.cl.configure(self.ns, body)
            r = r or {}
            if st != 200 or r.get("failures"):
                self.fail(what, "lab", f"{st} {json.dumps(r.get('errors') or r.get('error') or '')[:300]}")

        before = {kind: mtus(kind) for kind in self.kinds}
        send("attributes", 1300, "set_ip")
        rows = self.daemon_rows() if self.fork else {}
        for kind in self.kinds:
            def applied():
                got = mtus(kind)
                has = extra[kind] in self.sh(self.pod(kind, "a"), "ip -o addr show dev eth1")[1]
                return got == ["1300", "1300"] and has, f"MTU {got}, the address {'there' if has else 'missing'}"
            ok, detail, _ = C.retry(applied, 20, every=2)
            if not ok:
                self.fail("attributes", kind, detail)
            row = rows.get(self.pod(kind), {}).get(self.port(kind, 2)) or {}
            if self.fork and row.get("mtu") not in (None, 1300):
                self.fail("attributes", kind, f"the daemon says {self.port(kind, 2)} has MTU {row.get('mtu')}")
        self.verify("attributes")
        send("attributes back", 0, "remove_ip")
        for kind in self.kinds:
            def back():
                got = mtus(kind)
                has = extra[kind] in self.sh(self.pod(kind, "a"), "ip -o addr show dev eth1")[1]
                return got == before[kind] and not has, f"MTU {got}, was {before[kind]}, the address {'still there' if has else 'gone'}"
            ok, detail, _ = C.retry(back, 20, every=2)
            if not ok:
                self.fail("attributes back", kind, detail)
        self.verify("attributes back")

    def restart(self):
        for kind in self.kinds:
            st, r, took = self.cl.restart(self.ns, self.pod(kind))
            if st != 200:
                self.fail("restart", kind, f"{st} {(r or {}).get('error')}")
        self.verify("restart")

    def recreated(self, event, act):
        """An event that makes Kubernetes recreate each node behind KubeNDT's back, which has to put it right."""
        before = {kind: self.uid(kind) for kind in self.kinds}
        for kind in self.kinds:
            act(self.pod(kind))
        for kind in self.kinds:
            def back():
                p = C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])
                stamp = str((p["metadata"].get("annotations") or {}).get("kubendt/applied", ""))
                return p["metadata"]["uid"] != before[kind] and stamp.isdigit(), f"stamp {stamp or 'none'}"
            ok, det, waited = C.retry(back, 420, every=5)
            if not ok:
                self.fail(event, kind, f"not recovered after {waited:.0f}s: {det}")
        self.verify(event)

    def on_worker(self, worker, cmd):
        """A command on a worker, as root: over ssh to its name, in the node's container on a kind
        cluster, or through a prefix of one's own where {} is the worker."""
        if self.nodes == "ssh":
            argv = ["ssh", "-o", "BatchMode=yes", worker, f"sudo sh -c {json.dumps(cmd)}"]
        elif self.nodes == "docker":
            argv = ["docker", "exec", worker, "sh", "-c", cmd]
        else:
            argv = shlex.split(self.nodes.replace("{}", worker)) + [f"sh -c {json.dumps(cmd)}"]
        return subprocess.run(argv, capture_output=True, text=True, timeout=180)

    def container(self):
        """The node's container stopped on its worker: the kubelet starts it again in the same pod,
        and what it lost has to come back, by a new stamp or by a new pod."""
        before = {}
        for kind in self.kinds:
            p = C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])
            cs = p["status"]["containerStatuses"][0]
            before[kind] = (p["metadata"]["uid"], cs["restartCount"])
            self.on_worker(p["spec"]["nodeName"], f"crictl stop {cs['containerID'].split('//')[1]}")
        for kind in self.kinds:
            def right():
                p = C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])
                cs = (p["status"].get("containerStatuses") or [{}])[0]
                stamp = str((p["metadata"].get("annotations") or {}).get("kubendt/applied", ""))
                new = p["metadata"]["uid"] != before[kind][0]
                again = cs.get("restartCount", 0) > before[kind][1] and stamp == str(cs.get("restartCount"))
                return bool(cs.get("ready")) and stamp.isdigit() and (new or again), f"{'a new pod' if new else 'the same pod'}, restarts {cs.get('restartCount')}, stamp {stamp or 'none'}"
            ok, det, waited = C.retry(right, 420, every=5)
            C.log(f"  container stopped: {kind} {det} after {waited:.0f}s")
            if not ok:
                self.fail("container stopped", kind, f"not put right: {det}")
        self.verify("container stopped")

    def move(self):
        """Each node to the other worker and back: its StatefulSet pinned there and its pod deleted,
        so every one of its links changes transport. KubeNDT has no move of its own, this is what a
        pod set free by a worker's loss goes through."""
        for there, name in ((self.far, "moved away"), (self.near, "moved back")):
            self.moved = there == self.far and self.near != self.far
            for kind in self.kinds:
                patch = json.dumps({"spec": {"template": {"spec": {"nodeName": there}}}})
                C.kubectl(["-n", self.ns, "patch", "statefulset", self.k(kind), "--type=merge", "-p", patch])
            self.recreated(name, lambda pod: C.kubectl(["-n", self.ns, "delete", "pod", pod, "--wait=false"]))
            for kind in self.kinds:
                on = C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])["spec"].get("nodeName")
                if on != there:
                    self.fail(name, kind, f"on {on}, not on {there}")

    def daemon(self):
        """The Meshnet daemon restarted on every worker under the running lab, and a link added after."""
        rc, out, _ = C.kubectl(["get", "daemonsets", "-A", "-o", "jsonpath={range .items[*]}{.metadata.namespace} {.metadata.name}{'\\n'}{end}"])
        found = [l.split() for l in out.splitlines() if "meshnet" in l]
        if not found:
            self.fail("daemon restarted", "lab", "no Meshnet DaemonSet found")
            return
        ns, name = found[0]
        C.kubectl(["-n", ns, "rollout", "restart", f"daemonset/{name}"])
        rc, out, err = C.kubectl(["-n", ns, "rollout", "status", f"daemonset/{name}", "--timeout=240s"], timeout=260)
        C.log(f"  {ns}/{name}: {(out or err).strip().splitlines()[-1] if (out or err).strip() else rc}")
        self.verify("daemon restarted")
        self.link_event(suffix=" after the daemon's restart")

    def reboot(self):
        """The worker the nodes under test run on, rebooted: every pod on it comes back in a new
        sandbox with nothing of what it carried, and the backend has to put each right."""
        # What ran there before, to tell the pods that went through it from a listing not yet caught up.
        before = {p["metadata"]["name"]: (p["metadata"]["uid"], (p["status"].get("containerStatuses") or [{}])[0].get("restartCount", 0))
                  for p in C.pods_json(self.ns) if p["spec"].get("nodeName") == self.near}
        subprocess.run(shlex.split(self.reboot_cmd.replace("{}", self.near)), capture_output=True, text=True, timeout=600)
        ready = lambda: next((c["status"] for c in C.kubectl_json(["get", "node", self.near])["status"]["conditions"] if c["type"] == "Ready"), "") == "True"
        gone, _, waited = C.retry(lambda: (not ready(), ""), 180, every=3)
        C.log(f"  {self.near} {'went NotReady' if gone else 'never showed NotReady'} after {waited:.0f}s")
        back, _, waited = C.retry(lambda: (ready(), ""), 900, every=5)
        C.log(f"  {self.near} {'Ready again' if back else 'not back'} after {waited:.0f}s")
        if not back:
            self.fail("worker rebooted", "lab", f"{self.near} did not come back")
            return

        def right():
            waiting = []
            for p in C.pods_json(self.ns):
                name, cs = p["metadata"]["name"], (p["status"].get("containerStatuses") or [{}])[0]
                stamp = str((p["metadata"].get("annotations") or {}).get("kubendt/applied", ""))
                through = name not in before or (p["metadata"]["uid"], cs.get("restartCount", 0)) != before[name]
                if not through or not cs.get("ready") or stamp != str(cs.get("restartCount")):
                    waiting.append(name)
            return not waiting, f"still not right: {waiting}"
        ok, det, waited = C.retry(right, 1200, every=10)
        C.log(f"  every pod of the lab Ready and stamped at its restart count after {waited:.0f}s {'' if ok else det}")
        if not ok:
            self.fail("worker rebooted", "lab", det)
        self.verify("worker rebooted")

    def interface(self):
        """An interface deleted inside each node, as a hand in its shell would: the daemon makes it
        again at once, and what the node carried on it has to come back too."""
        before = {kind: self.uid(kind) for kind in self.kinds}
        for kind in self.kinds:
            self.sh(self.pod(kind), f"ip link del {self.port(kind, 1)}")
        # The backend has each node recreated and puts its configuration back.
        for kind in self.kinds:
            def back():
                p = C.kubectl_json(["-n", self.ns, "get", "pod", self.pod(kind)])
                stamp = str((p["metadata"].get("annotations") or {}).get("kubendt/applied", ""))
                ready = (p["status"].get("containerStatuses") or [{}])[0].get("ready")
                return p["metadata"]["uid"] != before[kind] and stamp.isdigit() and bool(ready), "the same pod still" if p["metadata"]["uid"] == before[kind] else f"a new pod, stamp {stamp or 'none'}"
            ok, det, waited = C.retry(back, 240, every=5)
            C.log(f"  interface deleted: {kind} {det} after {waited:.0f}s")
            if not ok:
                self.fail("interface deleted", kind, det)
        self.verify("interface deleted")

    def deleted(self):
        self.recreated("deleted behind", lambda pod: C.kubectl(["-n", self.ns, "delete", "pod", pod, "--wait=false"]))

    def evicted(self):
        def evict(pod):
            body = json.dumps({"apiVersion": "policy/v1", "kind": "Eviction", "metadata": {"name": pod, "namespace": self.ns}})
            C.kubectl(["create", "--raw", f"/api/v1/namespaces/{self.ns}/pods/{pod}/eviction", "-f", "-"], input_text=body)
        self.recreated("evicted", evict)


def main():
    p = C.base_parser(__doc__.split("\n")[0])
    p.add_argument("--namespace", default="matrix")
    p.add_argument("--kinds", default="", help="comma separated, of: " + ", ".join(KINDS) + " (default: all but exos)")
    p.add_argument("--events", default="", help="comma separated, of: " + ", ".join(EVENTS))
    p.add_argument("--exos", action="store_true", help="also the EXOS switch, which takes minutes to boot")
    p.add_argument("--nodes", default="", help="how to run a command on a worker, for the container event: ssh (to its name, with sudo), docker (docker exec, a kind cluster here), or a prefix where {} is the worker, as 'ssh host docker exec {}'")
    p.add_argument("--move", action="store_true", help="also move each node to the other worker and back")
    p.add_argument("--daemon", action="store_true", help="also restart the Meshnet daemon on every worker, which every lab of the cluster goes through")
    p.add_argument("--reboot", default="", metavar="COMMAND", help="also restart the first worker with this command, {} being the worker, as 'ssh {} sudo reboot' or 'docker restart {}': every pod on it goes down, the lab's or not")
    args = p.parse_args()
    cl = C.client_from(args)
    kinds = [k for k in (args.kinds.split(",") if args.kinds else KINDS) if k in KINDS and (k != "exos" or args.exos or args.kinds)]
    asked = {"container": bool(args.nodes), "moved": args.move, "daemon": args.daemon, "reboot": bool(args.reboot), "interface": "interface" in args.events}
    events = [e for e in (args.events.split(",") if args.events else EVENTS) if e in EVENTS and asked.get(e, True)]
    # A one-node cluster's only node is its control plane too.
    workers = C.workers() or sorted(n["metadata"]["name"] for n in C.kubectl_json(["get", "nodes"]).get("items", []))
    near, far = workers[0], workers[-1]
    if near == far:
        C.log("one worker: every link is a veth, the VXLAN half of the matrix is not run here")
    C.log(f"kinds {kinds}, events {events}, the nodes on {near}, the far neighbours on {far}")
    lab = Lab(cl, args.namespace, kinds, near, far, args.nodes, args.reboot)
    lab.deploy()
    steps = {"link": lab.link_event, "shaping": lab.shaping, "attributes": lab.attributes, "restart": lab.restart, "deleted": lab.deleted, "evicted": lab.evicted,
             "container": lab.container, "moved": lab.move, "daemon": lab.daemon, "reboot": lab.reboot, "interface": lab.interface}
    for event in events:
        if event in steps:
            C.log(f"===== {event} =====")
            steps[event]()
    C.log("===== the matrix =====")
    bad = 0
    for event, row in lab.grid.items():
        for kind in kinds + ["lab"]:
            if kind in row:
                bad += bool(row[kind])
                if row[kind]:
                    C.log(f"{event:16} {kind:8} {'; '.join(row[kind])[:400]}")
        C.log(f"{event:16} " + " ".join(f"{kind}:{'ok' if not row.get(kind) else 'BAD'}" for kind in kinds))
    if not args.keep:
        cl.drop_namespace(args.namespace)
    C.log(f"done: {bad} cell(s) bad")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
