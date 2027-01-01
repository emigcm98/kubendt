#!/usr/bin/env python3
"""End-to-end regression over the shipped examples, following their READMEs.

Each example is deployed into the namespace its README uses, configured, checked
(pings, OSPF adjacencies, DNS, HTTP, 5G registration, mounts), restarted through the
API to exercise replay, and torn down. Results go to results/regression/<stamp>/
with one row per check. The `checks` block deploys and modifies a lab of two hosts
of its own. The last blocks sign in as accounts they create and need the admin's
password, not a token: `users` (the password policy, a quota, sharing by level) and
`registries` (images of a private registry the run starts on a worker). It is the gate before tagging a release and it needs a cluster, so it is not
part of CI.

  python3 regression.py            # all of them, then the checks, the accounts and the registries
  python3 regression.py 2 3        # a subset
  python3 regression.py checks     # what a deploy and a modify refuse and what a scale keeps, on a lab of two hosts
  python3 regression.py users      # accounts, levels and quotas on a lab of two hosts
  python3 regression.py registries # who may use a private registry, and a lab that pulls from it
  KEEP=5 ...                       # leave example 5 deployed
  SKIP_RAW=1 ...                   # skip the raw kubectl delete of example 3 (a backend with KUBENDT_RECOVERY=off)
  SITE_IMAGES=registry/path ...    # the images each site builds (localhost/...) from a private registry added in the Settings page
  EXTERNAL_FROM=local,h1,h2 ...    # this machine or ssh hosts that reach the uplinks of examples 4 and 6, to get their published web from outside

Example 5 (Open5GS) applies network_conf.json and then subscriber_conf.json, and
never restarts amf-0 (the core keeps no UE state, a restarted AMF strands the UE)."""
import glob
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request

import common as C

EX = C.EXAMPLES
client = None


def log(msg):
    C.log(msg)


def api(method, path, body=None, raw=None, ctype="application/json", timeout=900):
    return client.api(method, path, body=body, raw=raw, ctype=ctype, timeout=timeout)


def upload(ns, relpath, localfile):
    return client.upload(ns, relpath, localfile)


def import_zip(ns, zipfile):
    return client.import_zip(ns, zipfile)


def kexec(ns, pod, cmd, timeout=60):
    return C.kexec(ns, pod, cmd, timeout=timeout)


def toolbox_of(ns, pod):
    """Name of the toolbox container injected into a pod, or None."""
    rc, out, _ = C.kubectl(["-n", ns, "get", "pod", pod, "-o", "jsonpath={.spec.ephemeralContainers[*].name}"], 30)
    names = [n for n in out.split() if n.startswith("toolbox-") or n.startswith("capture-")]
    return names[0] if rc == 0 and names else None


def retry(fn, timeout, every=5, label=""):
    return C.retry(fn, timeout, every)


def ping(ns, pod, ip, count=3):
    def f():
        rc, out = kexec(ns, pod, f"ping -c {count} -W 2 {ip}")
        return rc == 0 and " 0% packet loss" in out, out.splitlines()[-2:] if out else out
    return f

def end_toolbox(ns, pod):
    """Ends the pod's running toolbox from inside and waits for the pod to say so."""
    def running():
        st = C.kubectl_json(["-n", ns, "get", "pod", pod]).get("status", {}).get("ephemeralContainerStatuses", [])
        return [s["name"] for s in st if "running" in s["state"]]
    names = running()
    for n in names:
        C.kexec(ns, pod, "kill 1", container=n)
    for _ in range(30):
        if not running():
            return bool(names)
        time.sleep(1)
    return False

def inspect(ns, pod, what):
    """Rows of one inspection of a pod, None when the endpoint fails."""
    st, r = api("GET", f"/pods/inspect/{ns}/{pod}?what={what}", timeout=60)
    return (r.get("rows") or []) if st == 200 and isinstance(r, dict) else None

def inspect_count(ns, pod, what, column, needle, n):
    def f():
        rows = inspect(ns, pod, what)
        if rows is None:
            return False, f"{what}: no answer"
        hit = [r for r in rows if needle in str(r.get(column, ""))]
        return len(hit) == n, f"{len(hit)} of {n}: {hit[:n]}"
    return f

def inspect_has(ns, pod, what, column, needle):
    def f():
        rows = inspect(ns, pod, what)
        if rows is None:
            return False, f"{what}: no answer"
        hit = [r for r in rows if needle in str(r.get(column, ""))]
        return bool(hit), hit[:2] if hit else rows[:3]
    return f

def full_with(ns, pod, what, router_id):
    """The OSPF neighbour of that router id is Full."""
    def f():
        rows = inspect(ns, pod, what)
        if rows is None:
            return False, f"{what}: no answer"
        hit = [r for r in rows if str(r.get("neighbor", "")) == router_id and str(r.get("state", "")).startswith("Full")]
        return bool(hit), hit[:1] if hit else rows[:3]
    return f

def inspect_row(ns, pod, what, **want):
    """A row with every given column at the given value."""
    def f():
        rows = inspect(ns, pod, what)
        if rows is None:
            return False, f"{what}: no answer"
        hit = [r for r in rows if all(str(r.get(k, "")) == v for k, v in want.items())]
        near = [r for r in rows if str(r.get("prefix", "")) == want.get("prefix")]
        return bool(hit), hit[:1] if hit else (near or rows[:3])
    return f

def inspect_no_row(ns, pod, what, **row):
    """No row with every given column at the given value; an inspection that does not answer is not a pass."""
    def f():
        rows = inspect(ns, pod, what)
        if rows is None:
            return False, f"{what}: no answer"
        hit = [r for r in rows if all(str(r.get(k, "")) == v for k, v in row.items())]
        return not hit, hit[:2]
    return f

def lacks(ns, pod, cmd, needle):
    def f():
        rc, out = kexec(ns, pod, cmd)
        return rc == 0 and needle not in out, out[-300:]
    return f

def contains(ns, pod, cmd, needle):
    def f():
        rc, out = kexec(ns, pod, cmd)
        return needle in out, out[-300:]
    return f

def answered(ns, pod, ip, port):
    """A TCP connect that gets an answer at once, made or refused; one a firewall
    drops waits out nc's three seconds."""
    def f():
        rc, out = kexec(ns, pod, f's=$(date +%s); nc -z -w 3 {ip} {port}; echo "took $(( $(date +%s) - s ))"')
        m = re.search(r"took (\d+)", out)
        return bool(m) and int(m.group(1)) <= 1, out[-120:]
    return f

def open_port(ex, pod, port):
    """Open a pod's TCP port on the workers. Returns (worker, port) or None."""
    st, r = api("POST", f"/pods/expose/{ex.ns}/{pod}", body={"port": port})
    ok = st == 200 and isinstance(r, dict) and bool(r.get("nodePort")) and bool(r.get("host"))
    ex.check(f"{pod} opens its port {port} on the workers", ok, r if not ok else "")
    return (r["host"], r["nodePort"]) if ok else None

def declared_port(ex, pod, port):
    """The port a node's `expose` had the deploy open. Returns (worker, port) or None."""
    st, r = api("GET", f"/pods/{ex.ns}")
    rows = next((p.get("exposed") or [] for p in (r.get("pods") or []) if p["name"] == pod), []) if st == 200 and isinstance(r, dict) else []
    row = next((e for e in rows if e.get("port") == port and e.get("nodePort") and e.get("host")), None)
    ex.check(f"the deploy opened {pod}'s declared port {port} on the workers", bool(row), rows if not row else "")
    return (row["host"], row["nodePort"]) if row else None

def worker_page(at, word="<", scheme="http"):
    """What a port opened on the workers serves, fetched from this machine."""
    def f():
        p = subprocess.run(["curl", "-s", "-k", "-L", "-m", "5", f"{scheme}://{at[0]}:{at[1]}/"], capture_output=True, text=True)
        return p.returncode == 0 and word in p.stdout, (p.stdout or p.stderr)[:200] or f"curl rc {p.returncode}"
    return f

def external(uplink, port=80, answer=False):
    """From outside an uplink: the published web's page, a connect to another
    published port, or with answer any reply at once, a refusal included."""
    def f():
        # The worker under the edge cannot reach its own macvlan, so any of the hosts may answer.
        if port == 80 and not answer:
            cmd = f"curl -s -m 5 http://{uplink}/"
        elif answer:
            cmd = f"s=$(date +%s); timeout 5 bash -c '</dev/tcp/{uplink}/{port}' 2>/dev/null; echo \"rc $? took $(( $(date +%s) - s ))\""
        else:
            cmd = f"timeout 5 bash -c '</dev/tcp/{uplink}/{port}' && echo connected"
        seen = []
        for host in os.environ["EXTERNAL_FROM"].split(","):
            argv = ["sh", "-c", cmd] if host == "local" else ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", host, cmd]
            p = subprocess.run(argv, capture_output=True, text=True, timeout=30)
            m = re.search(r"rc (\d+) took (\d+)", p.stdout)
            if (m and m.group(1) in ("0", "1") and int(m.group(2)) <= 2) if answer else (p.returncode == 0 and ("<" in p.stdout or "connected" in p.stdout)):
                return True, f"{host}: {p.stdout[-120:]}"
            seen.append(f"{host}: rc {p.returncode} {(p.stdout or p.stderr)[-80:]}")
        return False, "; ".join(seen)
    return f

def guest_ping(ns, pod, ip, count=3):
    """A ping from a VyOS guest."""
    def f():
        rc, out = kexec(ns, pod, f"ssh_qemu ping -c {count} -W 2 {ip}", timeout=40)
        return rc == 0 and " 0% packet loss" in out, out.splitlines()[-2:] if out else out
    return f

def negated(f):
    def g():
        ok, det = f()
        return not ok, det
    return g

# ---------- result bookkeeping ----------
class Example:
    def __init__(self, name, ns):
        self.name, self.ns, self.checks, self.timings, self.notes, self.evidence = name, ns, [], {}, [], {}
        self.t0 = time.time()
    def check(self, label, ok, detail="", waited=None):
        self.checks.append({"check": label, "ok": bool(ok), "detail": str(detail)[:400], "waited_s": waited})
        log(f"  [{'OK ' if ok else 'FAIL'}] {label}" + (f" ({waited}s)" if waited else "") + ("" if ok else f" :: {str(detail)[:200]}"))
        return bool(ok)
    def note(self, msg): self.notes.append(msg); log(f"  note: {msg}")
    def timing(self, key, value): self.timings[key] = value; log(f"  {key}: {value}")

def evidence(ex, pods, tail=80):
    """What a failed check leaves for later: where the pods ran and the end of their logs."""
    rc, out, _ = C.kubectl(["-n", ex.ns, "get", "pods", "-o", "wide", "--no-headers"], 30)
    ex.evidence["pods"] = out.splitlines()
    for p in pods:
        rc, out, _ = C.kubectl(["-n", ex.ns, "logs", p, f"--tail={tail}"], 30)
        ex.evidence[p] = out.splitlines()
    ex.note(f"logs of {', '.join(pods)} kept in the example's result file")

def iperf_check(ex, label, path, server_pod=None):
    """One throughput test through the API. The call and its report are the check; a
    transfer that moves no bytes is a note, not a failure: full-size segments are dropped
    without ICMP where a 1450 bridge port sits between two 1500 ends, which depends on
    placement until the platform sets the MTU itself (PLAN section 7)."""
    st, r = api("GET", path, timeout=120)
    summary = (r.get("summary") or {}) if isinstance(r, dict) else {}
    server = (r.get("server") or {}) if isinstance(r, dict) else {}
    ok = st == 200 and bool(summary) and (server_pod is None or server.get("pod") == server_pod)
    bps = summary.get("receivedBitsPerSecond") or 0
    ex.check(label, ok, f"{bps / 1e6:.1f} Mbit/s" if ok else r)
    if ok and bps < 1e6:
        ex.note(f"{label}: {summary.get('sentBytes', 0)} bytes sent, {summary.get('retransmits')} retransmissions; "
                "full-size segments dropped on this placement (MTU, PLAN section 7)")
    return bps if ok else 0


def stamped(ex, after):
    """Every Ready pod of the lab carries KubeNDT's stamp, the mark that its configuration is on that pod."""
    try:
        pods = C.kubectl_json(["-n", ex.ns, "get", "pods", "-l", "kubendt/driver"]).get("items", [])
    except RuntimeError as e:
        ex.check(f"every Ready pod is stamped after the {after}", False, e); return
    missing = [p["metadata"]["name"] for p in pods
               if C.pod_stamps(p)["is_ready"] and not p["metadata"].get("deletionTimestamp")
               and not (p["metadata"].get("annotations") or {}).get("kubendt/applied", "").isdigit()]
    ex.check(f"every Ready pod is stamped after the {after}", not missing, missing)

def reads_back(ex, sent, name):
    diff = C.topology_differences(sent, api("GET", f"/network/get-network/{ex.ns}")[1])
    ex.check(name, not diff, diff)
    st, r = api("POST", f"/network/diff-network/{ex.ns}", body=sent)
    ex.check("and differs in nothing from it", st == 200 and r.get("same") is True and r.get("modify") == {} and r.get("pods") == [], r)

def pod_uids(ns):
    return {p["metadata"]["name"]: p["metadata"]["uid"] for p in C.kubectl_json(["-n", ns, "get", "pods", "-l", "kubendt/type"])["items"]
            if not p["metadata"].get("deletionTimestamp")}

def turn_into(ex, wanted, label):
    """Asks how to turn the lab into a topology and sends the answer: what it said
    of each pod is what comes, and then nothing is left to change."""
    st, d = api("POST", f"/network/diff-network/{ex.ns}", body=wanted)
    if not ex.check(f"{label}: the difference", st == 200 and not d["same"], d): return None
    said = {change: sorted(p["pod"] for p in d["pods"] if p["change"] == change) for change in ("created", "recreated", "deleted")}
    was = pod_uids(ex.ns)
    st, r = api("POST", f"/network/modify-network/{ex.ns}", body=d["modify"])
    if not ex.check(f"{label}: its modify", st == 200, r): return None
    if r.get("warnings"): ex.note(f"{label} warnings: {r['warnings']}")
    now = pod_uids(ex.ns)
    came = {"created": sorted(now.keys() - was.keys()), "recreated": sorted(p for p in now.keys() & was.keys() if now[p] != was[p]), "deleted": sorted(was.keys() - now.keys())}
    ex.check(f"{label}: the pods it foresaw", came == said, f"came {came}, said {said}")
    reads_back(ex, wanted, f"{label}: the lab is that topology")
    return d

def deploy(ex, topo_path, label="deploy"):
    st, r = api("POST", f"/network/deploy-network/{ex.ns}", body=C.load_topology(topo_path))
    ok = st == 200
    ex.check(label, ok, r if not ok else "")
    # A deploy that rolls back takes its pods with it: what it kept of their logs stays whole.
    if not ok and isinstance(r, dict) and r.get("pod_logs"):
        ex.evidence["deploy_pod_logs"] = r["pod_logs"]
        for t in r["pod_logs"]:
            log(f"  {t.get('pod')} ({t.get('restarts')} restarts), the end of its log:\n" + "\n".join(x for x in (t.get("previous_log"), t.get("log")) if x))
    if ok:
        ex.timing("deploy.took_time", r.get("took_time")); ex.timing("deploy.backend_ms", r.get("timeline", {}).get("backend_ms"))
        if r.get("warnings"): ex.note(f"deploy warnings: {r['warnings']}")
        untested = [w for w in (r.get("warnings") or []) if w.get("kind") == "image_untested"]
        ex.check("every image is one its driver was tried with", not untested, untested)
        absent = [w for w in (r.get("warnings") or []) if w.get("kind") == "image_not_on_workers"]
        ex.check("and the workers report the ones built on site", not absent, absent)
        reads_back(ex, C.load_topology(topo_path), "the topology reads back as it was sent")
        stamped(ex, label)
    return ok

def configure(ex, conf_path=None, label="configure", body=None):
    st, r = api("POST", f"/network/configure/{ex.ns}", body=body if body is not None else json.load(open(conf_path)))
    fails = [a for a in (r.get("action_results") or []) if a.get("status") not in ("ok", "success", "OK", "SUCCESS", "done", "applied")] if isinstance(r, dict) else []
    failures = r.get("failures", None) if isinstance(r, dict) else None
    ok = st == 200 and (failures == 0)
    ex.check(label, ok, "" if ok else (f"failures={failures} " + "; ".join(f"{a.get('pod')}/{a.get('action')}: {a.get('error','')[:80]}" for a in fails[:6])))
    if isinstance(r, dict):
        ex.timing(f"{label}.took_time", r.get("took_time"))
        if r.get("warnings"): ex.note(f"{label} warnings: {r['warnings']}")
    return ok

def modify(ex, path, label):
    st, r = api("POST", f"/network/modify-network/{ex.ns}", body=C.load_topology(path))
    ok = st == 200
    ex.check(label, ok, r if not ok else "")
    if ok:
        ex.timing(f"{label}.took_time", r.get("took_time")); stamped(ex, label)
        if r.get("warnings"): ex.note(f"{label} warnings: {r['warnings']}")
    return ok

def restart(ex, pod):
    st, r = api("PATCH", f"/pods/restart/{ex.ns}/{pod}")
    ok = st == 200
    ex.check(f"restart {pod}", ok, r if not ok else "")
    if ok:
        ex.timing(f"restart.{pod}.took_time", r.get("took_time")); ex.timing(f"restart.{pod}.replay", r.get("replay")); ex.timing(f"restart.{pod}.peer_replay", r.get("peer_replay"))
        stamped(ex, f"restart of {pod}")
    return ok

def setup(ex):
    # A namespace still terminating from a run just before cannot be reused or
    # made anew until Kubernetes has finished deleting it.
    for _ in range(90):
        st, r = api("GET", "/namespaces/")
        listed = r.get("namespaces") or [] if st == 200 and isinstance(r, dict) else []
        if not any(n.get("name") == ex.ns and n.get("status") == "Terminating" for n in listed):
            break
        time.sleep(2)
    existing = {n["name"] for n in listed if n.get("status") != "Terminating"}
    if ex.ns in existing:
        st, r = api("DELETE", f"/network/clear-topology/{ex.ns}")
        ex.check(f"namespace {ex.ns} already exists, topology cleared", st == 200, r if st != 200 else "")
        return
    st, r = api("POST", "/namespaces/", body={"namespace": ex.ns})
    ex.check("create namespace", st == 200, r if st != 200 else "")

def failure_evidence(ex, tail=60):
    """What any failed check leaves before the teardown: where every pod ran, the
    end of each pod's logs, the namespace's events and its Topologies' status
    (with the forked Meshnet, the state of each link)."""
    if all(c["ok"] for c in ex.checks):
        return
    rc, out, _ = C.kubectl(["-n", ex.ns, "get", "pods", "-o", "wide", "--no-headers"], 30)
    ex.evidence["pods"] = out.splitlines()
    rc, out, _ = C.kubectl(["-n", ex.ns, "get", "pods", "-o", "name"], 30)
    for p in [l.split("/", 1)[1] for l in out.split()]:
        rc, log_out, _ = C.kubectl(["-n", ex.ns, "logs", p, "--all-containers", f"--tail={tail}"], 30)
        ex.evidence[f"log:{p}"] = log_out.splitlines()
    rc, out, _ = C.kubectl(["-n", ex.ns, "get", "events", "--sort-by=.lastTimestamp", "--no-headers"], 30)
    ex.evidence["events"] = out.splitlines()[-80:]
    try:
        ex.evidence["topology_status"] = {t["metadata"]["name"]: t.get("status", {})
                                          for t in C.kubectl_json(["-n", ex.ns, "get", "topologies"]).get("items", [])}
    except (RuntimeError, OSError) as e:
        ex.evidence["topology_status"] = f"unavailable: {e}"
    ex.note("a check failed: pods, logs, events and the Topologies' status kept in the example's result file")

def teardown(ex):
    failure_evidence(ex)
    if ex.name.split("-")[0] in os.environ.get("KEEP", "").split(","):
        ex.note(f"namespace {ex.ns} left deployed on request"); ex.timing("total_s", round(time.time() - ex.t0, 1)); return
    st, r = api("DELETE", f"/network/clear-topology/{ex.ns}")
    ex.check("clear topology", st == 200, r if st != 200 else "")
    if st == 200: ex.timing("clear.took_time", r.get("took_time"))
    # The layout and the files go with the namespace, so a run leaves nothing
    # behind in the system namespace.
    st, r = api("DELETE", f"/namespaces/{ex.ns}?deletePositions=true&deleteFiles=true")
    ex.check("delete namespace", st == 200, r if st != 200 else "")
    ex.timing("total_s", round(time.time() - ex.t0, 1))

def upload_dir(ex, files_dir):
    for f in sorted(glob.glob(f"{files_dir}/**/*", recursive=True)):
        if os.path.isfile(f):
            rel = os.path.relpath(f, files_dir)
            ok, r = upload(ex.ns, rel, f)
            ex.check(f"upload {rel}", ok, r if not ok else "")

# ---------- examples ----------
def ex1():
    d = f"{EX}/1-test-small"; ex = Example("1-test-small", "small"); setup(ex)
    upload_dir(ex, f"{d}/files")
    # A deploy the cluster refuses half way, here by a quota of one StatefulSet, is taken back and says why.
    quota = '{"apiVersion":"v1","kind":"ResourceQuota","metadata":{"name":"one-statefulset"},"spec":{"hard":{"count/statefulsets.apps":"1"}}}'
    C.kubectl(["-n", ex.ns, "apply", "-f", "-"], input_text=quota); time.sleep(3)
    st, r = api("POST", f"/network/deploy-network/{ex.ns}", body=C.load_topology(f"{d}/topology-network-test-small.json"))
    ex.check("a deploy the cluster's quota refuses says why and is rolled back", st == 500 and isinstance(r, dict) and r.get("rolledBack") is True and "quota" in r.get("error", ""), r)
    rc, out, _ = C.kubectl(["-n", ex.ns, "get", "statefulsets,topologies.networkop.co.uk", "--no-headers", "-o", "name"], 30)
    ex.check("and leaves no node or link behind", rc == 0 and not out.strip(), out[:200])
    C.kubectl(["-n", ex.ns, "delete", "resourcequota", "one-statefulset"])
    if deploy(ex, f"{d}/topology-network-test-small.json"):
        configure(ex, f"{d}/network_conf.json")
        # A pod of the namespace that no node of the lab owns cannot be restarted, and the answer says so.
        C.kubectl(["-n", ex.ns, "run", "loose", "--image=alpine:3.24.2", "--restart=Never", "--command", "--", "sleep", "infinity"])
        retry(lambda: (C.kubectl(["-n", ex.ns, "get", "pod", "loose"])[0] == 0, "no pod yet"), 30)
        st, r = api("PATCH", f"/pods/restart/{ex.ns}/loose")
        ex.check("a pod with no StatefulSet is refused a restart with a 400", st == 400 and isinstance(r, dict) and r.get("code") == "POD_NOT_RESTARTABLE", r)
        C.kubectl(["-n", ex.ns, "delete", "pod", "loose", "--grace-period=0", "--force"])
        # The layout lives in the namespace: positions saved the old way show in the document and in the ConfigMap.
        st, r = api("POST", f"/network/positions/{ex.ns}", body={"r1-0": {"x": 120.4, "y": 80}}); ex.check("save a position", st == 204, r if st != 204 else "")
        st, r = api("GET", f"/network/layout/{ex.ns}"); ex.check("the layout holds it, rounded", st == 200 and (r.get("positions") or {}).get("r1-0") == {"x": 120, "y": 80} and r.get("annotations") == [], r)
        rc, out, _ = C.kubectl(["-n", ex.ns, "get", "configmap", "kubendt-internal-layout", "-o", "jsonpath={.metadata.labels.kubendt/kind}"], 30); ex.check("the layout ConfigMap is in the namespace", rc == 0 and out.strip() == "layout", out)
        for ip, what in (("10.0.1.12", "pc-1 same LAN"), ("10.0.2.11", "pc-2 via r1"), ("10.0.3.11", "server via ovs")):
            ok, det, w = retry(ping(ex.ns, "pc-0", ip), 60); ex.check(f"pc-0 ping {ip} ({what})", ok, det, w)
        rc, out = kexec(ex.ns, "pc-0", "cat /mnt/test.sh"); ex.check("mount test.sh visible in pc-0", rc == 0 and out, out[:80])
        rc, out = kexec(ex.ns, "server-0", "cat /etc/kubendt/secret.env"); ex.check("secret mount visible in server-0", rc == 0 and out, out[:80])
        if restart(ex, "r1-0"):
            ok, det, w = retry(ping(ex.ns, "pc-0", "10.0.2.11"), 90); ex.check("pc-0 ping 10.0.2.11 after r1 restart (replay)", ok, det, w)
    teardown(ex); return ex

def ex2():
    d = f"{EX}/2-test-frr-ospf-rip"; ex = Example("2-test-frr-ospf-rip", "frr-ospf-rip"); setup(ex)
    if deploy(ex, f"{d}/topology-network-test-frr-ospf-rip.json"):
        configure(ex, f"{d}/network_conf_ospf.json", label="configure (ospf side)")
        configure(ex, f"{d}/network_conf_rip.json", label="configure (rip side)")
        # Each side routes within itself before the redistribution joins them.
        ok, det, w = retry(ping(ex.ns, "host-0", "192.168.4.10"), 60); ex.check("host-0 ping the printer with the OSPF side alone", ok, det, w)
        rc, out = kexec(ex.ns, "host-0", "ping -c 1 -W 2 192.168.3.10"); ex.check("host-0 cannot reach the web before the redistribution", rc != 0, out[:80] if rc == 0 else "")
        configure(ex, f"{d}/network_conf_redistribute.json", label="configure (redistribution)")
        ok, det, w = retry(inspect_has(ex.ns, "router-0", "ospf_neighbors", "state", "Full"), 120); ex.check("router-0 (ospf) neighbor Full with router-1 (border)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "router-0", 'vtysh -c "show ip route 192.168.3.0/24"', "ospf"), 120); ex.check("router-0 (ospf) learns the web LAN by OSPF (redistributed from RIP)", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "router-2", "rip_routes", "destination", "192.168.4.0/24"), 120); ex.check("router-2 (rip) learns the printer LAN by RIP (redistributed from OSPF)", ok, det, w)
        for ip, what in (("192.168.1.52", "same LAN"), ("192.168.2.51", "host on the RIP side, three routers"), ("192.168.3.10", "web, three routers")):
            ok, det, w = retry(ping(ex.ns, "host-0", ip), 60); ex.check(f"host-0 ping {ip} ({what})", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-2", "192.168.4.10"), 60); ex.check("host-2 ping the printer (rip side to ospf side)", ok, det, w)
        # A throughput test across the three routers, the server started by the backend on web-0.
        iperf_check(ex, "host-0 iperf3 to web-0 through the three routers (managed server)", f"/iperf/run/{ex.ns}/host-0?dest=192.168.3.10&duration=3", server_pod="web-0")
        # Where links take a kind, a router is told the speed its kind gives and OSPF's cost follows it.
        st, kinds = api("GET", "/network/link-kinds")
        cable = st == 200 and isinstance(kinds, dict) and bool(kinds.get("supported"))
        def read_cost(pod, iface):
            m = re.search(r"Cost: (\d+)", kexec(ex.ns, pod, f"vtysh -c 'show ip ospf interface {iface}'")[1])
            return int(m.group(1)) if m else None
        def cost(pod, iface, want):
            def f():
                got = read_cost(pod, iface)
                return got is not None and got == want, f"Cost: {got}, want {want}"
            return f
        ends = (("router-0", "eth2"), ("router-1", "eth1"))
        def kind(k, label):
            st, r = api("POST", f"/network/configure/{ex.ns}", body={"links": [{"node": "router-0", "localIntf": "eth2", "kind": k}]})
            bad = [w for w in (r.get("warnings") or []) if w.get("kind") in ("link_kind_not_applied", "link_bandwidth_not_set")] if isinstance(r, dict) else []
            ex.check(label, st == 200 and r.get("failures") == 0 and not bad, r if st != 200 else bad)
        if cable:
            # What each end costs without a kind, whatever this FRR's own default is.
            plain = {end: read_cost(*end) for end in ends}
            kind("serial", "the OSPF link between router-0 and router-1 made serial")
            for pod, iface in ends:
                ok, det, w = retry(cost(pod, iface, 50000), 30, every=2); ex.check(f"{pod} {iface} costs OSPF what a serial link does", ok, det, w)
        # Multicast: PIM on the three routers with router-1's address as the rendezvous point, a receiver
        # on host-0 and on host-2, and web-0 sending from its toolbox as a person would from its shell.
        group = "239.1.1.1"
        def receiver(pod):
            return next((r for r in (inspect(ex.ns, pod, "multicast_groups") or []) if r.get("group") == group), {})
        def echoes(pod):
            lines = [l.split()[1:] for l in kexec(ex.ns, pod, "grep '^IcmpMsg' /proc/net/snmp")[1].splitlines()]
            return int(dict(zip(*lines[:2])).get("InType8", 0)) if len(lines) >= 2 else 0
        def stream(seconds=3):
            names = [s["name"] for s in C.kubectl_json(["-n", ex.ns, "get", "pod", "web-0"]).get("status", {}).get("ephemeralContainerStatuses", []) if "running" in s["state"]]
            return C.kexec(ex.ns, "web-0", f"iperf -c {group} -u -T 8 -t {seconds} -b 200K 2>&1 | tail -1", container=names[-1])[1] if names else "web-0 has no toolbox"
        def counted(pod, more_than):
            def f():
                got = receiver(pod)
                return int(got.get("received") or 0) > more_than and got.get("source") == "192.168.3.10", got
            return f
        configure(ex, f"{d}/network_conf_multicast.json", label="configure (multicast: pim on the routers, two hosts join)")
        ok, det, w = retry(inspect_row(ex.ns, "router-1", "pim_rp", rp="10.0.0.2", groups="224.0.0.0/4", this_router="yes"), 60); ex.check("router-1 is the rendezvous point", ok, det, w)
        for pod, peer, way in (("router-0", "10.0.0.2", "eth2"), ("router-2", "10.0.1.1", "eth2")):
            ok, det, w = retry(inspect_row(ex.ns, pod, "pim_neighbors", neighbor=peer), 90); ex.check(f"{pod} hears router-1 as its PIM neighbour", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, pod, "pim_rp", rp="10.0.0.2", interface=way, this_router="no"), 60); ex.check(f"{pod} has a way to the rendezvous point", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, pod, "igmp_groups", interface="eth1", group=group), 60); ex.check(f"{pod} hears a member of {group} on its hosts' LAN", ok, det, w)
        for pod in ("host-0", "host-2"):
            got = receiver(pod); ex.check(f"{pod} reads the group it joined, nothing received yet", got.get("interface") == "eth1" and got.get("streams") == "0", got)
        ex.check("host-1 joined nothing and reads no group", inspect(ex.ns, "host-1", "multicast_groups") == [], inspect(ex.ns, "host-1", "multicast_groups"))
        sent = stream()
        for pod in ("host-0", "host-2"):
            ok, det, w = retry(counted(pod, 20), 20); ex.check(f"{pod} counted the datagrams of web-0's stream", ok, f"{det} {sent}", w)
        ok, det, w = retry(inspect_row(ex.ns, "router-2", "multicast_routes", source="192.168.3.10", group=group, input="eth3", outputs="eth1, eth2"), 30); ex.check("router-2 sends the stream to its own member and on to router-1", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "router-0", "multicast_routes", source="192.168.3.10", group=group, input="eth2", outputs="eth1"), 30); ex.check("router-0 takes it from router-1 and hands it to its member", ok, det, w)
        before = {pod: echoes(pod) for pod in ("host-0", "host-1", "host-3")}
        kexec(ex.ns, "web-0", f"ping -c 5 -t 8 -I eth1 {group}")
        got = {pod: echoes(pod) - before[pod] for pod in before}
        ex.check("host-1 and host-3, on the members' switches, get none of a ping to the group", got["host-0"] >= 4 and got["host-1"] == 0 and got["host-3"] == 0, got)
        if restart(ex, "router-1"):
            ok, det, w = retry(inspect_has(ex.ns, "router-0", "ospf_neighbors", "state", "Full"), 150); ex.check("router-0 OSPF Full after the border router restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "host-0", "192.168.3.10"), 90); ex.check("host-0 ping 192.168.3.10 after the border router restart (both protocols replayed)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "router-1", "pim_rp", rp="10.0.0.2", this_router="yes"), 90); ex.check("router-1 is the rendezvous point again after its restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "router-0", "pim_neighbors", neighbor="10.0.0.2"), 120); ex.check("router-0 hears it as its PIM neighbour again", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "router-0", "igmp_groups", interface="eth1", group=group), 60); ex.check("router-0 still hears host-0 in the group", ok, det, w)
            had = int(receiver("host-0").get("received") or 0)
            def again():
                stream(2)
                return counted("host-0", had)()
            ok, det, w = retry(again, 90, every=5); ex.check("a stream reaches host-0 through the restarted router", ok, det, w)
            if cable:
                ok, det, w = retry(cost("router-1", "eth1", 50000), 60, every=2); ex.check("router-1 knows its serial link's speed again after its restart", ok, det, w)
        if cable:
            kind("", "the kind taken away")
            for pod, iface in ends:
                ok, det, w = retry(cost(pod, iface, plain[(pod, iface)]), 30, every=2); ex.check(f"{pod} {iface} costs what it did without a kind", plain[(pod, iface)] is not None and ok, det, w)
    teardown(ex); return ex

def pods_ready(ns, pod, timeout):
    def f():
        p = subprocess.run(["kubectl"] + (["--context", C.CONTEXT] if C.CONTEXT else []) + ["-n", ns, "get", "pod", pod, "-o", "jsonpath={.status.conditions[?(@.type=='Ready')].status}{' '}{.metadata.deletionTimestamp}"], capture_output=True, text=True)
        out = p.stdout.strip()
        return out.startswith("True") and out.endswith("True"), out
    return retry(f, timeout, every=3)

def ex3():
    d = f"{EX}/3-test-modify-ospf"; ex = Example("3-test-modify-ospf", "modify-ospf"); setup(ex)
    if deploy(ex, f"{d}/topology-network-test-modify-ospf.json"):
        wait_vyos_api(ex, ["vyos-router-0"])
        configure(ex, f"{d}/network_conf.json")
        ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 300); ex.check("frr-router OSPF Full with vyos-router", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "alpine-host-0", "10.0.1.11"), 60); ex.check("alpine-host-0 ping ubuntu-host (cross LAN)", ok, det, w)
        if modify(ex, f"{d}/modify-phase2-scaleup.json", "phase2 scale-up"):
            configure(ex, f"{d}/network_conf-phase2.json", "phase2 configure")
            ok, det, w = retry(ping(ex.ns, "alpine-host-1", "10.0.1.11"), 60); ex.check("alpine-host-1 ping 10.0.1.11", ok, det, w)
        if modify(ex, f"{d}/modify-phase3-add.json", "phase3 add node"):
            configure(ex, f"{d}/network_conf-phase3.json", "phase3 configure")
            ok, det, w = retry(ping(ex.ns, "debian-host-0", "10.0.2.11"), 60); ex.check("debian-host-0 ping 10.0.2.11", ok, det, w)
        if modify(ex, f"{d}/modify-phase4-scaledown.json", "phase4 scale-down"):
            ok, det, w = retry(contains(ex.ns, "alpine-host-0", "ip route", "default via 10.0.2.1"), 30); ex.check("alpine-host-0 keeps its default route after scale-down", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "alpine-host-0", "10.0.1.11"), 60); ex.check("alpine-host-0 still reaches 10.0.1.11 after scale-down", ok, det, w)
        modify(ex, f"{d}/modify-phase5-delete.json", "phase5 delete node")
        # The deleted node's pod may still be terminating when the modify answers, a VM for as long
        # as its grace period, so the count is waited for.
        def six_pods():
            p = subprocess.run(["kubectl"] + (["--context", C.CONTEXT] if C.CONTEXT else []) + ["-n", ex.ns, "get", "pods", "-o", "name"], capture_output=True, text=True)
            names = sorted(x.split("/")[1] for x in p.stdout.split())
            return len(names) == 6, names
        ok, det, w = retry(six_pods, 120, every=3); ex.check("base topology has 6 pods again", ok, det, w)
        # A second gateway for LAN A: the VyOS router gets a link to its switch while it runs, and both routers share 10.0.1.254.
        holds = lambda pod, iface, state: inspect_row(ex.ns, pod, "vrrp_groups", interface=iface, vrid="1", state=state)
        gateway = False
        if modify(ex, f"{d}/modify-phase6-gateway.json", "phase6 second gateway"):
            ok, det, w = retry(contains(ex.ns, "vyos-router-0", "ssh_qemu ip -4 -br addr show eth3", "10.0.1.2/24"), 120); ex.check("vyos-router has its new interface on LAN A", ok, det, w)
            configure(ex, f"{d}/network_conf-phase6.json", "phase6 configure")
            ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 60); ex.check("frr-router holds LAN A's gateway address", ok, det, w)
            gateway = ok
            ok, det, w = retry(holds("vyos-router-0", "eth3", "Backup"), 60); ex.check("vyos-router waits for it as backup", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "ubuntu-host-0", "10.0.2.11"), 60); ex.check("ubuntu-host reaches LAN B through the shared gateway", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "ubuntu-host-0", "ip neigh show 10.0.1.254", "00:00:5e:00:01:01"), 30); ex.check("ubuntu-host holds the group's MAC for its gateway", ok, det, w)
            configure(ex, label="configure (frr-router eth1 link_down)", body={"targets": [{"pod": "frr-router-0", "actions": [{"type": "link_down", "iface": "eth1"}]}]})
            ok, det, w = retry(holds("vyos-router-0", "eth3", "Master"), 30); ex.check("vyos-router takes the address when frr-router leaves the LAN", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "ubuntu-host-0", "10.0.2.11"), 30); ex.check("ubuntu-host still reaches LAN B, through vyos-router", ok, det, w)
            rc, out = kexec(ex.ns, "ubuntu-host-0", "ip neigh show 10.0.1.254"); ex.check("under the same MAC", "00:00:5e:00:01:01" in out, out)
            configure(ex, label="configure (frr-router eth1 link_up)", body={"targets": [{"pod": "frr-router-0", "actions": [{"type": "link_up", "iface": "eth1"}]}]})
            ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 60); ex.check("frr-router takes the address back, having the higher priority", ok, det, w)
            ok, det, w = retry(holds("vyos-router-0", "eth3", "Backup"), 30); ex.check("and vyos-router waits again", ok, det, w)
        if restart(ex, "frr-router-0"):
            ok, det, w = retry(contains(ex.ns, "frr-router-0", "ip a show eth1", "10.0.1.1/24"), 60); ex.check("frr eth1 IP replayed after API restart", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 180); ex.check("frr OSPF Full after API restart", ok, det, w)
            if gateway:
                ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 90); ex.check("frr-router holds the gateway address again after its restart (replayed)", ok, det, w)
                ok, det, w = retry(ping(ex.ns, "ubuntu-host-0", "10.0.2.11"), 60); ex.check("ubuntu-host reaches LAN B after it", ok, det, w)
        # A pod deleted with kubectl, behind KubeNDT's back: the backend recovers it with nobody asking.
        ok = False
        if not os.environ.get("SKIP_RAW"):
            subprocess.run(["kubectl"] + (["--context", C.CONTEXT] if C.CONTEXT else []) + ["-n", ex.ns, "delete", "pod", "frr-router-0", "--wait=false"], capture_output=True)
            ok, det, w = pods_ready(ex.ns, "frr-router-0", 180); ex.check("frr-router-0 Ready after raw kubectl delete", ok, det, w)
        if ok:
            def recovered():
                p = C.kubectl_json(["-n", ex.ns, "get", "pod", "frr-router-0"])
                stamp = (p["metadata"].get("annotations") or {}).get("kubendt/applied", "")
                return stamp.isdigit(), f"stamp {stamp or 'none'}"
            ok, det, w = retry(recovered, 90); ex.check("frr-router-0 recovered on its own after the raw delete", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "frr-router-0", 'vtysh -c "show running-config"', "network 10.0.1.0/24 area"), 60); ex.check("frr OSPF config back with nobody asking", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 180); ex.check("frr OSPF Full after the recovery", ok, det, w)
            if gateway:
                ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 90); ex.check("frr-router holds the gateway address again after the recovery", ok, det, w)
        if restart(ex, "vyos-router-0"):
            ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 300); ex.check("OSPF Full again after VyOS API restart (VyOS replay)", ok, det, w)
            if gateway:
                ok, det, w = retry(holds("vyos-router-0", "eth3", "Backup"), 120); ex.check("vyos-router is the gateway's backup again after its restart (replayed, on the link it gained)", ok, det, w)
                ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 60); ex.check("and frr-router still holds the address", ok, det, w)
        # Another image for the FRR router and a delay on its transit link, in place.
        was = pod_uids(ex.ns)
        if modify(ex, f"{d}/modify-phase8-update.json", "phase8 another image and a slower transit link"):
            now = pod_uids(ex.ns); remade = sorted(p for p in now if now[p] != was.get(p))
            ex.check("only its pod is made again", remade == ["frr-router-0"], remade)
            ok, det, w = retry(contains(ex.ns, "frr-router-0", 'vtysh -c "show version"', "FRRouting 10.6.1"), 30); ex.check("frr-router runs the new release", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 180); ex.check("frr OSPF Full on the new image (replay)", ok, det, w)
            if gateway:
                ok, det, w = retry(holds("frr-router-0", "eth1", "Master"), 90); ex.check("frr-router holds the gateway address on the new image", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "ubuntu-host-0", "10.0.2.11"), 90); ex.check("ubuntu-host reaches LAN B through it", ok, det, w)
            def rtt(low, high):
                def f():
                    _, out = kexec(ex.ns, "frr-router-0", "ping -c 4 -W 2 10.0.254.2")
                    avg = float(m.group(1)) if (m := re.search(r"= [\d.]+/([\d.]+)/", out)) else -1
                    return low <= avg < high, f"{avg} ms"
                return f
            ok, det, w = retry(rtt(40, 60), 30); ex.check("the transit link has its delay on both ends", ok, det, w)
            # What phase 9 draws in the editor, asked and sent as the editor does: the image, the link's delay and the
            # link of phase 6 as they were deployed, and a host on the port that link leaves.
            drawn = C.load_topology(f"{d}/topology-network-test-modify-ospf.json")
            drawn["nodes"].append({"name": "client", "image": "alpine:3.24.2", "driver": "HostDriver"})
            drawn["links"].append({"node": "client", "localIntf": "eth1", "localIp": "10.0.1.13/24", "peerNode": "switch-0", "peerIntf": "eth3", "peerIp": ""})
            if turn_into(ex, drawn, "phase9 what the editor draws"):
                configure(ex, f"{d}/network_conf-phase9.json", "phase9 configure")
                ok, det, w = retry(contains(ex.ns, "frr-router-0", 'vtysh -c "show version"', "FRRouting 10.7.1"), 30); ex.check("frr-router runs the first release", ok, det, w)
                ok, det, w = retry(rtt(0, 20), 30); ex.check("the transit link has no delay", ok, det, w)
                ok, det, w = retry(inspect_has(ex.ns, "frr-router-0", "ospf_neighbors", "state", "Full"), 300); ex.check("frr OSPF Full again", ok, det, w)
                ok, det, w = retry(ping(ex.ns, "ubuntu-host-0", "10.0.2.11"), 90); ex.check("ubuntu-host reaches LAN B", ok, det, w)
                ok, det, w = retry(ping(ex.ns, "client-0", "10.0.2.11"), 60); ex.check("and so does the new host", ok, det, w)
                # Phase 10 as the editor sends it: LAN A's row of frr-router's history, the plan of its removal, the undo, and the network back.
                rows = [o for o in (api("GET", f"/drivers/history/{ex.ns}/frr-router-0")[1] or {}).get("operations") or [] if o["action_type"] == "ospf_add_network" and (o.get("action") or {}).get("cidr") == "10.0.1.0/24"]
                ex.check("phase10 frr-router's history has LAN A in OSPF and what undoes it", len(rows) == 1 and (rows[0].get("undo") or {}).get("type") == "ospf_remove_network", rows)
                st, plan = api("POST", f"/network/undo-conf/{ex.ns}", body={"rows": [{"pod": "frr-router-0", "id": rows[0]["id"]}]}) if rows else (0, {})
                planned = [a["type"] for t in (plan.get("configure") or {}).get("targets") or [] for a in t["actions"]] if isinstance(plan, dict) else []
                if ex.check("phase10 its removal is one undo and no restart", st == 200 and planned == ["ospf_remove_network"] and not plan.get("restart"), plan):
                    configure(ex, label="phase10 the network taken away", body=plan["configure"])
                    ok, det, w = retry(lambda: (not ping(ex.ns, "alpine-host-0", "10.0.1.11", 1)()[0], "LAN B still reaches LAN A"), 90); ex.check("LAN B no longer reaches LAN A", ok, det, w)
                    left = [o["action_type"] for o in (api("GET", f"/drivers/history/{ex.ns}/frr-router-0")[1] or {}).get("operations") or [] if (o.get("action") or {}).get("cidr") == "10.0.1.0/24"]
                    ex.check("and the row is out of the history", left == [], left)
                    configure(ex, f"{d}/network_conf-phase10.json", "phase10 the network put back")
                    ok, det, w = retry(ping(ex.ns, "alpine-host-0", "10.0.1.11"), 120); ex.check("LAN B reaches LAN A again", ok, det, w)
    teardown(ex); return ex

def ex4_firewall(ex, d):
    """README step 14: the DMZ behind the edge's firewall, the services behind another
    on svc-router, then the edge restarted. Every path the firewall closes is checked
    open first, so broken routing never reads as a rule at work."""
    ns = ex.ns
    page = lambda pod, url: contains(ns, pod, f"wget -qO- -T 5 {url} 2>&1", "<")
    uplink = next(a["cidr"].split("/")[0] for t in json.load(open(f"{d}/network_conf.json"))["targets"] if t["pod"] == "edge-router-0"
                  for a in t["actions"] if a["type"] == "replace_ip")
    def rows(pod, chain):
        return [r for r in (inspect(ns, pod, "firewall_rules") or []) if r.get("family") == "4" and r.get("chain") == chain]
    def rules_are(pod, chain, want):
        def f():
            got = rows(pod, chain)
            numbers = [r["rule"] for r in got if r.get("rule") != "policy"]
            policy = next((r.get("action") for r in got if r.get("rule") == "policy"), None)
            return numbers == want and policy == "drop", f"{numbers}, policy {policy}"
        return f
    def counted(pod, chain, rule):
        got = rows(pod, chain)
        return any(r.get("rule") == rule and int(r.get("packets") or 0) > 0 for r in got), got
    tens = lambda n: [str(10 * i) for i in range(1, n + 1)]
    sets = (("edge-router-0", "forward", ["10", "20", "30", "40", "45", "50", "60"]), ("edge-router-0", "input", tens(4)), ("svc-router-0", "forward", tens(7)))

    ok, det, w = retry(page("web-public-0", "http://192.168.10.20/"), 60); ex.check("web-public reaches web-internal, no firewall yet", ok, det, w)
    ok, det, w = retry(ping(ns, "web-public-0", "192.168.0.10"), 60); ex.check("web-public pings user-0, no firewall yet", ok, det, w)
    ok, det, w = retry(answered(ns, "web-public-0", "10.0.254.254", 22), 30); ex.check("edge-router answers web-public on a closed port, no firewall yet", ok, det, w)
    ok, det, w = retry(answered(ns, "user-0", "192.168.10.20", 22), 30); ex.check("web-internal answers user-0 on a closed port, no firewall yet", ok, det, w)
    # The way out through the edge's snat is the cluster's own, which may have none.
    internet = ping(ns, "user-0", "8.8.8.8")()[0]
    if not internet:
        ex.note("user-0 does not reach 8.8.8.8 through the edge's snat, the internet rows are not checked")
    outside = bool(os.environ.get("EXTERNAL_FROM"))
    if outside:
        ok, det, w = retry(external(uplink), 60); ex.check(f"the published web answers on {uplink} from outside, no firewall yet", ok, det, w)
        outside = ok
        ok, det, w = retry(external(uplink, 5201), 30); ex.check("the published iperf port connects from outside, no firewall yet", ok, det, w)
    else:
        ex.note("EXTERNAL_FROM unset, the published web is not reached from outside")
    # README step 11: the same web through a worker, by the edge's forward on eth0.
    worker = open_port(ex, "edge-router-0", 80)
    if worker:
        ok, det, w = retry(worker_page(worker, "Hello from public"), 30); ex.check("the published web answers on a worker's port, no firewall yet", ok, det, w)

    configure(ex, f"{d}/network_conf_firewall.json", label="configure (firewall on edge-router and svc-router)")
    for pod, chain, want in sets:
        ok, det, w = retry(rules_are(pod, chain, want), 30); ex.check(f"{pod} {chain}: rules {want[0]} to {want[-1]} in order, policy drop", ok, det, w)
    ok, det, w = retry(contains(ns, "user-0", "nslookup web-internal 2>&1", "Address"), 30); ex.check("user-0 still resolves (svc 30)", ok, det, w)
    ok, det, w = retry(page("user-0", "http://web-internal.kubendt.local"), 30); ex.check("user-0 still reaches web-internal (svc 50)", ok, det, w)
    ok, det, w = retry(page("user-0", "http://web-public.kubendt.local"), 30); ex.check("user-0 still reaches web-public in the dmz (edge 30)", ok, det, w)
    iperf_check(ex, "user-0 iperf3 to iperf-server-1 through the firewall (svc 60)", f"/iperf/run/{ns}/user-0?dest=192.168.10.10&duration=3&server=none")
    ok, det, w = retry(negated(answered(ns, "user-0", "192.168.10.20", 22)), 30); ex.check("web-internal's other ports are closed to user-0 (svc policy)", ok, det, w)
    ok, det, w = retry(ping(ns, "web-public-0", "10.0.254.254"), 30); ex.check("web-public still pings its gateway (edge input 40)", ok, det, w)
    ok, det, w = retry(negated(page("web-public-0", "http://192.168.10.20/")), 30); ex.check("web-public no longer reaches web-internal (edge policy)", ok, det, w)
    ok, det, w = retry(negated(ping(ns, "web-public-0", "192.168.0.10", count=2)), 30); ex.check("web-public no longer pings user-0 (edge policy)", ok, det, w)
    ok, det, w = retry(negated(answered(ns, "web-public-0", "10.0.254.254", 22)), 30); ex.check("edge-router no longer answers the dmz (edge input policy)", ok, det, w)
    ok, det, w = retry(answered(ns, "user-0", "10.0.255.254", 22), 30); ex.check("edge-router still answers the inside (edge input 30)", ok, det, w)
    if internet:
        ok, det, w = retry(ping(ns, "user-0", "8.8.8.8"), 30); ex.check("user-0 still reaches the internet (edge 20)", ok, det, w)
    if outside:
        ok, det, w = retry(external(uplink), 60); ex.check("the published web still answers from outside (edge 40)", ok, det, w)
        ok, det, w = retry(external(uplink, 5201), 30); ex.check("the published iperf port still connects from outside (edge 50)", ok, det, w)
    if worker:
        ok, det, w = retry(worker_page(worker, "Hello from public"), 30); ex.check("the published web still answers on the worker's port (edge 45)", ok, det, w)
        ok, det = counted("edge-router-0", "forward", "45"); ex.check("edge-router counted it (forward 45)", ok, det)
    ok, det = counted("edge-router-0", "forward", "30"); ex.check("edge-router counted the inside's connections to the dmz (forward 30)", ok, det)
    ok, det = counted("svc-router-0", "forward", "50"); ex.check("svc-router counted the users' connections to web-internal (forward 50)", ok, det)

    if restart(ex, "edge-router-0"):
        for pod, chain, want in sets[:2]:
            ok, det, w = retry(rules_are(pod, chain, want), 120); ex.check(f"{pod} {chain} back after its restart (replay)", ok, det, w)
        # Fresh adjacencies, so OSPF's hellos must come in through input 30.
        ok, det, w = retry(inspect_count(ns, "edge-router-0", "ospf_neighbors", "state", "Full", 2), 180); ex.check("edge-router Full with both neighbours again behind its input policy", ok, det, w)
        ok, det, w = retry(page("user-0", "http://web-public.kubendt.local"), 90); ex.check("user-0 reaches web-public after the edge's restart", ok, det, w)
        ok, det, w = retry(negated(page("web-public-0", "http://192.168.10.20/")), 30); ex.check("web-public still cannot reach web-internal after the restart", ok, det, w)
        if internet:
            ok, det, w = retry(ping(ns, "user-0", "8.8.8.8"), 60); ex.check("user-0 reaches the internet after the edge's restart (snat)", ok, det, w)
        if outside:
            ok, det, w = retry(external(uplink), 90); ex.check("the published web answers from outside after the edge's restart", ok, det, w)
        if worker:
            ok, det, w = retry(worker_page(worker, "Hello from public"), 90); ex.check("the published web answers on the same worker's port after the edge's restart", ok, det, w)

def ex4():
    d = f"{EX}/4-test-medium-allfeatures"; ex = Example("4-test-medium-allfeatures", "allfeatures"); setup(ex)
    upload_dir(ex, f"{d}/files")
    # A name that would be the same object as a file already there is refused, and that file stays.
    body, ct = C.multipart({"path": "web_public-index_public.html"}, "x.html", b"another page")
    st, r = api("POST", f"/files/{ex.ns}/", raw=body, ctype=ct)
    ex.check("a file name another file holds in the cluster is refused", st == 409 and isinstance(r, dict) and r.get("code") == "FILE_NAME_TAKEN", r)
    if deploy(ex, f"{d}/topology-network-test-allfeatures.json"):
        ok, det, w = retry(contains(ex.ns, "web-public-0", "cat /usr/share/nginx/html/index.html", open(f"{d}/files/web_public/index_public.html").read().strip().splitlines()[0][:40]), 30); ex.check("web-public mounts its own page", ok, det, w)
        configure(ex, f"{d}/network_conf.json")
        def two_full():
            rc, out = kexec(ex.ns, "edge-router-0", 'vtysh -c "show ip ospf neighbor"')
            return out.count("Full") >= 2, out[-300:]
        ok, det, w = retry(two_full, 180); ex.check("edge-router two OSPF neighbors Full", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "user-0", "192.168.10.10"), 90); ex.check("user-0 ping iperf-server-1 192.168.10.10 (via OSPF)", ok, det, w)
        def rtt_over(pod, ip, ms):
            def f():
                rc, out = kexec(ex.ns, pod, f"ping -c 5 -i 0.2 -W 2 {ip}")
                m = re.search(r"= [\d.]+/([\d.]+)/", out)
                return bool(m) and float(m.group(1)) >= ms, out[-120:]
            return f
        # The dist-sw to room-router link declares 10 ms each way in the topology.
        ok, det, w = retry(rtt_over("user-0", "192.168.10.10", 20), 30); ex.check("user-0 RTT to services carries the declared 20 ms (link attributes)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "user-0", "nslookup web-internal 2>&1", "Address"), 90); ex.check("user-0 nslookup web-internal", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "user-0", "wget -qO- http://web-internal.kubendt.local 2>&1", "<"), 60); ex.check("user-0 wget web-internal (mounted page)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "user-0", "wget -qO- http://web-public.kubendt.local 2>&1", "<"), 60); ex.check("user-0 wget web-public", ok, det, w)
        # set_dns replaces kubelet's resolver instead of appending to it, so the
        # file holds the lab nameserver alone; clear_dns puts kubelet's back.
        rc, out = kexec(ex.ns, "user-0", "grep -c ^nameserver /etc/resolv.conf"); ex.check("user-0 resolv.conf holds the lab nameserver alone (set_dns)", out.strip() == "1", out[-80:])
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "clear_dns"}]}]})
        ok, det, w = retry(contains(ex.ns, "user-0", "cat /etc/resolv.conf", "cluster.local"), 10); ex.check("user-0 clear_dns puts kubelet's resolv.conf back", st == 200 and ok, det, w)
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "set_dns", "dns_servers": ["192.168.10.15"], "dns_search": ["kubendt.local"]}]}]})
        ok, det, w = retry(contains(ex.ns, "user-0", "nslookup web-internal 2>&1", "Address"), 30); ex.check("user-0 resolves again after set_dns", st == 200 and ok, det, w)
        # The iperf-server node runs its own server on 5201, so the client goes alone.
        base = iperf_check(ex, "user-0 iperf3 to iperf-server-1 (server=none)", f"/iperf/run/{ex.ns}/user-0?dest=192.168.10.10&duration=3&server=none") / 1e6
        # README step 13: shaping on user-0 eth1 applied and read back through the API,
        # felt by a ping, then removed. One netem carries the delay and the rate.
        shaping = {"qdisc": "netem", "delay": "30ms", "rate": "1mbit"}
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "add_qdisc", "iface": "eth1", "tcparams": shaping}]}]})
        ex.check("user-0 add_qdisc netem 30ms 1mbit", st == 200 and r.get("failures") == 0, r.get("errors") if isinstance(r, dict) else r)
        q = (client.qdisc(ex.ns, "user-0", "eth1") or {}).get("tcparams") or {}
        ex.check("user-0 eth1 reads back shaped, 30ms, 1mbit", bool(q.get("shaped")) and q.get("delay") == "30ms" and q.get("rate") == "1mbit", q)
        # A KubeNDT Meshnet that does not report the applied shaping yet applies it a moment after the answer.
        ok, det, w = retry(rtt_over("user-0", "192.168.10.10", 30), 30); ex.check("user-0 ping RTT carries the 30 ms delay", ok, det, w)
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "del_qdisc", "iface": "eth1"}]}]})
        q = (client.qdisc(ex.ns, "user-0", "eth1") or {}).get("tcparams") or {}
        ex.check("user-0 eth1 unshaped after del_qdisc", st == 200 and r.get("failures") == 0 and not q.get("shaped"), q)
        # KubeNDT Meshnet applies a link's loss per packet, so a drop costs TCP one segment;
        # a netem that sees the sender's offload frames takes several at a time. One short
        # stream through a 1% loss, the daemon's drops against the segments sent again.
        if ((client.cluster_status()[1] or {}).get("meshnet") or {}).get("path") == "fork":
            st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "add_qdisc", "iface": "eth1", "tcparams": {"qdisc": "netem", "loss": "1%"}}]}]})
            unapplied = [w for w in (r.get("warnings") or []) if w.get("kind") == "shaping_not_applied"] if isinstance(r, dict) else []
            got = None
            if st == 200 and r.get("failures") == 0 and not unapplied:
                got = C.retransmits_per_drop(ex.ns, "user-0", lambda: api("GET", f"/iperf/run/{ex.ns}/user-0?dest=192.168.10.10&duration=5&server=none", timeout=120))
            # A few drops tell the two apart: one segment each here, nine or more in the pod.
            if got and got[0] >= 10:
                ex.check("a drop of user-0's 1% loss costs TCP about one segment", got[1] <= 2 * got[0], f"{got[1]} segments sent again for {got[0]} drops")
            else:
                ex.note(f"TCP under loss not measured: configure {st}, {len(unapplied)} unapplied, counters {got}")
            api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [{"type": "del_qdisc", "iface": "eth1"}]}]})
        # A link's kind gives it a speed of its own, under whatever the user shapes on it.
        st, kinds = api("GET", "/network/link-kinds")
        if st == 200 and isinstance(kinds, dict) and kinds.get("supported"):
            def through(label, low, high):
                st, r = api("GET", f"/iperf/run/{ex.ns}/user-0?dest=192.168.10.10&duration=5&server=none", timeout=120)
                mbps = ((r.get("summary") or {}).get("receivedBitsPerSecond") or 0) / 1e6 if isinstance(r, dict) else 0
                ex.check(label, st == 200 and low <= mbps <= high, f"{mbps:.1f} Mbit/s")
            def kind(k, label):
                st, r = api("POST", f"/network/configure/{ex.ns}", body={"links": [{"node": "user-0", "localIntf": "eth1", "kind": k}]})
                unapplied = [w for w in (r.get("warnings") or []) if w.get("kind") == "link_kind_not_applied"] if isinstance(r, dict) else []
                ex.check(label, st == 200 and r.get("failures") == 0 and not unapplied, r if st != 200 else unapplied)
            def shape(tcparams):
                action = {"type": "add_qdisc", "iface": "eth1", "tcparams": tcparams} if tcparams else {"type": "del_qdisc", "iface": "eth1"}
                st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "user-0", "actions": [action]}]})
                return st == 200 and r.get("failures") == 0
            kind("serial", "user-0's link made serial by configure")
            through("the serial link carries about 1.5 Mbit/s", 1.1, 1.6)
            ok = shape({"qdisc": "netem", "delay": "30ms"})
            good, det, w = retry(rtt_over("user-0", "192.168.10.10", 50), 30); ex.check("a delay of the user's on top of the serial", ok and good, det, w)
            through("and the serial's speed under it", 1.1, 1.6)
            ok = shape(None)
            through("the delay removed, the serial's speed still there", 1.1, 1.6)
            # The rows above the serial need a path faster than an ethernet.
            fast = base >= 20
            if not fast:
                ex.note(f"the path carries {base:.1f} Mbit/s, the ethernet rows are not measured")
            kind("ethernet", "the kind changed to ethernet")
            if fast:
                through("ethernet carries about 9.5 Mbit/s", 7, 10)
            # A netem changed live so that it no longer caps the rate must stop capping it.
            ok = shape({"qdisc": "netem", "rate": "2mbit"})
            through("a netem of 2 Mbit/s under the ethernet's 10", 1.5, 2.1)
            ok = shape({"qdisc": "netem", "delay": "5ms"}) and ok
            if fast:
                through("the netem without its rate: the ethernet's speed again", 7, 10)
            shape(None)
            kind("", "the kind taken away")
            if fast:
                through("no cap without a kind", 15, 100000)
        ex4_firewall(ex, d)
        if restart(ex, "room-router-0"):
            ok, det, w = retry(ping(ex.ns, "user-0", "192.168.10.10"), 150); ex.check("user-0 ping 192.168.10.10 after room-router restart (replay)", ok, det, w)
            ok, det, w = retry(rtt_over("user-0", "192.168.10.10", 20), 30); ex.check("declared link delay back after the restart (replay on both ends)", ok, det, w)
    teardown(ex); return ex

def ex5():
    d = f"{EX}/5-test-full-open5gs"; ex = Example("5-test-full-open5gs", "open5gs"); setup(ex)
    ok, r = import_zip(ex.ns, f"{d}/open5gs_files.zip"); ex.check("import open5gs_files.zip", ok, r if not ok else "")
    if deploy(ex, f"{d}/topology-network-test-big.json"):
        configure(ex, f"{d}/network_conf.json")
        for pod, ip, what in (("amf-0", "10.5.0.12", "NRF"), ("amf-0", "10.5.0.18", "MongoDB"), ("smf-0", "10.5.1.10", "UPF N4")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 60); ex.check(f"{pod} ping {ip} ({what})", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "upf-0", "ip link show ogstun", "UP"), 90); ex.check("upf-0 ogstun UP", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "nrf-0", "curl -s --http2-prior-knowledge http://10.5.0.12:7777/nnrf-nfm/v1/nf-instances", "nf-instances/"), 120); ex.check("NRF lists registered NF instances", ok, det, w)
        configure(ex, f"{d}/subscriber_conf.json", "subscriber_conf (README step 11)")
        # Three UEs, each a subscriber of its own, share the air behind the gNB.
        for ue in ("ue-0", "ue-1", "ue-2"):
            ok, det, w = retry(contains(ex.ns, ue, "ip addr show uesimtun0 2>&1", "inet "), 300); ex.check(f"{ue} uesimtun0 has an IP (5G registration + PDU session)", ok, det, w)
            if ok:
                ok, det, w = retry(contains(ex.ns, ue, "ip route", "uesimtun0"), 30); ex.check(f"{ue} default route via uesimtun0", ok, det, w)
            else:
                evidence(ex, [ue, "gnb-0", "air-0", "amf-0", "smf-0", "upf-0"])
        # Restart a node without 5G session state. Restarting amf-0 drops the NGAP
        # association and strands the UE with a tunnel the gNB no longer knows.
        # README step 9: the WebUI through a worker, by the port the topology declares
        # on the edge router and its forward on eth0.
        worker = declared_port(ex, "edge-router-0", 9999)
        if worker:
            ok, det, w = retry(worker_page(worker), 90); ex.check("the WebUI answers on a worker's port", ok, det, w)
        st, r = api("GET", f"/state/{ex.ns}")
        rows = [o for o in (r.get("objects") or []) if o.get("kind") == "Service"] if st == 200 and isinstance(r, dict) else []
        ex.check("the state page lists the port's Service and nothing left over", len(rows) == 1 and rows[0].get("role") == "exposed-port" and rows[0].get("node") == "edge-router" and not rows[0].get("orphan"), rows or r)
        if restart(ex, "webui-0"):
            ok, det, w = retry(ping(ex.ns, "webui-0", "10.5.3.1"), 90); ex.check("webui-0 ping its gateway after restart (replay)", ok, det, w)
            if worker:
                ok, det, w = retry(worker_page(worker), 120); ex.check("the WebUI answers on the worker's port after its restart", ok, det, w)
    teardown(ex); return ex

def wait_vyos_api(ex, pods, timeout=120):
    """Measures the gap between Ready and the guest HTTP API answering. With the
    API-aware readiness probe this must be ~0 s, since Ready already implies it."""
    for pod in pods:
        def f(pod=pod):
            rc, out = kexec(ex.ns, pod, "vyos_api retrieve '{\"op\":\"showConfig\",\"path\":[\"system\",\"host-name\"]}' >/dev/null 2>&1 && echo API_OK", timeout=40)
            return "API_OK" in out, out[-120:]
        ok, det, w = retry(f, timeout, every=3)
        ex.check(f"{pod} VyOS HTTP API answers right at Ready (gap should be ~0 s)", ok and w < 3, f"gap {w}s {det}", w)

def vyos_op(ns, pod, cmd, needle):
    def f():
        rc, out = kexec(ns, pod, f"ssh_qemu /opt/vyatta/bin/vyatta-op-cmd-wrapper {cmd}", timeout=40)
        return needle in out, out[-300:]
    return f

def ex6_firewall(ex, d):
    """README step 11: router-0's firewall, LAN 1 kept to the internet and only the web
    published, then router-0 restarted. Input and output policies on VyOS must leave
    KubeNDT its way into the guest, which every inspection and the replay go through."""
    ns = ex.ns
    page = lambda pod, url: contains(ns, pod, f"wget -qO- -T 5 {url} 2>&1", "<")
    uplink = next(a["cidr"].split("/")[0] for t in json.load(open(f"{d}/network_conf.json"))["targets"] if t["pod"] == "router-0"
                  for a in t["actions"] if a["type"] == "replace_ip")
    def rows(family, chain):
        return [r for r in (inspect(ns, "router-0", "firewall_rules") or []) if r.get("family") == family and r.get("chain") == chain]
    def rules_are(family, chain, want):
        def f():
            got = rows(family, chain)
            numbers = [r["rule"] for r in got if r.get("rule") != "policy"]
            policy = next((r.get("action") for r in got if r.get("rule") == "policy"), None)
            return numbers == want and policy == "drop", f"{numbers}, policy {policy}"
        return f
    def counted(family, chain, rule):
        got = rows(family, chain)
        return any(r.get("rule") == rule and int(r.get("packets") or 0) > 0 for r in got), got
    tens = lambda n: [str(10 * i) for i in range(1, n + 1)]
    sets = (("4", "forward", tens(6)), ("4", "input", tens(4)), ("6", "forward", tens(2)))

    ok, det, w = retry(ping(ns, "host-1", "10.0.0.10"), 60); ex.check("host-1 pings host-0, no firewall yet", ok, det, w)
    ok, det, w = retry(ping(ns, "host-1", "10.0.2.10"), 60); ex.check("host-1 pings host-2, no firewall yet", ok, det, w)
    ok, det, w = retry(page("host-1", "http://10.0.4.10"), 60); ex.check("host-1 reaches web-server, no firewall yet", ok, det, w)
    ok, det, w = retry(guest_ping(ns, "router-1", "fd00:a::10"), 60); ex.check("router-1 pings host-0 over IPv6, no firewall yet", ok, det, w)
    ok, det, w = retry(answered(ns, "host-1", "10.0.1.1", 22), 30); ex.check("router-0 answers host-1 on a closed port, no firewall yet", ok, det, w)
    internet = ping(ns, "host-1", "8.8.8.8")()[0]
    if not internet:
        ex.note("host-1 does not reach 8.8.8.8 through router-0's snat, the internet rows are not checked")
    outside = bool(os.environ.get("EXTERNAL_FROM"))
    if outside:
        ok, det, w = retry(external(uplink), 60); ex.check(f"the published web answers on {uplink} from outside, no firewall yet", ok, det, w)
        outside = ok
        ok, det, w = retry(external(uplink, 22, answer=True), 30); ex.check("router-0 answers a closed port on its uplink from outside, no firewall yet", ok, det, w)
    else:
        ex.note("EXTERNAL_FROM unset, router-0's uplink is not reached from outside")

    configure(ex, f"{d}/network_conf_firewall.json", label="configure (firewall on router-0)")
    applied = time.time()
    for family, chain, want in sets:
        ok, det, w = retry(rules_are(family, chain, want), 30); ex.check(f"router-0 IPv{family} {chain}: rules {want[0]} to {want[-1]} in order, policy drop", ok, det, w)
    ok, det, w = retry(lambda: (bool(inspect(ns, "router-0", "interfaces")), "no rows"), 30); ex.check("KubeNDT still reads router-0's guest behind its input policy", ok, det, w)
    ok, det, w = retry(ping(ns, "host-0", "10.0.2.10"), 30); ex.check("host-0 still pings host-2 (forward 20)", ok, det, w)
    ok, det, w = retry(page("host-0", "http://10.0.4.10"), 30); ex.check("host-0 still reaches web-server (forward 20)", ok, det, w)
    ok, det, w = retry(ping(ns, "host-2", "10.0.0.10"), 30); ex.check("host-2 still pings host-0 (forward 40)", ok, det, w)
    ok, det, w = retry(ping(ns, "host-0", "fd00:10::2"), 30); ex.check("host-0 still pings router-1 over IPv6 (IPv6 forward 20)", ok, det, w)
    ok, det, w = retry(ping(ns, "host-1", "10.0.1.1"), 30); ex.check("host-1 still pings its gateway (input 40)", ok, det, w)
    ok, det, w = retry(answered(ns, "host-0", "10.0.0.1", 22), 30); ex.check("router-0 still answers LAN 0 (input 30)", ok, det, w)
    ok, det, w = retry(negated(ping(ns, "host-1", "10.0.0.10", count=2)), 30); ex.check("host-1 no longer pings host-0 (forward policy)", ok, det, w)
    ok, det, w = retry(negated(ping(ns, "host-1", "10.0.2.10", count=2)), 30); ex.check("host-1 no longer pings host-2 (forward policy)", ok, det, w)
    ok, det, w = retry(negated(page("host-1", "http://10.0.4.10")), 30); ex.check("host-1 no longer reaches web-server (forward policy)", ok, det, w)
    ok, det, w = retry(negated(guest_ping(ns, "router-1", "fd00:a::10", count=2)), 30); ex.check("router-1 no longer pings host-0 over IPv6 (IPv6 forward policy)", ok, det, w)
    ok, det, w = retry(negated(answered(ns, "host-1", "10.0.1.1", 22)), 30); ex.check("router-0 no longer answers host-1 on a closed port (input policy)", ok, det, w)
    if internet:
        ok, det, w = retry(ping(ns, "host-1", "8.8.8.8"), 30); ex.check("host-1 still reaches the internet (forward 50)", ok, det, w)
        ok, det = counted("4", "forward", "50"); ex.check("router-0 counted host-1's way out (forward 50)", ok, det)
    if outside:
        ok, det, w = retry(external(uplink), 60); ex.check("the published web still answers from outside (forward 60)", ok, det, w)
        ok, det, w = retry(negated(external(uplink, 22, answer=True)), 30); ex.check("router-0 no longer answers its uplink's closed port from outside (input policy)", ok, det, w)
    ok, det = counted("4", "forward", "20"); ex.check("router-0 counted LAN 0's connections (forward 20)", ok, det)
    # Without input 20 the adjacency would go when router-1's dead interval runs out.
    time.sleep(max(0, 45 - (time.time() - applied)))
    ok, det, w = retry(inspect_has(ns, "router-0", "ospf_neighbors", "state", "Full"), 30); ex.check("router-0 OSPF still Full 45 s after the firewall (input 20)", ok, det, w)

    if restart(ex, "router-0"):
        for family, chain, want in sets:
            ok, det, w = retry(rules_are(family, chain, want), 120); ex.check(f"router-0 IPv{family} {chain} back after its restart (replay)", ok, det, w)
        ok, det, w = retry(inspect_has(ns, "router-0", "ospf_neighbors", "state", "Full"), 180); ex.check("router-0 OSPF Full again behind its input policy", ok, det, w)
        ok, det, w = retry(ping(ns, "host-0", "10.0.2.10"), 120); ex.check("host-0 pings host-2 after router-0's restart", ok, det, w)
        ok, det, w = retry(negated(ping(ns, "host-1", "10.0.0.10", count=2)), 30); ex.check("host-1 still cannot ping host-0 after the restart", ok, det, w)
        if internet:
            ok, det, w = retry(ping(ns, "host-1", "8.8.8.8"), 60); ex.check("host-1 reaches the internet after router-0's restart (snat)", ok, det, w)
        if outside:
            ok, det, w = retry(external(uplink), 90); ex.check("the published web answers from outside after router-0's restart", ok, det, w)

def ex6():
    d = f"{EX}/6-test-vyos"; ex = Example("6-test-vyos", "vyos"); setup(ex)
    upload_dir(ex, f"{d}/files")
    if deploy(ex, f"{d}/topology-network-test-vyos.json"):
        wait_vyos_api(ex, ["router-0", "router-1"])
        configure(ex, f"{d}/network_conf.json")
        ok, det, w = retry(inspect_has(ex.ns, "router-0", "ospf_neighbors", "state", "Full"), 240); ex.check("router-0 OSPF Full with router-1", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "router-1", "ospf_interfaces", interface="eth2", area="0.0.0.0", passive="yes"), 60); ex.check("router-1, in OSPF interface by interface, holds LAN 2 passive", ok, det, w)
        for ip in ("10.0.1.10", "10.0.2.10", "10.0.4.10"):
            ok, det, w = retry(ping(ex.ns, "host-0", ip), 90); ex.check(f"host-0 ping {ip}", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-0", "fd00:10::2"), 90); ex.check("host-0 ping fd00:10::2 over IPv6 (router-1 route6 back through router-0)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-0", "wget -qO- http://10.0.4.10 2>&1", "<"), 60); ex.check("host-0 wget web-server (mounted index.html)", ok, det, w)
        # A link given to a running VyOS and taken back. With KubeNDT Meshnet and an image that
        # can, the guest gets and loses a NIC and the router is not recreated.
        on_fork = ((client.cluster_status()[1] or {}).get("meshnet") or {}).get("path") == "fork"
        if on_fork and any(p.get("name") == "router-0" and p.get("liveLinks") for p in (client.pods(ex.ns) or [])):
            uid = lambda: C.kubectl_json(["-n", ex.ns, "get", "pod", "router-0"])["metadata"]["uid"]
            before = uid()
            link = {"node": "host-3", "localIntf": "eth2", "peerNode": "router-0", "peerIntf": "eth6", "localIp": "10.0.6.10/24", "peerIp": "10.0.6.1/24"}
            st, r = api("POST", f"/network/modify-network/{ex.ns}", body={"add": {"links": [link]}})
            ex.check("a link added to the running router-0, not recreated", st == 200 and "router-0" not in (r.get("restarted_pods") or []) and uid() == before, r if st != 200 else {k: r.get(k) for k in ("restarted_pods", "warnings")})
            ok, det, w = retry(ping(ex.ns, "host-3", "10.0.6.1"), 60); ex.check("host-3 ping router-0 over the link added live", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "router-0", "ospf_neighbors", "state", "Full"), 30); ex.check("router-0 OSPF still Full after it", ok, det, w)
            st, r = api("POST", f"/network/modify-network/{ex.ns}", body={"delete": {"links": [link]}})
            ex.check("the link removed from the running router-0, not recreated", st == 200 and uid() == before and not [x for x in (r.get("warnings") or []) if x.get("kind") == "interface_not_released"], r if st != 200 else {k: r.get(k) for k in ("restarted_pods", "warnings")})
            ok, det, w = retry(ping(ex.ns, "host-0", "10.0.2.10"), 60); ex.check("host-0 still reaches 10.0.2.10 after it", ok, det, w)
        else:
            ex.note("router-0 does not take links live here (stock Meshnet, or an image without the helper): the live link step is skipped")
        ex6_firewall(ex, d)
        # An address on lo of each router and a loopback added on router-1, all three in OSPF.
        configure(ex, f"{d}/network_conf_loopbacks.json", label="configure (loopbacks on both routers)")
        ok, det, w = retry(inspect_has(ex.ns, "router-0", "routes", "destination", "10.255.0.2/32"), 90); ex.check("router-0 learns router-1's loopback by OSPF", ok, det, w)
        for pod, ip, what in (("host-0", "10.255.0.2", "router-1's lo"), ("host-0", "10.0.50.1", "the loopback added on router-1"), ("host-2", "10.255.0.1", "router-0's lo")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 90); ex.check(f"{pod} ping {ip} ({what})", ok, det, w)
        # A static route behind OSPF on distance 200, used once OSPF loses the prefix, and a null route for the site's /16.
        configure(ex, f"{d}/network_conf_backup_route.json", label="configure (backup routes and a null route on router-0)")
        ok, det, w = retry(inspect_row(ex.ns, "router-0", "routes", destination="10.0.2.0/24", protocol="ospf", status=""), 60); ex.check("router-0 still follows OSPF to LAN 2, the backup route behind it", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "router-0", "routes", destination="10.0.2.0/24", protocol="static", distance="200", status="not installed"), 30); ex.check("the backup waits on distance 200", ok, det, w)
        ok, det, w = retry(vyos_op(ex.ns, "router-0", "show ip route 10.0.77.1", "blackhole"), 30); ex.check("router-0 drops what no LAN of the site matches (null route)", ok, det, w)
        configure(ex, label="configure (router-0 eth1 passive in ospf)", body={"targets": [{"pod": "router-0", "actions": [{"type": "ospf_remove_no_passive", "iface": "eth1"}]}]})
        ok, det, w = retry(inspect_row(ex.ns, "router-0", "routes", destination="10.0.2.0/24", protocol="static", distance="200", status=""), 150); ex.check("with OSPF silent the backup route takes over", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-0", "10.0.2.10"), 60); ex.check("host-0 still pings host-2, over the backup", ok, det, w)
        configure(ex, label="configure (router-0 eth1 active in ospf again)", body={"targets": [{"pod": "router-0", "actions": [{"type": "ospf_no_passive", "iface": "eth1"}]}]})
        ok, det, w = retry(inspect_row(ex.ns, "router-0", "routes", destination="10.0.2.0/24", protocol="ospf", status=""), 150); ex.check("and OSPF takes the prefix back", ok, det, w)
        # LAN 3 takes its address from router-1, which answers names for LAN 2 and LAN 3.
        configure(ex, f"{d}/network_conf_dhcp_dns.json", label="configure (dhcp and dns on router-1)")
        ok, det, w = retry(contains(ex.ns, "host-3", "ip -4 -o addr show eth1 | grep -c 'inet 10\\.0\\.3\\.1[0-9][0-9]/'", "1"), 90); ex.check("host-3 took an address of router-1's pool", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "router-1", "dhcp_leases", hostname="host-3", pool="10.0.3.0/24"), 60); ex.check("router-1 lists its lease", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-3", "wget -qO- -T 5 http://web.lab 2>&1", "web-server"), 120); ex.check("host-3 opens the web server by the name router-1 answers", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-2", "nslookup host-3.lab 2>&1", "10.0.3.1"), 120); ex.check("host-2, with its fixed address, resolves host-3 by the name of its lease", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-0", "10.0.4.10"), 60); ex.check("the rest of the lab still routes", ok, det, w)
        # One LAN on both routers: host-4 behind router-0 and host-5 behind router-1, on ports with no
        # address, bridged at each end with a VXLAN tunnel between the loopbacks. The gateway is router-1's.
        ok, det, w = retry(negated(ping(ex.ns, "host-4", "10.0.5.20", count=2)), 30); ex.check("host-4 does not reach host-5, no tunnel yet", ok, det, w)
        configure(ex, f"{d}/network_conf_vxlan.json", label="configure (a vxlan tunnel and a bridge on both routers)")
        for pod, local, remote in (("router-0", "10.255.0.1", "10.255.0.2"), ("router-1", "10.255.0.2", "10.255.0.1")):
            ok, det, w = retry(inspect_row(ex.ns, pod, "vxlan_tunnels", interface="vxlan10", vni="10", local=local, remote=remote, bridge="br0", mtu="1450", state="UP"), 30); ex.check(f"{pod} holds its end of the tunnel, a port of br0 at the links' MTU", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-4", "10.0.5.20"), 60); ex.check("host-4 pings host-5, behind the other router on its own LAN", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-4", "traceroute -n -w 1 -q 1 -m 3 10.0.5.20 2>&1", " 1  10.0.5.20"), 30); ex.check("in one hop", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-4", "wget -qO- -T 5 http://10.0.4.10 2>&1", "<"), 60); ex.check("host-4 reaches web-server through a gateway that is on router-1", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "host-0", "10.0.5.10"), 90); ex.check("host-0 pings host-4, the LAN learnt by OSPF from router-1", ok, det, w)
        rc, mac = kexec(ex.ns, "host-5", "cat /sys/class/net/eth1/address")
        learnt = lambda: (any(r.get("mac") == mac.strip() and r.get("interface") == "vxlan10" for r in (inspect(ex.ns, "router-0", "bridge_fdb") or [])), mac.strip())
        ok, det, w = retry(learnt, 30); ex.check("router-0's MAC table has host-5 behind the tunnel", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "host-4", "ping -c 2 -W 2 -s 1422 10.0.5.20 2>&1", " 0% packet loss"), 20); ex.check("a packet as large as the links carry crosses once the tunnel has told its size", ok, det, w)
        if restart(ex, "router-1"):
            ok, det, w = retry(ping(ex.ns, "host-0", "10.0.2.10"), 300); ex.check("host-0 ping 10.0.2.10 after router-1 restart (VyOS replay)", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "router-0", "ospf_neighbors", "state", "Full"), 120); ex.check("router-0 OSPF Full again after router-1 restart", ok, det, w)
            for ip, what in (("10.255.0.2", "its lo"), ("10.0.50.1", "its added loopback")):
                ok, det, w = retry(ping(ex.ns, "host-0", ip), 120); ex.check(f"host-0 ping {ip} after router-1 restart ({what}, replayed)", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "host-3", "wget -qO- -T 5 http://web.lab 2>&1", "web-server"), 300); ex.check("host-3 opens the web server by its name after router-1 restart (pool and names replayed)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "host-4", "10.0.5.20"), 120); ex.check("host-4 pings host-5 after router-1 restart (tunnel and bridge replayed)", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "host-4", "wget -qO- -T 5 http://10.0.4.10 2>&1", "<"), 120); ex.check("and reaches web-server through the bridge's address again", ok, det, w)
        # A forward on a VyOS router's own eth0, for a port opened on the workers: the
        # image masquerades what it sends in, and nothing of the lab's own.
        configure(ex, body={"targets": [{"pod": "router-0", "actions": [
            {"type": "enable_dnat", "iface": "eth0", "externalPort": 8080, "internalIP": "10.0.4.10", "internalPort": 80, "protocol": "tcp"},
            {"type": "firewall_add_rule", "chain": "forward", "rule": 65, "action": "accept", "in_iface": "eth0", "dst_cidr": "10.0.4.10/32", "protocol": "tcp", "dst_port": 80}]}]},
                  label="configure (the web server forwarded on router-0's eth0)")
        worker = open_port(ex, "router-0", 8080)
        if worker:
            ok, det, w = retry(worker_page(worker, "web-server"), 60); ex.check("the web server answers on a worker's port through the VyOS router", ok, det, w)
        kexec(ex.ns, "host-0", "wget -qO- -T 5 http://10.0.4.10 >/dev/null 2>&1")
        rc, out, _ = C.kubectl(["-n", ex.ns, "logs", "web-server-0", "--tail=1"], 30)
        ex.check("and a lab's own connection through that router keeps its address", out.startswith("10.0.0.10 "), out[:120])
    teardown(ex); return ex


def ex7():
    d = f"{EX}/7-test-dual-stack"; ex = Example("7-test-dual-stack", "dual-stack"); setup(ex)
    upload_dir(ex, f"{d}/files")
    if deploy(ex, f"{d}/topology-network-test-dual-stack.json"):
        configure(ex, f"{d}/network_conf.json")
        for pod, addr in (("laptop-0", "192.168.10.11/24"), ("laptop-0", "fd00:10::11/64"), ("web-0", "fd00:20::10/64"), ("sensor-0", "fd00:20::50/64"), ("printer-0", "fd00:30::10/64")):
            ok, det, w = retry(contains(ex.ns, pod, "ip -o addr show dev eth1", addr), 30); ex.check(f"{pod} eth1 carries {addr}", ok, det, w)
        rc, out = kexec(ex.ns, "sensor-0", "ip -4 -o addr show dev eth1"); ex.check("sensor-0 is IPv6 only", rc == 0 and out.strip() == "", out)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf_neighbors", "10.0.0.2"), 120); ex.check("office-router OSPFv2 Full with lab-router", ok, det, w)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf_neighbors", "10.0.0.3"), 120); ex.check("office-router OSPFv2 Full with branch-router, a freeRtr", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "office-router-0", "ospf_interfaces", interface="eth1", area="0.0.0.0", passive="yes"), 30); ex.check("office-router holds its LAN interface passive in OSPFv2", ok, det, w)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf6_neighbors", "10.0.0.2"), 120); ex.check("office-router OSPFv3 Full with lab-router", ok, det, w)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf6_neighbors", "10.0.0.3"), 120); ex.check("office-router OSPFv3 Full with branch-router", ok, det, w)
        for what in ("ospf_neighbors", "ospf6_neighbors"):
            ok, det, w = retry(full_with(ex.ns, "branch-router-0", what, "10.0.0.1"), 60); ex.check(f"branch-router reads office-router Full in its own {what}", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "office-router-0", 'vtysh -c "show ipv6 route fd00:20::/64"', "ospf6"), 60); ex.check("office-router learns the lab prefix by OSPFv3", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "laptop-0", "192.168.20.10"), 60); ex.check("laptop-0 ping web over IPv4 (OSPFv2)", ok, det, w)
        for ip in ("fd00:20::10", "fd00:20::50"):
            ok, det, w = retry(ping(ex.ns, "laptop-0", ip), 60); ex.check(f"laptop-0 ping {ip} over IPv6 (OSPFv3)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "sensor-0", "wget -qO- http://[fd00:20::10] 2>&1", "dual stack"), 60); ex.check("sensor-0 wget web over IPv6 (mounted index.html)", ok, det, w)
        for ip in ("192.168.30.10", "fd00:30::10"):
            ok, det, w = retry(ping(ex.ns, "laptop-0", ip), 90); ex.check(f"laptop-0 ping the printer at {ip} behind the freeRtr", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "printer-0", "fd00:20::50"), 60); ex.check("printer-0 ping sensor over IPv6 across the three routers", ok, det, w)
        st, r = api("GET", f"/trace/run/{ex.ns}/laptop-0?dest=fd00:30::10&method=icmp", timeout=120)
        hops = [(h.get("ip"), h.get("kind"), h.get("node")) for h in (r.get("hops") or [])] if isinstance(r, dict) else []
        ok = st == 200 and r.get("outcome") == "delivered" and [h[2] for h in hops] == ["office-router-0", "branch-router-0", "printer-0"]
        ex.check("laptop-0 traceroute to the printer over IPv6 resolves the freeRtr hop", ok, hops if st == 200 else r)
        st, r = api("GET", f"/trace/run/{ex.ns}/laptop-0?dest=fd00:20::50&method=icmp", timeout=120)
        hops = [(h.get("ip"), h.get("kind"), h.get("node")) for h in (r.get("hops") or [])] if isinstance(r, dict) else []
        ok = st == 200 and r.get("outcome") == "delivered" and [h[2] for h in hops] == ["office-router-0", "lab-router-0", "sensor-0"]
        ex.check("laptop-0 traceroute to sensor over IPv6 resolves every hop", ok, hops if st == 200 else r)
        iperf_check(ex, "laptop-0 iperf3 to web over IPv6", f"/iperf/run/{ex.ns}/laptop-0?dest=fd00:20::10&duration=3", server_pod="web-0")
        configure(ex, f"{d}/network_conf_nat66.json", label="configure (nat66 on lab-router)")
        ok, det, w = retry(contains(ex.ns, "laptop-0", "wget -qO- http://[fd00:1::2]:8080 2>&1", "dual stack"), 60); ex.check("laptop-0 wget web through the IPv6 port forward on lab-router", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "sensor-0", "fd00:10::11"), 60); ex.check("sensor-0 ping laptop-0 from behind SNAT66", ok, det, w)
        tb = toolbox_of(ex.ns, "lab-router-0")
        rc, out = C.kexec(ex.ns, "lab-router-0", "ip6tables -t nat -S", container=tb) if tb else (1, "no toolbox on lab-router-0")
        ex.check("lab-router holds the ip6tables MASQUERADE and DNAT rules", rc == 0 and "-o eth2 -j MASQUERADE" in out and "--to-destination [fd00:20::10]:80" in out, out)
        # OSPFv3: the lab side moves to a stub area of its own and the transit link gets a cost.
        configure(ex, f"{d}/network_conf_ospf6_area.json", label="configure (ospfv3 stub area and cost)")
        ok, det, w = retry(inspect_row(ex.ns, "office-router-0", "ospf6_interfaces", interface="eth2", area="0.0.0.1", cost="50"), 60); ex.check("office-router eth2 is in area 1 at cost 50", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "lab-router-0", "ospf6_interfaces", interface="eth1", area="0.0.0.1"), 60); ex.check("lab-router eth1 moved to area 1", ok, det, w)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf6_neighbors", "10.0.0.2"), 150); ex.check("office-router OSPFv3 Full with lab-router in the new area", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "lab-router-0", 'vtysh -c "show ipv6 route ospf6"', "::/0"), 120); ex.check("lab-router follows a default route from the border", ok, det, w)
        ok, det, w = retry(lacks(ex.ns, "lab-router-0", 'vtysh -c "show ipv6 route ospf6"', "fd00:10::/64"), 60); ex.check("and no longer carries the office prefix", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "office-router-0", 'vtysh -c "show ipv6 route fd00:20::/64"', "metric 60"), 90); ex.check("office-router reaches the lab prefix at metric 60 (50 and 10)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "laptop-0", "fd00:20::50"), 60); ex.check("laptop-0 ping sensor with the lab in its stub area", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "printer-0", "fd00:20::50"), 90); ex.check("printer-0 ping sensor too (the branch stays in area 0)", ok, det, w)
        # Router advertisements: the sensor loses the gateway it was told and hears of it from lab-router.
        configure(ex, f"{d}/network_conf_ra.json", label="configure (router advertisements on lab-router)")
        ok, det, w = retry(inspect_row(ex.ns, "lab-router-0", "router_adverts", interface="eth1", prefixes="fd00:20::/64", interval="10"), 30); ex.check("lab-router advertises the lab prefix on eth1", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "sensor-0", "ip -6 route show default", "via fe80:"), 30); ex.check("sensor-0 takes lab-router as its gateway from the advertisements", ok, det, w)
        rc, out = kexec(ex.ns, "sensor-0", "ip -6 route show default"); ex.check("and no longer holds the one it was told", rc == 0 and "via fd00:20::1" not in out, out)
        ok, det, w = retry(contains(ex.ns, "sensor-0", "ip -6 -o addr show dev eth1 scope global", "dynamic"), 30); ex.check("sensor-0 makes an address in the advertised prefix", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "sensor-0", "fd00:10::11"), 60); ex.check("sensor-0 ping laptop-0 through the gateway it found", ok, det, w)
        # An interface set down and up again keeps what the kernel drops with it: IPv6 addresses and the routes through it.
        for pod, iface, addr in (("lab-router-0", "eth2", "fd00:1::2/64"), ("sensor-0", "eth1", "fd00:20::50/64")):
            for action in ("link_down", "link_up"):
                configure(ex, label=f"configure ({pod} {iface} {action})", body={"targets": [{"pod": pod, "actions": [{"type": action, "iface": iface}]}]})
            ok, det, w = retry(contains(ex.ns, pod, f"ip -o addr show dev {iface}", addr), 30); ex.check(f"{pod} {iface} carries {addr} again after down and up", ok, det, w)
        ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf6_neighbors", "10.0.0.2"), 150); ex.check("office-router OSPFv3 Full again after the transit link went down and up", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "sensor-0", "ip -6 route show default", "via fe80:"), 30); ex.check("sensor-0 hears of its gateway again after its interface went down and up", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "laptop-0", "fd00:20::50"), 120); ex.check("laptop-0 ping sensor after both (its address and its gateway are back)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "laptop-0", "wget -qO- http://[fd00:1::2]:8080 2>&1", "dual stack"), 120); ex.check("laptop-0 wget through the IPv6 port forward again (it listens on the address that was dropped)", ok, det, w)
        if restart(ex, "lab-router-0"):
            ok, det, w = retry(ping(ex.ns, "laptop-0", "fd00:20::50"), 120); ex.check("laptop-0 ping sensor over IPv6 after lab-router restart (replay)", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "lab-router-0", 'vtysh -c "show ipv6 route ospf6"', "::/0"), 150); ex.check("lab-router has its default route again after the restart (stub area replayed)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "lab-router-0", "ospf6_interfaces", interface="eth2", area="0.0.0.1"), 60); ex.check("lab-router eth2 is in area 1 after the restart", ok, det, w)
            ok, det, w = retry(contains(ex.ns, "laptop-0", "wget -qO- http://[fd00:1::2]:8080 2>&1", "dual stack"), 120); ex.check("laptop-0 wget through the IPv6 port forward again after the restart (NAT66 replayed)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "lab-router-0", "router_adverts", interface="eth1", prefixes="fd00:20::/64", interval="10"), 60); ex.check("lab-router advertises again after the restart (replayed)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "sensor-0", "fd00:10::11"), 60); ex.check("sensor-0 ping laptop-0 through the advertised gateway after the restart", ok, det, w)
            ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf_neighbors", "10.0.0.2"), 150); ex.check("office-router OSPFv2 Full again after lab-router restart", ok, det, w)
            ok, det, w = retry(full_with(ex.ns, "office-router-0", "ospf6_neighbors", "10.0.0.2"), 150); ex.check("office-router OSPFv3 Full again after lab-router restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "printer-0", "fd00:20::50"), 90); ex.check("printer-0 ping sensor after lab-router restart", ok, det, w)
        if restart(ex, "branch-router-0"):
            for what, name in (("ospf_neighbors", "OSPFv2"), ("ospf6_neighbors", "OSPFv3")):
                ok, det, w = retry(full_with(ex.ns, "office-router-0", what, "10.0.0.3"), 180); ex.check(f"office-router {name} Full again with branch-router after its restart (replay)", ok, det, w)
            for ip in ("192.168.30.10", "fd00:30::10"):
                ok, det, w = retry(ping(ex.ns, "laptop-0", ip), 120); ex.check(f"laptop-0 ping the printer at {ip} after branch-router restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "printer-0", "fd00:20::50"), 90); ex.check("printer-0 ping sensor after branch-router restart", ok, det, w)
    teardown(ex); return ex


def ex8():
    d = f"{EX}/8-test-two-orgs-rip-ospf"; ex = Example("8-test-two-orgs-rip-ospf", "two-orgs"); setup(ex)
    def ia(pod):
        rc, out = kexec(ex.ns, pod, 'vtysh -c "show ip ospf route"')
        return [l.split()[2] for l in out.splitlines() if l.startswith("N IA")], out
    def path_has(pod, ip, hop):
        def f():
            rc, out = kexec(ex.ns, pod, f"traceroute -n -w 1 -q 1 {ip} 2>&1")
            return hop in out, out[-200:]
        return f
    if deploy(ex, f"{d}/topology-network-test-two-orgs-rip-ospf.json"):
        # Organization A on RIP.
        configure(ex, f"{d}/network_conf_rip.json", label="configure (organization A, rip)")
        ok, det, w = retry(lambda: (all(p in kexec(ex.ns, "ra-3", 'vtysh -c "show ip rip"')[1] for p in ("172.22.48.0/23", "172.22.50.0/25", "172.22.50.128/27")), kexec(ex.ns, "ra-3", 'vtysh -c "show ip rip"')[1][-300:]), 120); ex.check("ra-3 (RA4) learns the three LANs of A by RIP", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ha-0", "172.22.50.138"), 60); ex.check("ha-0 ping ha-2 across A (LAN A1 to LAN A6)", ok, det, w)
        # Organization B on OSPF, four areas.
        configure(ex, f"{d}/network_conf_ospf.json", label="configure (organization B, ospf)")
        ok, det, w = retry(inspect_count(ex.ns, "rb-2", "ospf_neighbors", "state", "Full", 5), 150); ex.check("rb-2 (RB3) Full with its five neighbours", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hb-0", "172.22.16.170"), 90); ex.check("hb-0 ping hb-3 across B (area 1 to area 3)", ok, det, w)
        ok, det, w = retry(lambda: ("IA 172.22.16.64/26" in ia("rb-1")[1] and "IA 172.22.16.128/25" in ia("rb-1")[1] and "172.22.16.96/27" not in ia("rb-1")[1], ia("rb-1")[1][-300:]), 120); ex.check("rb-1 (RB2) sees the area 2 and 3 aggregates, not their subnets", ok, det, w)
        # DR and BDR, area types, cost, ranges and keys.
        configure(ex, f"{d}/network_conf_ospf_advanced.json", label="configure (ospf advanced: dr, areas, cost, ranges, md5)")
        # The areas' MD5 key is in the history, masked for an account that may only look at the lab.
        st, me = api("GET", "/auth/me")
        if st == 200 and me.get("enabled") and me.get("role") in ("owner", "admin") and not client.token:
            api("DELETE", "/users/reg-guest"); st, r = api("POST", "/users", body={"username": "reg-guest", "role": "user"})
            first = r.get("password") if isinstance(r, dict) else ""
            C.Client(client.base, first, username="reg-guest").api("PUT", "/auth/password", body={"current_password": first, "new_password": "guest-regression"})
            st, acc = api("GET", f"/namespaces/access/{ex.ns}"); owner = acc.get("owner") if isinstance(acc, dict) else None
            api("PUT", f"/namespaces/access/{ex.ns}", body={"owner": owner, "guests": {"reg-guest": "viewer"}})
            g = C.Client(client.base, "guest-regression", username="reg-guest")
            retry(lambda: (g.api("GET", f"/drivers/history/{ex.ns}")[0] == 200, "no access yet"), 30, every=2)
            st, r = g.api("GET", f"/drivers/history/{ex.ns}"); text = json.dumps(r)
            ex.check("a viewer reads the history with the OSPF key masked", st == 200 and "area0key" not in text and "********" in text, st)
            st, r = g.api("GET", f"/network/export-conf/{ex.ns}"); text = json.dumps(r)
            ex.check("and the exported configuration too", st == 200 and "area0key" not in text and "********" in text, st)
            st, r = api("GET", f"/drivers/history/{ex.ns}"); ex.check("whoever runs the lab reads the key", st == 200 and "area0key" in json.dumps(r), st)
            api("PUT", f"/namespaces/access/{ex.ns}", body={"owner": owner, "guests": {}}); api("DELETE", "/users/reg-guest")
        else:
            ex.note("auth is off or the run uses a token, the masking for a viewer not exercised")
        ok, det, w = retry(lambda: ("State DR" in kexec(ex.ns, "rb-3", 'vtysh -c "show ip ospf interface eth1"')[1] and "State Backup" in kexec(ex.ns, "rb-2", 'vtysh -c "show ip ospf interface eth3"')[1], kexec(ex.ns, "rb-2", 'vtysh -c "show ip ospf interface eth3"')[1][-200:]), 120); ex.check("LAN B3: rb-3 (RB4) is DR and rb-2 (RB3) is BDR", ok, det, w)
        # FRR floods the aggregates of the ABR's other areas into a totally stubby area too, so area 3's /25 stays next to the default.
        tstub = lambda: (set(ia("rb-3")[0]) == {"0.0.0.0/0", "172.22.16.128/25"}, ia("rb-3")[1][-300:])
        ok, det, w = retry(tstub, 120); ex.check("area 2 totally stubby: rb-3 holds the default and no plain inter-area route", ok, det, w)
        ok, det, w = retry(path_has("rb-3", "172.22.16.138", "172.22.16.198"), 120); ex.check("rb-3 reaches LAN B5 through rb-5 (RB6) after the cost change", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hb-1", "172.22.16.10"), 60); ex.check("hb-1 (totally stubby area) ping hb-0 through the default from the ABR", ok, det, w)
        ok, det, w = retry(inspect_count(ex.ns, "rb-0", "ospf_neighbors", "state", "Full", 2), 120); ex.check("rb-0 (RB1) Full with both backbone neighbours over md5", ok, det, w)
        # Joining the organizations.
        configure(ex, f"{d}/network_conf_redistribute.json", label="configure (redistribution on rb-0)")
        ok, det, w = retry(lambda: (all(p in kexec(ex.ns, "ra-3", 'vtysh -c "show ip rip"')[1] for p in ("172.22.16.0/26", "172.22.16.64/26", "172.22.16.128/25")), kexec(ex.ns, "ra-3", 'vtysh -c "show ip rip"')[1][-300:]), 150); ex.check("ra-3 (RA4) learns B's aggregates by RIP (redistributed from OSPF)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "rb-1", 'vtysh -c "show ip ospf route"', "E2 172.22.48.0/23"), 120); ex.check("rb-1 (RB2) learns LAN A1 as an E2 route (redistributed from RIP)", ok, det, w)
        rc, out = kexec(ex.ns, "rb-4", 'vtysh -c "show ip ospf route"'); ex.check("rb-4 (RB5, stub area) sees no E2 routes", "E2" not in out and "IA 0.0.0.0/0" in out, out[-200:])
        for pod, ip, what in (("hb-0", "172.22.48.10", "LAN B2 to LAN A1"), ("ha-1", "172.22.16.170", "LAN A5 to LAN B6")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 90); ex.check(f"{pod} ping {ip} ({what})", ok, det, w)
        iperf_check(ex, "ha-0 iperf3 to hb-3 across both organizations (managed server)", f"/iperf/run/{ex.ns}/ha-0?dest=172.22.16.170&duration=3", server_pod="hb-3")
        # A metric on each redistribution, and B as one RIP route behind a blackhole on the border.
        configure(ex, f"{d}/network_conf_metrics.json", label="configure (metrics and a summary on rb-0)")
        ok, det, w = retry(contains(ex.ns, "rb-1", 'vtysh -c "show ip ospf route"', "E1 172.22.48.0/23"), 120); ex.check("rb-1 (RB2) holds LAN A1 as an E1 route now (metric type 1)", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "ra-3", "rip_routes", destination="172.22.16.0/22", metric="8"), 150); ex.check("ra-3 (RA4) holds B as one RIP route at metric 8 (5 at the border)", ok, det, w)
        ok, det, w = retry(inspect_no_row(ex.ns, "ra-3", "rip_routes", destination="172.22.16.64/26"), 150); ex.check("and B's aggregates one by one no longer", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "rb-0", 'vtysh -c "show ip route 172.22.18.1"', "blackhole"), 30); ex.check("rb-0 drops what no network of B matches (blackhole route)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ha-1", "172.22.16.170"), 90); ex.check("ha-1 ping hb-3 through the summary", ok, det, w)
        # BFD on B's backbone: a link cut with both interfaces up is noticed in a second, and B routes round it.
        configure(ex, f"{d}/network_conf_bfd.json", label="configure (bfd on the backbone of B)")
        ok, det, w = retry(inspect_row(ex.ns, "rb-1", "bfd_peers", peer="172.22.17.1", interface="eth1", state="up", transmit="100", multiplier="3"), 60); ex.check("rb-1 (RB2) holds a BFD session with rb-0 at 100 ms", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "rb-1", "bfd_peers", peer="172.22.17.10", interface="eth2", state="up"), 60); ex.check("and one with rb-2", ok, det, w)
        ends = (("rb-0", "eth2"), ("rb-1", "eth1"))
        pid = C.start_ping(ex.ns, "hb-0", "172.22.48.10", interval=0.2)
        time.sleep(2)
        configure(ex, label="configure (RB1-RB2 cut with a loss of 100%)", body={"targets": [{"pod": p, "actions": [{"type": "add_qdisc", "iface": i, "tcparams": {"loss": "100%"}}]} for p, i in ends]})
        ok, det, w = retry(inspect_no_row(ex.ns, "rb-1", "ospf_neighbors", neighbor="172.22.19.1"), 8, every=1); ex.check("rb-1 drops rb-0 from OSPF within seconds of the cut", ok, det, w)
        time.sleep(8)
        res = C.stop_ping(ex.ns, "hb-0", pid, interval=0.2) if pid else {}
        ex.check("hb-0's ping to ha-0 stops for 5 s at most and goes on round the cut, through rb-2", (res.get("replies") or 0) > 20 and res.get("max_gap_s", 99) <= 5, res)
        configure(ex, label="configure (RB1-RB2 mended)", body={"targets": [{"pod": p, "actions": [{"type": "del_qdisc", "iface": i}]} for p, i in ends]})
        ok, det, w = retry(inspect_count(ex.ns, "rb-1", "ospf_neighbors", "state", "Full", 2), 150); ex.check("rb-1 Full with rb-0 again once the link is mended", ok, det, w)
        if restart(ex, "rb-2"):
            ok, det, w = retry(inspect_count(ex.ns, "rb-2", "ospf_neighbors", "state", "Full", 5), 180); ex.check("rb-2 Full with its five neighbours after the restart (replay)", ok, det, w)
            ok, det, w = retry(lambda: ("IA 172.22.16.64/26" in ia("rb-1")[1] and tstub()[0], ia("rb-1")[1][-200:]), 150); ex.check("ranges and area types back after the replay", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "hb-0", "172.22.48.10"), 90); ex.check("hb-0 ping ha-0 after the ABR restart", ok, det, w)
    teardown(ex); return ex

def ex9():
    d = f"{EX}/9-test-four-orgs-bgp"; ex = Example("9-test-four-orgs-bgp", "four-orgs"); setup(ex)
    if deploy(ex, f"{d}/topology-network-test-four-orgs-bgp.json"):
        # Each organization on its own IGP first.
        configure(ex, f"{d}/network_conf_a_rip.json", label="configure (organization A, rip)")
        ok, det, w = retry(inspect_has(ex.ns, "ra-2", "rip_routes", "destination", "172.16.2.0/24"), 120); ex.check("ra-2 learns LAN A2 by RIP", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ha-0", "172.16.2.10"), 60); ex.check("ha-0 ping ha-1 across A (LAN A1 to LAN A2)", ok, det, w)
        configure(ex, f"{d}/network_conf_b_ospf.json", label="configure (organization B, ospf)")
        ok, det, w = retry(inspect_count(ex.ns, "rb-2", "ospf_neighbors", "state", "Full", 2), 120); ex.check("rb-2 Full with its two OSPF neighbours", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hb-0", "172.17.2.10"), 60); ex.check("hb-0 ping hb-1 across B", ok, det, w)
        configure(ex, f"{d}/network_conf_c_isis.json", label="configure (organization C, is-is)")
        ok, det, w = retry(inspect_count(ex.ns, "rc-2", "isis_neighbors", "state", "Up", 2), 120); ex.check("rc-2 Up with its two IS-IS neighbours", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hc-0", "172.18.2.10"), 60); ex.check("hc-0 ping hc-1 across C", ok, det, w)
        configure(ex, f"{d}/network_conf_d_isis.json", label="configure (organization D, is-is for ipv6)")
        ok, det, w = retry(inspect_count(ex.ns, "rd-2", "isis_neighbors", "state", "Up", 2), 120); ex.check("rd-2 Up with its two IS-IS neighbours over IPv6", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hd-0", "fd00:4:2::10"), 60); ex.check("hd-0 ping hd-1 across D over IPv6", ok, det, w)
        # NAT64 at D's border, then the ring.
        configure(ex, f"{d}/network_conf_d_nat64.json", label="configure (nat64 on rd-0)")
        ok, det, w = retry(inspect_has(ex.ns, "rd-2", "routes", "destination", "64:ff9b::/96"), 90); ex.check("rd-2 learns the NAT64 prefix by IS-IS", ok, det, w)
        configure(ex, f"{d}/network_conf_bgp.json", label="configure (ebgp ring)")
        for pod in ("ra-0", "rb-0", "rc-0", "rd-0"):
            ok, det, w = retry(inspect_count(ex.ns, pod, "bgp_summary", "state", "Established", 2), 120); ex.check(f"{pod} Established with both eBGP neighbours", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "ra-2", "rip_routes", "destination", "172.18.2.0/24"), 150); ex.check("ra-2 learns LAN C2 by RIP (redistributed from BGP)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "rb-1", 'vtysh -c "show ip ospf route"', "E2 172.16.1.0/24"), 120); ex.check("rb-1 learns LAN A1 as an E2 route", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "rc-2", "routes", "destination", "172.19.0.0/24"), 120); ex.check("rc-2 learns D's NAT64 pool by IS-IS (redistributed from BGP)", ok, det, w)
        for pod, ip, what in (("ha-0", "172.17.2.10", "A to B"), ("hb-0", "172.18.2.10", "B to C"), ("hc-0", "172.16.2.10", "C to A, two ASes away")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 90); ex.check(f"{pod} ping {ip} ({what})", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hd-0", "64:ff9b::172.16.1.10"), 120); ex.check("hd-0 (IPv6 only) ping ha-0 through NAT64", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hd-1", "64:ff9b::172.18.2.10"), 90); ex.check("hd-1 ping hc-1 through NAT64", ok, det, w)
        # The translator runs in rd-0's toolbox and goes with it. The same action sent again is then no duplicate.
        ex.check("rd-0's toolbox ended", end_toolbox(ex.ns, "rd-0"))
        ex.check("hd-0 no longer reaches ha-0 through NAT64", not ping(ex.ns, "hd-0", "64:ff9b::172.16.1.10", count=2)()[0])
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "rd-0", "actions": [{"type": "nat64_enable", "pool": "172.19.0.0/24"}]}]})
        res = (r.get("action_results") or [{}])[0] if isinstance(r, dict) else {}
        ex.check("nat64_enable sent again runs, not skipped as a duplicate", st == 200 and res.get("status") == "success", res.get("status") or r)
        ok, det, w = retry(ping(ex.ns, "hd-0", "64:ff9b::172.16.1.10"), 120); ex.check("hd-0 ping ha-0 through NAT64 again", ok, det, w)
        st, r = api("POST", f"/network/configure/{ex.ns}", body={"targets": [{"pod": "rd-0", "actions": [{"type": "nat64_enable", "pool": "172.19.0.0/24"}]}]})
        res = (r.get("action_results") or [{}])[0] if isinstance(r, dict) else {}
        ex.check("and once more is a duplicate, its toolbox running", st == 200 and res.get("status") == "skipped", res.get("status") or r)
        iperf_check(ex, "ha-0 iperf3 to hc-1 across the ring (managed server)", f"/iperf/run/{ex.ns}/ha-0?dest=172.18.2.10&duration=3", server_pod="hc-1")
        # B's router IDs become addresses on lo, and rb-2 gets a loopback with a network of its own.
        configure(ex, f"{d}/network_conf_b_loopbacks.json", label="configure (loopbacks in organization B)")
        ok, det, w = retry(inspect_has(ex.ns, "rb-0", "routes", "destination", "172.17.0.3/32"), 90); ex.check("rb-0 learns rb-2's loopback by OSPF", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hb-0", "172.17.0.3"), 60); ex.check("hb-0 ping rb-2's loopback", ok, det, w)
        for ip, what in (("172.17.0.3", "rb-2's loopback"), ("172.17.100.1", "the loopback added on rb-2")):
            ok, det, w = retry(ping(ex.ns, "ha-0", ip), 120); ex.check(f"ha-0 ping {ip} ({what}, carried by the ring)", ok, det, w)
        configure(ex, label="configure (rb-2 eth1 down)", body={"targets": [{"pod": "rb-2", "actions": [{"type": "link_down", "iface": "eth1"}]}]})
        ok, det, w = retry(ping(ex.ns, "hb-0", "172.17.0.3"), 90); ex.check("hb-0 still pings rb-2's loopback with one of its links down", ok, det, w)
        configure(ex, label="configure (rb-2 eth1 up)", body={"targets": [{"pod": "rb-2", "actions": [{"type": "link_up", "iface": "eth1"}]}]})
        if restart(ex, "rb-2"):
            for ip, what in (("172.17.0.3", "its lo"), ("172.17.100.1", "its added loopback")):
                ok, det, w = retry(ping(ex.ns, "ha-0", ip), 180); ex.check(f"ha-0 ping {ip} after rb-2 restart ({what}, replayed)", ok, det, w)
        # Policy on the ring: A takes D as its transit, D prepends toward A. Only what the policy settles is judged.
        configure(ex, f"{d}/network_conf_bgp_policy.json", label="configure (bgp policy)")
        ok, det, w = retry(inspect_row(ex.ns, "ra-0", "bgp_routes", prefix="172.18.2.0/24", next_hop="172.31.0.13", local_pref="200", as_path="65004 65004 65004 65003", best="yes"), 90); ex.check("ra-0 prefers D's path to LAN C2, four ASes long (LocPrf 200)", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "ra-0", "bgp_routes", prefix="172.18.2.0/24", next_hop="172.31.0.2", as_path="65002 65003", best=""), 90); ex.check("over the two ASes through B", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "ra-0", "bgp_routes", prefix="172.19.0.0/24", as_path="65004 65004 65004", best="yes"), 90); ex.check("ra-0 sees D's pool with the prepended path", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "rb-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.1", as_path="65001 65004 65004 65004", best=""), 90); ex.check("rb-0 sees D's pool through A four ASes long", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "rb-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.6", as_path="65003 65004", best="yes"), 90); ex.check("and prefers the path through C", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "ha-0", "traceroute -n -m 8 -w 1 172.18.2.10", " 172.31.0.13 "), 90); ex.check("ha-0's trace to hc-1 leaves A through D", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ha-0", "172.18.2.10"), 60); ex.check("ha-0 ping hc-1 with the policy", ok, det, w)
        # A default route from every border, in its organization's protocol, and SNAT as the way out.
        configure(ex, f"{d}/network_conf_defaults.json", label="configure (defaults and snat at the borders)")
        for pod, dest, proto in (("ra-2", "0.0.0.0/0", "rip"), ("rb-2", "0.0.0.0/0", "ospf"), ("rc-2", "0.0.0.0/0", "isis"), ("rd-2", "::/0", "isis")):
            ok, det, w = retry(inspect_row(ex.ns, pod, "routes", destination=dest, protocol=proto), 120); ex.check(f"{pod} follows a default route by {proto}", ok, det, w)
        ok, det, w = retry(lacks(ex.ns, "ra-2", "ip -4 route show default", "eth0"), 30); ex.check("ra-2 no longer follows its pod's default", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ha-0", "172.18.2.10"), 60); ex.check("ha-0 ping hc-1 with the defaults in place", ok, det, w)
        if ping(ex.ns, "ha-0", "8.8.8.8")()[0]:
            for pod in ("hb-0", "hc-0"):
                ok, det, w = retry(ping(ex.ns, pod, "8.8.8.8"), 60); ex.check(f"{pod} reaches the internet through its border", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "hd-0", "64:ff9b::8.8.8.8"), 60); ex.check("hd-0 (IPv6 only) reaches the IPv4 internet through NAT64 and the border's SNAT", ok, det, w)
        else:
            ex.note("ha-0 does not reach 8.8.8.8 through ra-0's snat, the internet rows are not checked")
        # One /16 from A, B and C; A offers B no way to D's pool, C takes nothing but the pool from D.
        configure(ex, f"{d}/network_conf_bgp_filters.json", label="configure (bgp aggregates and filters)")
        ok, det, w = retry(inspect_row(ex.ns, "rb-0", "bgp_routes", prefix="172.16.0.0/16", next_hop="172.31.0.1", as_path="65001", best="yes"), 90); ex.check("rb-0 holds A as one /16", ok, det, w)
        ok, det, w = retry(inspect_no_row(ex.ns, "rb-0", "bgp_routes", prefix="172.16.1.0/24"), 90); ex.check("and none of A's LANs (summary only)", ok, det, w)
        ok, det, w = retry(inspect_no_row(ex.ns, "rb-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.1"), 90); ex.check("rb-0 has no path to D's pool through A any more (export filter on ra-0)", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "rb-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.6", as_path="65003 65004", best="yes"), 90); ex.check("only the one through C", ok, det, w)
        ok, det, w = retry(inspect_no_row(ex.ns, "rc-0", "bgp_routes", prefix="172.16.0.0/16", next_hop="172.31.0.10"), 90); ex.check("rc-0 takes no path to A from D (import filter)", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "rc-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.10", best="yes"), 90); ex.check("and still D's pool", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "ra-2", "rip_routes", "destination", "172.18.0.0/16"), 150); ex.check("ra-2 learns C as one /16 by RIP", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "ra-0", 'vtysh -c "show ip route 172.16.77.1"', "blackhole"), 30); ex.check("ra-0 drops what no network of A matches (the aggregate's null route)", ok, det, w)
        for pod, ip, what in (("ha-0", "172.18.2.10", "A to C, out through D"), ("hc-0", "172.16.2.10", "C to A, through B alone"), ("hb-0", "172.16.1.10", "B to A")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 120); ex.check(f"{pod} ping {ip} with the summaries ({what})", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "hd-0", "64:ff9b::172.17.1.10"), 120); ex.check("hd-0 ping hb-0 through NAT64, the replies to the pool through C", ok, det, w)
        # A private tunnel between the borders of A and C: their LANs talk through it, B and D carry GRE and are no hop.
        configure(ex, f"{d}/network_conf_gre.json", label="configure (gre tunnel between A and C)")
        for pod, local, remote in (("ra-0", "172.16.0.1", "172.18.0.1"), ("rc-0", "172.18.0.1", "172.16.0.1")):
            ok, det, w = retry(inspect_row(ex.ns, pod, "gre_tunnels", interface="tun0", local=local, remote=remote, mtu="1426", state="UP"), 30); ex.check(f"{pod} holds its end of the tunnel, at the links' MTU less 24", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "ra-0", "10.255.13.2"), 90); ex.check("the two borders reach each other inside the tunnel", ok, det, w)
        for pod, ip in (("ha-0", "172.18.1.10"), ("hc-1", "172.16.2.10")):
            ok, det, w = retry(ping(ex.ns, pod, ip), 90); ex.check(f"{pod} ping {ip} through the tunnel", ok, det, w)
        st, r = api("GET", f"/trace/run/{ex.ns}/ha-0?dest=172.18.1.10&method=icmp", timeout=120)
        hops = [(h.get("ip"), h.get("kind"), h.get("node")) for h in (r.get("hops") or [])] if isinstance(r, dict) else []
        ok = st == 200 and r.get("outcome") == "delivered" and [h[2] for h in hops] == ["ra-1", "ra-0", "rc-0", "rc-1", "hc-0"] and "10.255.13.2" in [h[0] for h in hops]
        ex.check("ha-0 traceroute to hc-0: the tunnel is one hop, no router of B or D on the way", ok, hops if st == 200 else r)
        if restart(ex, "rd-0"):
            ok, det, w = retry(inspect_count(ex.ns, "rd-0", "bgp_summary", "state", "Established", 2), 180); ex.check("rd-0 Established again after the restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "rd-2", "routes", destination="::/0", protocol="isis"), 150); ex.check("rd-2 has the IPv6 default again after the restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "hd-0", "64:ff9b::172.16.1.10"), 150); ex.check("hd-0 ping ha-0 through NAT64 after the restart", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "ra-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.13", as_path="65004 65004 65004"), 150); ex.check("rd-0 prepends toward A again after the restart (replay)", ok, det, w)
        if restart(ex, "ra-0"):
            ok, det, w = retry(inspect_row(ex.ns, "ra-0", "bgp_routes", prefix="172.18.0.0/16", next_hop="172.31.0.13", local_pref="200", best="yes"), 180); ex.check("ra-0 prefers D's path again after the restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "rb-0", "bgp_routes", prefix="172.16.0.0/16", next_hop="172.31.0.1", best="yes"), 150); ex.check("ra-0 announces its /16 again after the restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_no_row(ex.ns, "rb-0", "bgp_routes", prefix="172.16.1.0/24"), 60); ex.check("and it alone", ok, det, w)
            ok, det, w = retry(inspect_no_row(ex.ns, "rb-0", "bgp_routes", prefix="172.19.0.0/24", next_hop="172.31.0.1"), 60); ex.check("and filters D's pool toward B again", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "ra-0", "gre_tunnels", interface="tun0", local="172.16.0.1", remote="172.18.0.1", mtu="1426", state="UP"), 120); ex.check("ra-0 has its tunnel again after the restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "ha-0", "172.18.2.10"), 120); ex.check("ha-0 ping hc-1 after the restart", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "ra-2", "routes", destination="0.0.0.0/0", protocol="rip"), 150); ex.check("ra-2 has the RIP default again after the restart (replay)", ok, det, w)
    teardown(ex); return ex

def ex10():
    d = f"{EX}/10-test-layer2-sdn"; ex = Example("10-test-layer2-sdn", "layer2-sdn"); setup(ex)
    if deploy(ex, f"{d}/topology-network-test-layer2-sdn.json"):
        # Bridges and classic spanning tree on the triangle, the root chosen by priority.
        configure(ex, f"{d}/network_conf_switches.json", label="configure (bridges and spanning tree)")
        ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "stp_bridges", "root", "yes"), 60); ex.check("sw1 is the spanning tree root", ok, det, w)
        ok, det, w = retry(inspect_count(ex.ns, "sw3-0", "stp_ports", "state", "blocking", 1), 90); ex.check("sw3 blocks one port of the triangle", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "sw3-0", "stp_ports", "role", "root"), 30); ex.check("sw3 has a root port", ok, det, w)
        # VLANs: each one sees itself across the trunks and nothing of the other.
        configure(ex, f"{d}/network_conf_vlans.json", label="configure (vlans)")
        ok, det, w = retry(inspect_count(ex.ns, "sw1-0", "vlan_ports", "mode", "trunk", 3), 30); ex.check("sw1 has three trunks", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "vlan_ports", "vlans", "10,20"), 30); ex.check("sw1 trunks carry VLANs 10 and 20", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 60); ex.check("h1 ping h3 (VLAN 10 across the trunk)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h2-0", "10.0.20.14"), 60); ex.check("h2 ping h4 (VLAN 20 across the trunk)", ok, det, w)
        ok, det = ping(ex.ns, "h1-0", "10.0.20.12", count=2)(); ex.check("h1 cannot ping h2 (VLAN 10 to 20, no router yet)", not ok, det)
        ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "bridge_fdb", "vlan", "20"), 30); ex.check("sw1 FDB holds MACs with their VLAN", ok, det, w)
        # Router on a stick, then the SVI takes over as the hosts' gateway.
        configure(ex, f"{d}/network_conf_router.json", label="configure (router on a stick)")
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.20.12"), 60); ex.check("h1 ping h2 through r1", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "h1-0", "traceroute -n -m 3 -w 1 10.0.20.14", "10.0.10.1 "), 30); ex.check("the first hop from h1 is r1 (10.0.10.1)", ok, det, w)
        configure(ex, f"{d}/network_conf_svi.json", label="configure (svi on sw3)")
        ok, det, w = retry(inspect_has(ex.ns, "sw3-0", "vlan_ports", "port", "br0"), 30); ex.check("sw3's bridge itself is a trunk (SVI)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "h1-0", "traceroute -n -m 3 -w 1 10.0.20.14", "10.0.10.254"), 60); ex.check("the first hop from h1 is now sw3 (10.0.10.254)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h3-0", "10.0.20.12"), 60); ex.check("h3 ping h2 through the SVI", ok, det, w)
        if restart(ex, "sw1-0"):
            ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "stp_bridges", "root", "yes"), 120); ex.check("sw1 is root again after the restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 120); ex.check("h1 ping h3 after the restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.20.12"), 60); ex.check("h1 ping h2 through the SVI after the restart", ok, det, w)
        # Second part: the OVS pair handed to Faucet, the VLANs now in its YAML from the file manager.
        for f in ("faucet.yaml", "faucet-acl.yaml"):
            ok, r = upload(ex.ns, f, f"{d}/{f}"); ex.check(f"upload {f}", ok, r if not ok else "")
        configure(ex, f"{d}/network_conf_sdn.json", label="configure (faucet takes the ovs pair)")
        ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "openflow_bridges", "connected", "yes"), 90); ex.check("sw1 is connected to the controller", ok, det, w)
        ok, det, w = retry(inspect_count(ex.ns, "ctrl-0", "datapaths", "status", "up", 2), 90); ex.check("the controller sees both datapaths up", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 90); ex.check("h1 ping h3 under faucet (VLAN 10)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h2-0", "10.0.20.14"), 60); ex.check("h2 ping h4 under faucet (VLAN 20)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.20.12"), 60); ex.check("h1 ping h2 through the SVI under faucet", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "ctrl-0", "learned_hosts", "vlan", "20"), 30); ex.check("the controller learned hosts of VLAN 20", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "openflow_flows", "actions", "pop_vlan"), 30); ex.check("sw1 carries faucet's flows", ok, det, w)
        # An ACL applied live cuts h1, the first file back lifts it.
        def cut(ns, pod, ip):
            def f():
                ok, det = ping(ns, pod, ip, count=2)()
                return not ok, det
            return f
        configure(ex, f"{d}/network_conf_acl.json", label="configure (acl cuts h1)")
        ok, det, w = retry(cut(ex.ns, "h1-0", "10.0.10.13"), 30); ex.check("h1 cannot ping h3 with the acl", ok, det, w)
        configure(ex, label="configure (acl lifted)", body={"targets": [{"pod": "ctrl-0", "actions": [{"type": "controller_apply_config", "file": "faucet.yaml"}]}]})
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 60); ex.check("h1 ping h3 with the acl lifted", ok, det, w)
        if restart(ex, "ctrl-0"):
            ok, det, w = retry(inspect_count(ex.ns, "ctrl-0", "datapaths", "status", "up", 2), 180); ex.check("both datapaths back after the controller restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 60); ex.check("h1 ping h3 after the controller restart", ok, det, w)
        if restart(ex, "sw1-0"):
            ok, det, w = retry(inspect_has(ex.ns, "sw1-0", "openflow_bridges", "connected", "yes"), 120); ex.check("sw1 is back on the controller after its restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.10.13"), 120); ex.check("h1 ping h3 after the switch restart under faucet", ok, det, w)
    teardown(ex); return ex

def counters_of(ns, pod):
    """Interface counters of a pod, by interface name."""
    st, r = api("GET", f"/pods/counters/{ns}/{pod}", timeout=60)
    return (r.get("interfaces") or {}) if st == 200 and isinstance(r, dict) else {}

def ex11():
    d = f"{EX}/11-test-p4"; ex = Example("11-test-p4", "p4"); setup(ex)
    upload_dir(ex, f"{d}/files")
    if deploy(ex, f"{d}/topology-network-test-p4.json"):
        # The hosts as the tutorials' Mininet sets them: a fixed MAC, a gateway nobody owns and its MAC as a permanent neighbor, since basic.p4 drops ARP.
        configure(ex, f"{d}/network_conf_hosts.json", label="configure (hosts: macs, gateways, static neighbors)")
        ok, det, w = retry(inspect_has(ex.ns, "h1-0", "neighbors", "state", "PERMANENT"), 30); ex.check("h1 holds its gateway as a permanent neighbor", ok, det, w)
        configure(ex, f"{d}/network_conf_switches.json", label="configure (switches: ports, basic.p4, default drop)")
        ok, det, w = retry(inspect_count(ex.ns, "s1-0", "p4_ports", "status", "up", 3), 30); ex.check("s1 has its three ports up", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "s3-0", "p4_tables", "table", "ipv4_lpm"), 30); ex.check("s3 runs basic.p4", ok, det, w)
        rows = inspect(ex.ns, "s3-0", "p4_counters"); ex.check("p4_counters answers empty, basic.p4 declares none", rows == [], rows)
        configure(ex, f"{d}/network_conf_entries.json", label="configure (the entries of the three switches)")
        ok, det, w = retry(inspect_count(ex.ns, "s1-0", "p4_entries", "action", "ipv4_forward", 3), 30); ex.check("s1 holds its three entries", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.2.2"), 60); ex.check("h1 ping h2 (s1, s2)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 60); ex.check("h1 ping h3 (s1, s3)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h2-0", "10.0.3.3"), 60); ex.check("h2 ping h3 (s2, s3)", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "h1-0", "ping -c 1 -W 2 10.0.3.3", "ttl=62"), 30); ex.check("two P4 hops on the way (ttl 64 to 62)", ok, det, w)
        bps = iperf_check(ex, "iperf h1 to h3 through two switches", f"/iperf/run/{ex.ns}/h1-0?dest=10.0.3.3&duration=5")
        # Software numbers, so a low floor; the merged frames of a link across workers used to leave a few Mbit/s.
        ex.check("TCP crosses two switches at more than 50 Mbit/s", bps > 50e6, f"{bps / 1e6:.1f} Mbit/s")
        # One entry replaced on s1 and h1's traffic to h3 goes round through s2; s1's counters tell which uplink carried it.
        tx = lambda c, i: (c.get(i) or {}).get("tx_packets", 0)
        before = counters_of(ex.ns, "s1-0")
        configure(ex, f"{d}/network_conf_reroute.json", label="configure (s1 sends 10.0.3.3 through s2)")
        ok, det, w = retry(inspect_count(ex.ns, "s1-0", "p4_entries", "params", "080000000200, 02", 2), 30); ex.check("two of s1's entries now leave by port 2", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3", count=20), 60); ex.check("h1 ping h3 round through s2", ok, det, w)
        after = counters_of(ex.ns, "s1-0")
        d2, d3 = tx(after, "eth2") - tx(before, "eth2"), tx(after, "eth3") - tx(before, "eth3")
        ex.check("s1 sent the pings out of eth2 (toward s2), not eth3", d2 >= 20 and d3 < 10, f"eth2 +{d2}, eth3 +{d3}")
        if restart(ex, "s2-0"):
            ok, det, w = retry(inspect_count(ex.ns, "s2-0", "p4_entries", "action", "ipv4_forward", 3), 120); ex.check("s2's program and entries are back after the restart (replay)", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.2.2"), 120); ex.check("h1 ping h2 after s2's restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 60); ex.check("h1 ping h3 through s2 after its restart", ok, det, w)
        # Second part: s1 alone swaps to ecmp.p4, and 10.0.3.3 becomes a group of two next hops picked by a hash of the flow.
        configure(ex, f"{d}/network_conf_ecmp.json", label="configure (s1 loads ecmp.p4 and its entries)")
        ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_tables", "table", "ecmp_nhop"), 30); ex.check("s1 runs ecmp.p4", ok, det, w)
        ok, det, w = retry(inspect_count(ex.ns, "s1-0", "p4_entries", "match", "ecmp_select", 2), 30); ex.check("the group has two next hops", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 60); ex.check("h1 ping h3 under ecmp", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.2.2"), 30); ex.check("h1 ping h2 under ecmp", ok, det, w)
        iperf_check(ex, "iperf h1 to h3 under ecmp", f"/iperf/run/{ex.ns}/h1-0?dest=10.0.3.3&duration=3")
        # Sixteen parallel TCP flows between the toolboxes the test left: every flow hashes to one uplink, the set spreads over both.
        t1, t3 = toolbox_of(ex.ns, "h1-0"), toolbox_of(ex.ns, "h3-0")
        if t1 and t3:
            before = counters_of(ex.ns, "s1-0")
            C.kubectl(["-n", ex.ns, "exec", "h3-0", "-c", t3, "--", "sh", "-c", "iperf3 -s -1 -p 5202 -D"], 30)
            rc, out, err = C.kubectl(["-n", ex.ns, "exec", "h1-0", "-c", t1, "--", "sh", "-c", "iperf3 -c 10.0.3.3 -p 5202 -P 16 -t 3 >/dev/null"], 90)
            after = counters_of(ex.ns, "s1-0")
            d2, d3 = tx(after, "eth2") - tx(before, "eth2"), tx(after, "eth3") - tx(before, "eth3")
            ex.check("sixteen flows spread over both uplinks of s1", rc == 0 and d2 > 200 and d3 > 200, f"rc {rc}, eth2 +{d2}, eth3 +{d3} {err[-120:] if rc else ''}")
        else:
            ex.note("no toolboxes on h1 and h3, the flow spread was not measured")
        # Third part: the three switches on mcast.p4 with a group each, a tree over the triangle; a host's echoes to 224.1.1.1 reach the other two and never come back round.
        configure(ex, f"{d}/network_conf_mcast.json", label="configure (mcast.p4 on the three switches and a group each)")
        ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_multicast_groups", "ports", "1, 2, 3"), 30); ex.check("s1 holds group 1 with its three ports", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "s3-0", "p4_entries", "action", "set_multicast_group"), 30); ex.check("s3 maps 224.0.0.0/4 to the group", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 60); ex.check("h1 ping h3 on mcast.p4 (the ecmp entries kept)", ok, det, w)
        rx = lambda pod: (counters_of(ex.ns, pod).get("eth1") or {}).get("rx_packets", 0)
        def mcast_from(src, label):
            before = {h: rx(h) for h in ("h1-0", "h2-0", "h3-0")}
            C.kubectl(["-n", ex.ns, "exec", src, "--", "ping", "-c", "5", "-W", "1", "224.1.1.1"], 30)  # no replies by design
            got = {h: rx(h) - before[h] for h in before}
            others = [h for h in got if h != src]
            ex.check(label, all(got[h] >= 5 for h in others) and got[src] < 3, ", ".join(f"{h} +{got[h]}" for h in got))
        mcast_from("h1-0", "h1's five echoes to 224.1.1.1 reach h2 and h3")
        mcast_from("h3-0", "h3's reach h1 and h2, none comes back to h3")
        # Fourth part: arp.p4 on the three switches, the hosts without their static neighbours; the switches answer the gateways' ARP, learn the hosts' MACs and ask for one they have not learned.
        configure(ex, f"{d}/network_conf_arp.json", label="configure (arp.p4 on the three switches, the hosts without static neighbors)")
        rows = inspect(ex.ns, "h1-0", "neighbors"); ex.check("h1 no longer holds its gateway as a permanent neighbor", rows is not None and not any("PERMANENT" in str(r) for r in rows), rows)
        ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 60); ex.check("h1 ping h3 on arp.p4 (the first echo asks for h3)", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "h2-0", "10.0.3.3"), 60); ex.check("h2 ping h3 on arp.p4", ok, det, w)
        gw = lambda: (lambda rows: (rows is not None and any("10.0.1.10" in str(r) and "PERMANENT" not in str(r) for r in rows), rows))(inspect(ex.ns, "h1-0", "neighbors"))
        ok, det, w = retry(gw, 30); ex.check("h1 resolved its gateway by ARP, s1 answered", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "s3-0", "p4_registers", "hex", "0x80000000333"), 30); ex.check("s3 learned h3's MAC in its register", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_counters", "counter", "arp_counter"), 30); ex.check("s1 counts the ARP requests it answered", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "h1-0", "ping -c 1 -W 2 10.0.3.3", "ttl=62"), 30); ex.check("still two P4 hops on the way", ok, det, w)
        if restart(ex, "s1-0"):
            ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_entries", "action", "arp_reply"), 120); ex.check("arp.p4 and its entries are back on s1 after the restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_multicast_groups", "ports", "1, 2, 3"), 60); ex.check("s1's multicast group is back after the restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "h1-0", "10.0.3.3"), 120); ex.check("h1 ping h3 after s1's restart (s1 asks for h1 again)", ok, det, w)
            ok, det, w = retry(inspect_has(ex.ns, "s1-0", "p4_registers", "hex", "0x80000000111"), 30); ex.check("s1 learned h1's MAC again", ok, det, w)
            mcast_from("h1-0", "h1's echoes to 224.1.1.1 reach h2 and h3 after the restart")
    teardown(ex); return ex

def ex12():
    d = f"{EX}/12-test-openwrt-home-office"; ex = Example("12-test-openwrt-home-office", "home-office"); setup(ex)
    upload_dir(ex, f"{d}/files")
    if deploy(ex, f"{d}/topology-network-test-home-office.json"):
        web = lambda pod, url, word: contains(ex.ns, pod, f"wget -qO- -T 4 {url} 2>&1", word)  # noqa: E731
        shut = lambda pod, url: negated(contains(ex.ns, pod, f"wget -qO- -T 3 {url} 2>&1", "<html>"))  # noqa: E731
        # Two homes behind their routers' NAT and the office with its VLANs, each handing out its own addresses.
        configure(ex, f"{d}/network_conf_homes.json", label="configure (provider and homes: bridges, nat, dhcp and dns)")
        configure(ex, f"{d}/network_conf_office.json", label="configure (office: vlans, nat, the public web, dhcp and dns)")
        configure(ex, f"{d}/network_conf_hosts.json", label="configure (hosts ask for their addresses)")
        for pod, want, what in (("user-pc-0", "inet 192.168.1.1", "an address of its home's pool"), ("nas-0", "inet 192.168.1.10/24", "the address kept for its MAC"),
                                ("admin-pc-0", "inet 192.168.2.1", "an address of its home's pool"), ("staff-0", "inet 10.20.10.1", "an address of the staff VLAN's pool")):
            ok, det, w = retry(contains(ex.ns, pod, "ip -4 -o addr show eth1", want), 60); ex.check(f"{pod} got {what}", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "user-home-0", "dhcp_leases", hostname="nas", address="192.168.1.10", pool="192.168.1.0/24"), 30); ex.check("the user's router lists the NAS's lease", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://nas.home", "NAS"), 60); ex.check("the user's pc opens the NAS by the name of its lease", ok, det, w)
        ok, det, w = retry(inspect_count(ex.ns, "switch-0", "vlan_ports", "mode", "access", 5), 30); ex.check("the office's switch has five access ports and a trunk", ok, det, w)
        ok, det, w = retry(web("staff-0", "http://intranet.office.example", "Intranet"), 60); ex.check("a member of staff opens the intranet by its name", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://198.51.100.2", "Office web"), 60); ex.check("the office's public web answers a home on the router's address", ok, det, w)
        ok, det = shut("user-pc-0", "http://10.20.10.10")(); ex.check("the intranet does not, with no VPN", ok, det)
        node = next((a["address"] for a in C.kubectl_json(["get", "nodes"])["items"][0]["status"]["addresses"] if a["type"] == "InternalIP"), "")
        ok, det, w = retry(ping(ex.ns, "user-pc-0", node), 60); ex.check(f"a home pc reaches a node of the cluster ({node}) through both NATs", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "staff-0", node), 60); ex.check("and so does the office's staff", ok, det, w)
        # The office's router ends the VPN, each pc brings its own end up from its file.
        configure(ex, f"{d}/network_conf_vpn.json", label="configure (wireguard on the office's router)")
        ok, det, w = retry(inspect_count(ex.ns, "office-0", "wg_peers", "interface", "wg0", 2), 30); ex.check("the office lists its two peers", ok, det, w)
        configure(ex, f"{d}/network_conf_connect.json", label="configure (both pcs bring their tunnel up)")
        ok, det, w = retry(inspect_row(ex.ns, "office-0", "wg_peers", name="user", allowed_ips="10.8.0.2/32"), 30); ex.check("the user's peer is there by name", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "office-0", "wg_peers", "endpoint", "203.0.113.2:"), 60); ex.check("the office sees the user call from its home router's address", ok, det, w)
        ok, det, w = retry(inspect_has(ex.ns, "office-0", "wg_peers", "endpoint", "203.0.113.6:"), 60); ex.check("and the admin from the other home's", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "user-pc-0", "cat /etc/resolv.conf", "nameserver 10.8.0.1"), 30); ex.check("the tunnel brings the office's resolver", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://intranet.office.example", "Intranet"), 60); ex.check("the user opens the intranet by its name through the VPN", ok, det, w)
        ok, det, w = retry(web("admin-pc-0", "http://intranet-admin.office.example:8080", "Intranet management"), 60); ex.check("the admin opens the intranet's management panel", ok, det, w)
        ok, det, w = retry(web("admin-pc-0", "http://web-admin.office.example:8080", "Web management"), 60); ex.check("and the public web's", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://www.office.example", "Office web"), 60); ex.check("the public web has a name now, and its public address", ok, det, w)
        # Before the firewall the user's own file is all that keeps it out of the management VLAN.
        widen = "wg set wg0 peer $(wg show wg0 peers) allowed-ips 10.8.0.1/32,10.20.10.0/24,10.20.20.0/24 && ip route replace 10.20.20.0/24 dev wg0"
        rc, out = kexec(ex.ns, "user-pc-0", widen); ex.check("the user widens its own end of the tunnel", rc == 0, out)
        ok, det, w = retry(web("user-pc-0", "http://10.20.20.10:8080", "Intranet management"), 30); ex.check("and gets into the management panel, nothing at the office stops it yet", ok, det, w)
        configure(ex, f"{d}/network_conf_firewall.json", label="configure (firewall: who goes where)")
        ok, det, w = retry(shut("user-pc-0", "http://10.20.20.10:8080"), 30); ex.check("with the firewall the user is out of the management VLAN, whatever its own end says", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://intranet.office.example", "Intranet"), 30); ex.check("and still opens the intranet", ok, det, w)
        ok, det, w = retry(web("admin-pc-0", "http://intranet-admin.office.example:8080", "Intranet management"), 30); ex.check("the admin still opens the management panels", ok, det, w)
        ok, det, w = retry(web("admin-pc-0", "http://intranet.office.example", "Intranet"), 30); ex.check("and the intranet", ok, det, w)
        ok, det, w = retry(web("user-pc-0", "http://198.51.100.2", "Office web"), 30); ex.check("the public web is still open to anyone", ok, det, w)
        ok, det = answered(ex.ns, "user-pc-0", "198.51.100.2", 443)(); ex.check("the office router's own web interface is not, from outside", not ok, det)
        ok, det, w = retry(web("staff-0", "http://intranet.office.example", "Intranet"), 30); ex.check("staff still opens the intranet", ok, det, w)
        ok, det = shut("staff-0", "http://10.20.20.10:8080")(); ex.check("and not its management panel", ok, det)
        ok, det, w = retry(ping(ex.ns, "staff-0", node), 30); ex.check("staff still gets out", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "office-0", "firewall_rules", chain="forward", rule="30", action="accept"), 30); ex.check("the office lists the user's rule", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "office-0", "firewall_rules", chain="forward", rule="policy", family="4", action="drop"), 30); ex.check("and a policy of drop on what crosses it", ok, det, w)
        # README step 9: the router's web interface and the office's web through a
        # worker, by the two ports the topology declares, once the router lets them in on eth0.
        worker, public = declared_port(ex, "office-0", 80), declared_port(ex, "office-0", 8080)
        if worker and public:
            ok, det = worker_page(worker, "LuCI")(); ex.check("the office router's web interface stays shut on the worker's port without its rule", not ok, det)
            ok, det = worker_page(public, "Office web")(); ex.check("and so does the office's web on the second port", not ok, det)
            configure(ex, f"{d}/network_conf_expose.json", label="configure (the web interface and the public web let in on eth0)")
            ok, det, w = retry(worker_page(worker, "LuCI"), 30); ex.check("the web interface answers on its port with the rule", ok, det, w)
            ok, det, w = retry(worker_page(public, "Office web"), 30); ex.check("and the office's web on the second, by the forward on eth0", ok, det, w)
        if restart(ex, "office-0"):
            ok, det, w = retry(web("user-pc-0", "http://intranet.office.example", "Intranet"), 240); ex.check("the user's tunnel is back after the office's restart (replay), called by its keepalive", ok, det, w)
            ok, det, w = retry(web("admin-pc-0", "http://web-admin.office.example:8080", "Web management"), 120); ex.check("and the admin's", ok, det, w)
            ok, det, w = retry(shut("user-pc-0", "http://10.20.20.10:8080"), 30); ex.check("the user is still out of the management VLAN", ok, det, w)
            ok, det, w = retry(web("user-pc-0", "http://198.51.100.2", "Office web"), 60); ex.check("the public web answers after it", ok, det, w)
            if worker and public:
                ok, det, w = retry(worker_page(worker, "LuCI"), 60); ex.check("and the router's web interface on the same worker's port", ok, det, w)
                ok, det, w = retry(worker_page(public, "Office web"), 60); ex.check("and the office's web on its own", ok, det, w)
        if restart(ex, "user-home-0"):
            ok, det, w = retry(web("user-pc-0", "http://10.20.10.10", "Intranet"), 240); ex.check("the user's tunnel is back after its home router's restart, through a NAT that forgot it", ok, det, w)
            ok, det, w = retry(web("user-pc-0", "http://192.168.1.10", "NAS"), 180); ex.check("and its home's NAS still answers at home", ok, det, w)
    teardown(ex); return ex

def ex13():
    d = f"{EX}/13-test-mpls-core"; ex = Example("13-test-mpls-core", "mpls-core"); setup(ex)
    A, B = "192.168.1.10", "192.168.2.10"
    def cut(pod, ip):
        def f():
            ok, det = ping(ex.ns, pod, ip, count=2)()
            return not ok, det
        return f
    def knows_no_site(pod):
        """A core router with no route for either site: the hosts' networks are in BGP alone, which the core does not run."""
        def f():
            rows = inspect(ex.ns, pod, "routes")
            held = [r.get("destination") for r in rows or [] if str(r.get("destination", "")).startswith("192.168.")]
            return rows is not None and not held, held
        return f
    def by_p2(pod, ip, index):
        """What pod sends to ip through p2 carries the label that index makes in p2's block. p2 is a freeRtr,
        which does not always keep its block where it is asked: the block is the one pe1 reads it with."""
        def f():
            block = next((r.get("block", "") for r in inspect(ex.ns, "pe1-0", "sr_nodes") or [] if r.get("node") == "p2-0"), "")
            rc, out = kexec(ex.ns, pod, f"ip route get {ip}")
            first = block.split("-")[0]
            return first.isdigit() and f"encap mpls  {int(first) + index} via 10.0.0.9" in out, f"p2's block {block or 'unknown'}, {out.strip()[:120]}"
        return f
    def through_p3(want):
        """Twenty pings from site-a to site-b, and whether they came into p3 from p1, read from p3's interface counters."""
        def f():
            before = (counters_of(ex.ns, "p3-0").get("eth1") or {}).get("rx_packets", 0)
            rc, out = kexec(ex.ns, "site-a-0", f"ping -c 20 -i 0.2 -W 1 {B} 2>&1 | tail -2", timeout=40)
            came = (counters_of(ex.ns, "p3-0").get("eth1") or {}).get("rx_packets", 0) - before
            return " 0% packet loss" in out and (came >= 18 if want else came <= 6), f"{came} packets into p3, {out.strip()[-80:]}"
        return f
    if deploy(ex, f"{d}/topology-network-test-mpls-core.json"):
        # The core in IS-IS and BGP between the two edges, the sites' networks in BGP alone: nothing crosses.
        configure(ex, f"{d}/network_conf_core.json", label="configure (the core's IS-IS and BGP between the edges)")
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "bgp_summary", neighbor="10.255.0.4", state="Established"), 150); ex.check("pe1 BGP Established with pe2, loopback to loopback across the core", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "bgp_routes", prefix="192.168.2.0/24", next_hop="10.255.0.4", best="yes"), 90); ex.check("pe1 holds site B's network from pe2", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pe2-0", "bgp_routes", prefix="192.168.1.0/24", next_hop="10.255.0.1", best="yes"), 90); ex.check("pe2 holds site A's from pe1", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p1-0", "isis_neighbors", interface="eth2", state="Up"), 60); ex.check("p1 IS-IS Up with p2, a freeRtr", ok, det, w)
        for pod in ("p1-0", "p2-0", "p3-0"):
            ok, det, w = retry(knows_no_site(pod), 30); ex.check(f"{pod} has no route for either site", ok, det, w)
        ok, det, w = retry(cut("site-a-0", B), 30); ex.check("site-a cannot reach site-b: the core drops what it has no route for", ok, det, w)
        # A path written by hand, one action a router, each way.
        configure(ex, f"{d}/network_conf_by_hand.json", label="configure (a path written by hand, each way)")
        ok, det, w = retry(ping(ex.ns, "site-a-0", B), 60); ex.check("site-a ping site-b over the path written by hand", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "pe1-0", f"ip route get {B}", "encap mpls  2001"), 30); ex.check("pe1 sends it with label 2001", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p1-0", "mpls_labels", label="2001", out_label="2002", gateway="10.0.0.6"), 30); ex.check("p1 hands 2001 on to p2 as 2002", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p2-0", "mpls_labels", label="2002", out_label="none", gateway="10.0.0.10"), 30); ex.check("p2, the freeRtr, takes 2002 off toward pe2", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p2-0", "mpls_labels", label="3001", out_label="3002", gateway="10.0.0.5"), 30); ex.check("and carries the way back, 3001 as 3002", ok, det, w)
        ok, det, w = retry(knows_no_site("p1-0"), 30); ex.check("p1 still has no route for either site", ok, det, w)
        # LDP in its place: the path by hand goes and the routers hand the labels out themselves.
        configure(ex, f"{d}/network_conf_ldp.json", label="configure (the path by hand out, LDP on the five)")
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "ldp_neighbors", neighbor="10.255.0.2", interface="eth2", state="operational"), 120); ex.check("pe1 LDP session up with p1", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p1-0", "ldp_neighbors", neighbor="10.0.0.6", interface="eth2", state="operational"), 120); ex.check("p1 LDP session up with the freeRtr, known by its link's address", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p2-0", "ldp_neighbors", neighbor="10.255.0.4", interface="ethernet2", state="operational"), 120); ex.check("the freeRtr LDP session up with pe2", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "ldp_bindings", prefix="10.255.0.4/32", neighbor="10.255.0.2", in_use="yes"), 90); ex.check("pe1 learned a label for pe2's loopback from p1, in use", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "site-a-0", B), 90); ex.check("site-a ping site-b over LDP's labels", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "pe1-0", f"ip route get {B}", "encap mpls"), 30); ex.check("pe1 sends it with a label, BGP's route resolved over the labelled way to pe2", ok, det, w)
        rc, out = kexec(ex.ns, "pe1-0", "vtysh -c 'show running-config' | grep -c '^ip route'; true"); ex.check("pe1 holds no route by hand", out.strip().splitlines()[-1:] == ["0"], out)
        ok, det, w = retry(inspect_no_row(ex.ns, "p1-0", "mpls_labels", origin="static"), 30); ex.check("p1 holds no label entry by hand", ok, det, w)
        ok, det, w = retry(knows_no_site("p2-0"), 30); ex.check("the freeRtr still has no route for either site", ok, det, w)
        # Segment routing in LDP's place: the label for a router is the same on the whole path.
        configure(ex, f"{d}/network_conf_segment_routing.json", label="configure (LDP out, segment routing on the five)")
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "sr_nodes", node="pe2-0", prefix="10.255.0.4/32", index="4", label="16004", block="16000-23999"), 120); ex.check("pe1 reads pe2 with index 4, label 16004", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "sr_nodes", node="p2-0", prefix="10.255.0.3/32", index="3"), 120); ex.check("and the freeRtr with index 3, in the block it keeps", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "p2-0", "sr_nodes", node="pe1-0", index="1", label="16001"), 120); ex.check("the freeRtr reads pe1 with the label it sends it with", ok, det, w)
        ok, det, w = retry(inspect_no_row(ex.ns, "pe1-0", "ldp_neighbors", neighbor="10.255.0.2"), 30); ex.check("pe1 has no LDP neighbor left", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "pe1-0", f"ip route get {B}", "encap mpls  16004"), 90); ex.check("pe1 sends what goes to site B with pe2's label", ok, det, w)
        ok, det, w = retry(by_p2("pe2-0", A, 1), 90); ex.check("pe2 sends what goes to site A with pe1's index in the block of its neighbor, the freeRtr", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "site-a-0", B), 90); ex.check("site-a ping site-b over segment routing", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "site-a-0", f"ping -c 3 -W 2 -s 1372 {B} 2>&1", " 0% packet loss"), 60); ex.check("with packets that fill the sites' 1400, the labels fitting in the core's MTU", ok, det, w)
        ok, det, w = retry(through_p3(False), 60); ex.check("the shortest way does not go through p3", ok, det, w)
        # A route with two labels: site B's network through p3, which is no neighbor of pe1.
        configure(ex, f"{d}/network_conf_steer.json", label="configure (site B's network through p3, two labels)")
        ok, det, w = retry(contains(ex.ns, "pe1-0", "ip route show 192.168.2.0/24", "encap mpls  16005/16004 via 10.0.0.2"), 30); ex.check("pe1 holds the route with p3's label, then pe2's", ok, det, w)
        ok, det, w = retry(through_p3(True), 60); ex.check("site-a reaches site-b through p3", ok, det, w)
        ok, det, w = retry(by_p2("pe2-0", A, 1), 30); ex.check("the way back is the shortest still, a path is one way", ok, det, w)
        st, r = api("GET", f"/trace/run/{ex.ns}/site-a-0?dest={B}&method=icmp", timeout=120)
        hops = [h.get("node") for h in (r.get("hops") or [])] if isinstance(r, dict) else []
        ex.check("site-a's trace is delivered, its edge the first hop and the FRR core routers silent", st == 200 and r.get("outcome") == "delivered" and hops[:1] == ["pe1-0"] and hops[-1:] == ["site-b-0"], hops if st == 200 else r)
        if restart(ex, "pe1-0"):
            ok, det, w = retry(contains(ex.ns, "pe1-0", "ip route show 192.168.2.0/24", "encap mpls  16005/16004 via 10.0.0.2"), 240); ex.check("pe1 holds the route with its two labels after its restart (replay)", ok, det, w)
            ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "bgp_summary", neighbor="10.255.0.4", state="Established"), 180); ex.check("pe1 BGP Established with pe2 again", ok, det, w)
            ok, det, w = retry(through_p3(True), 180); ex.check("site-a reaches site-b through p3 after pe1's restart", ok, det, w)
        if restart(ex, "p2-0"):
            ok, det, w = retry(inspect_row(ex.ns, "pe1-0", "sr_nodes", node="p2-0", prefix="10.255.0.3/32", index="3"), 300); ex.check("the freeRtr is back in segment routing after its restart (replay)", ok, det, w)
            ok, det, w = retry(through_p3(True), 180); ex.check("site-a reaches site-b through p3 and the freeRtr after its restart", ok, det, w)
            ok, det, w = retry(ping(ex.ns, "site-b-0", A), 90); ex.check("site-b ping site-a", ok, det, w)
    teardown(ex); return ex

def ex14():
    d = f"{EX}/14-test-two-domains-pce"; ex = Example("14-test-two-domains-pce", "two-domains"); setup(ex)
    A, C, D = "192.168.11.10", "192.168.21.10", "192.168.22.10"
    spots = (("c2-0", "eth1"), ("b1-0", "eth1"), ("c4-0", "eth1"), ("b2-0", "eth1"))
    def way(row):
        """Thirty pings from pa to pd, and where they crossed each domain: what c2 took from c1 or b1 from
        e1 in the first, c4 from c3 or b2 from e3 in the second. The row is the PCEs' path, below the shortest."""
        def f():
            before = [(counters_of(ex.ns, p).get(i) or {}).get("rx_packets", 0) for p, i in spots]
            rc, out = kexec(ex.ns, "pa-0", f"ping -c 30 -i 0.2 -W 1 {D} 2>&1 | tail -2", timeout=60)
            c2, b1, c4, b2 = [(counters_of(ex.ns, p).get(i) or {}).get("rx_packets", 0) - n for (p, i), n in zip(spots, before)]
            fits = (c2 >= 27 and b1 <= 8 and c4 >= 27 and b2 <= 8) if row else (b1 >= 27 and c2 <= 8 and b2 >= 27 and c4 <= 8)
            return " 0% packet loss" in out and fits, f"c2 {c2}, b1 {b1}, c4 {c4}, b2 {b2}; {out.strip()[-70:]}"
        return f
    def line(src, dst, ip, port):
        """dst serves one line over TCP and src fetches it."""
        def f():
            kexec(ex.ns, dst, f"(echo line-of-{dst} | nc -l -p {port} >/dev/null 2>&1 &) ; sleep 1")
            rc, out = kexec(ex.ns, src, f"nc -w 4 {ip} {port} </dev/null")
            return f"line-of-{dst}" in out, out[-120:]
        return f
    def cut(pod, ip):
        def f():
            ok, det = ping(ex.ns, pod, ip, count=2)()
            return not ok, det
        return f
    if deploy(ex, f"{d}/topology-network-test-two-domains-pce.json"):
        # Two cores in IS-IS, BGP between the edges of each and between the two borders: only the borders' hosts meet.
        configure(ex, f"{d}/network_conf_core.json", label="configure (loopbacks, IS-IS and BGP in both domains)")
        ok, det, w = retry(inspect_row(ex.ns, "e1-0", "bgp_summary", neighbor="10.1.255.4", state="Established"), 240); ex.check("e1 BGP Established with e2, two XRd, loopback to loopback", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e2-0", "bgp_summary", neighbor="10.0.0.2", state="Established"), 180); ex.check("e2 (XRd) BGP Established with e3 (FRR) across the border", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e3-0", "bgp_summary", neighbor="10.2.255.4", state="Established"), 180); ex.check("e3 BGP Established with e4", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e1-0", "bgp_routes", prefix="192.168.22.0/24", next_hop="10.1.255.4", as_path="65002", best="yes"), 180); ex.check("e1 holds pd's network from e2, through the other AS", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e4-0", "bgp_routes", prefix="192.168.11.0/24", next_hop="10.2.255.1", best="yes"), 180); ex.check("e4 holds pa's network from e3", ok, det, w)
        rows = inspect(ex.ns, "c1-0", "routes"); ex.check("c1 has no route for any host's network", rows is not None and not [r for r in rows if str(r.get("destination", "")).startswith("192.168.")], rows)
        ok, det, w = retry(ping(ex.ns, "pb-0", C), 90); ex.check("pb ping pc, the hosts behind the two borders", ok, det, w)
        ok, det, w = retry(cut("pa-0", D), 30); ex.check("pa cannot reach pd: the cores drop what they have no route for", ok, det, w)
        # Segment routing in both: everything crosses, the shortest way.
        configure(ex, f"{d}/network_conf_segment_routing.json", label="configure (segment routing on the twelve)")
        ok, det, w = retry(inspect_row(ex.ns, "e1-0", "sr_nodes", node="c2-0", index="3", label="16003", block="16000-23999"), 180); ex.check("e1 (XRd) reads c2 (FRR) with index 3, label 16003", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e3-0", "sr_nodes", node="e4-0", index="4", label="16004"), 180); ex.check("e3 reads e4 with the same label in its own domain", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "pa-0", D), 180); ex.check("pa ping pd across both domains", ok, det, w)
        ok, det, w = retry(ping(ex.ns, "pd-0", A), 90); ex.check("pd ping pa", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "e3-0", f"ip route get {D}", "encap mpls  16004 via 10.2.0.14"), 60); ex.check("e3 sends to pd with e4's label, below", ok, det, w)
        ok, det, w = retry(way(False), 90); ex.check("pa reaches pd the shortest way, below in both domains", ok, det, w)
        ok, det, w = retry(line("pa-0", "pd-0", D, 8081), 30); ex.check("a line over TCP from pa to pd", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "pa-0", f"ping -c 3 -W 2 -s 1372 {D} 2>&1", " 0% packet loss"), 60); ex.check("with packets that fill the hosts' 1400", ok, det, w)
        # The links told, a PCE in each domain, the way below made expensive, a policy on the first edge of each.
        configure(ex, f"{d}/network_conf_pce.json", label="configure (the links told, the PCEs, a policy on e1 and on e3)")
        ok, det, w = retry(inspect_row(ex.ns, "pce1-0", "pce_clients", client="10.1.255.1", state="up"), 240); ex.check("pce1 holds its session with e1, two XRd", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pce2-0", "pce_clients", client="10.2.255.1", state="up"), 240); ex.check("pce2 (XRd) holds its session with e3 (FRR)", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e1-0", "srte_policies", color="10", endpoint="10.1.255.4", state="up", minimize="te", labels="16003/16004"), 240); ex.check("e1's policy is up by the row: c2's label, then e2's", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "e3-0", "srte_policies", color="10", endpoint="10.2.255.4", state="up", minimize="te", labels="16003/16004", binding_label="1000000"), 240); ex.check("e3's too, under its binding label", ok, det, w)
        ok, det, w = retry(inspect_row(ex.ns, "pce2-0", "pce_paths", client="10.2.255.1", endpoint="10.2.255.4", state="active", minimize="te", labels="16003/16004"), 60); ex.check("pce2 lists the path it gave e3", ok, det, w)
        ok, det, w = retry(way(False), 90); ex.check("the policies carry nothing yet: pa reaches pd below still", ok, det, w)
        # The colour on what the far edge tells: the traffic goes into the policies.
        configure(ex, f"{d}/network_conf_colour.json", label="configure (colour 10 on what e2 tells e1 and e4 tells e3)")
        ok, det, w = retry(contains(ex.ns, "e3-0", f"ip route get {D}", "encap mpls  16003/16004 via 10.2.0.2"), 90); ex.check("e3 sends to pd with the PCE's two labels, toward the row", ok, det, w)
        ok, det, w = retry(way(True), 120); ex.check("pa reaches pd by the row in both domains", ok, det, w)
        ok, det, w = retry(line("pa-0", "pd-0", D, 8082), 30); ex.check("a line over TCP from pa to pd", ok, det, w)
        ok, det, w = retry(line("pd-0", "pa-0", A, 8083), 30); ex.check("and from pd to pa", ok, det, w)
        ok, det, w = retry(contains(ex.ns, "pa-0", f"ping -c 3 -W 2 -s 1372 {D} 2>&1", " 0% packet loss"), 60); ex.check("with packets that fill the hosts' 1400, two labels on them", ok, det, w)
        bps = iperf_check(ex, "pa-0 iperf3 to pd across both domains (managed server)", f"/iperf/run/{ex.ns}/pa-0?dest={D}&duration=5", server_pod="pd-0")
        ex.check("the transfer is a real one, over 20 Mbit/s through four XRd and FRR routers each way", bps >= 20e6, f"{bps / 1e6:.1f} Mbit/s")
        st, r = api("GET", f"/trace/run/{ex.ns}/pa-0?dest={D}&method=icmp", timeout=120)
        hops = [h.get("node") for h in (r.get("hops") or [])] if isinstance(r, dict) else []
        ex.check("pa's trace is delivered through e1, e2, e3 and e4", st == 200 and r.get("outcome") == "delivered" and [h for h in hops if h] == ["e1-0", "e2-0", "e3-0", "e4-0", "pd-0"], hops if st == 200 else r)
        if restart(ex, "e1-0"):
            ok, det, w = retry(inspect_row(ex.ns, "e1-0", "srte_policies", color="10", state="up", labels="16003/16004"), 420); ex.check("e1, an XRd, has its policy and its path after its restart (replay)", ok, det, w)
            ok, det, w = retry(way(True), 300); ex.check("pa reaches pd by the row after e1's restart", ok, det, w)
        if restart(ex, "e3-0"):
            ok, det, w = retry(inspect_row(ex.ns, "e3-0", "srte_policies", color="10", state="up", labels="16003/16004"), 420); ex.check("e3, the FRR edge, has its policy and its path after its restart (replay)", ok, det, w)
            ok, det, w = retry(way(True), 300); ex.check("pa reaches pd by the row after e3's restart", ok, det, w)
            ok, det, w = retry(line("pa-0", "pd-0", D, 8084), 60); ex.check("and a line over TCP still", ok, det, w)
    teardown(ex); return ex

# ---------- what a deploy and a modify check ----------
def checks():
    """What a deploy and a modify refuse, what a scale and an update keep, that the
    way to another topology is what the difference says and that a topology read
    back deploys again, on a lab of three hosts."""
    ns = "checks-lab"; ex = Example("checks", ns)
    setup(ex)
    host = lambda name, **more: {"name": name, "image": "alpine:3.24.2", "type": "host", **more}
    link = lambda node, intf, peer, peer_intf, net, **more: {"node": node, "localIntf": intf, "peerNode": peer, "peerIntf": peer_intf,
                                                             "localIp": f"10.9.{net}.1/24", "peerIp": f"10.9.{net}.2/24", **more}
    deploy_ = lambda body: api("POST", f"/network/deploy-network/{ns}", body=body)
    modify_ = lambda body: api("POST", f"/network/modify-network/{ns}", body=body)
    says = lambda r, word: isinstance(r, dict) and word in str(r.get("error"))
    # The interfaces of a pod whose links declare something, as its Topology keeps them.
    attrs = lambda pod: sorted(json.loads(C.kubectl(["-n", ns, "get", "topology", pod, "-o", "jsonpath={.metadata.annotations.kubendt/link-attrs}"], 30)[1] or "{}"))

    def end(pod, intf, peer_ip, mtu, second, delayed):
        """The MTU, the addresses and the delay a link end carries."""
        def f():
            rc, out = kexec(ns, pod, f"cat /sys/class/net/{intf}/mtu; ip -o -4 addr show dev {intf}; ping -c 3 -W 2 {peer_ip} | tail -1")
            avg = float(m.group(1)) if (m := re.search(r"= [\d.]+/([\d.]+)/", out)) else -1
            return out.split()[:1] == [str(mtu)] and (not second or second in out) and avg >= 0 and (avg >= 25) == delayed, out[-300:]
        return f

    # An image built on site that no worker has is told before anything is made, and a driver says where its own comes from.
    nowhere = "localhost/kubendt-regression-nothing:1"
    st, r = api("GET", f"/network/image/{ns}?image={nowhere}"); w = r.get("workers") if isinstance(r, dict) else None
    ex.check("an image built on site that nobody imported is on no worker", st == 200 and r.get("state") == "workers" and isinstance(w, dict) and w.get("have") == [] and len(w.get("lack") or []) > 0, r)
    st, r = api("POST", f"/network/diff-network/{ns}", body={"nodes": [{"name": "v1", "image": nowhere, "driver": "VyOSRouterDriver"}], "links": []})
    told = [w.get("detail", "") for w in (r.get("warnings") or []) if w.get("kind") == "image_not_on_workers"] if isinstance(r, dict) else []
    ex.check("a node on it is warned of, with the folder its driver builds it from", st == 200 and len(told) == 1 and "no worker reports having it. Build it from deploy/custom_images/vyos" in told[0], r)
    st, r = api("GET", "/drivers/"); source = {d["name"]: d.get("imageSource") for d in (r.get("drivers") or [])} if isinstance(r, dict) else {}
    ex.check("the drivers of images built on site say so, and whose software XRd is", (source.get("VyOSRouterDriver") or {}).get("built") == "deploy/custom_images/vyos" and "Cisco" in (source.get("XRDRouterDriver") or {}).get("terms", "") and source.get("FRRRouterDriver") is None, source)

    st, r = deploy_({"nodes": [host("h1")], "links": [link("h1", "eth1", "ghost", "eth1", 1)]})
    ex.check("a deploy with a link to a node it does not have is refused", st == 400 and says(r, "does not exist"), r)
    st, r = deploy_({"nodes": [host("h1"), host("h2")], "links": [link("h1", "eth1", "h2-1", "eth1", 1)]})
    ex.check("and one with a link to a replica its node does not have", st == 400 and says(r, "out of replicas range"), r)
    st, r = deploy_({"nodes": [host("h1"), host("h2")], "links": [link("h1", "eth1", "h2", "eth1", 1)]})
    ex.check("deploy", st == 200, r if st != 200 else "")
    if st != 200:
        teardown(ex); return ex

    # A node added with no link is checked as one that comes with links.
    for what, node, word in (("a mount whose file is missing", host("h3", mounts=[{"file": "nope.txt", "mountTo": "/etc/nope.txt"}]), "does not exist"),
                             ("an env name that is none", host("h3", env={"1BAD-NAME": "x"}), "invalid environment variable name"),
                             ("no image", {"name": "h3", "type": "host"}, "image is required")):
        st, r = modify_({"add": {"nodes": [node]}})
        ex.check(f"a node added alone with {what} is refused", st == 400 and says(r, word), r)
    rc, out, _ = C.kubectl(["-n", ns, "get", "statefulsets,topologies", "-o", "name"], 30)
    ex.check("and nothing of it was made", "h3" not in out, out)

    # A modify refused for one of its parts applies none of them.
    st, r = modify_({"add": {"nodes": [host("h3")]}})
    ex.check("a third host with no link", st == 200, r if st != 200 else "")
    def lab():
        net = api("GET", f"/network/get-network/{ns}")[1]
        return sorted((n["name"], n["replicas"]) for n in net["nodes"]), sorted(l["uid"] for l in net["links"])
    before = lab()
    old = link("h1", "eth1", "h2", "eth1", 1)
    for what, body, word in (
            ("an add on an interface in use", {"delete": {"nodes": ["h3"]}, "add": {"nodes": [host("h4")], "links": [link("h4", "eth1", "h1", "eth1", 5)]}}, "already in use"),
            ("an add to a node it deletes", {"delete": {"nodes": ["h3"], "links": [old]}, "add": {"links": [link("h1", "eth1", "h3", "eth1", 5)]}}, "does not exist"),
            ("a scale-up with a link on an interface in use", {"delete": {"nodes": ["h3"]}, "scale": [{"name": "h2", "replicas": 2}], "add": {"links": [link("h2-1", "eth1", "h1", "eth1", 5)]}}, "already in use")):
        st, r = modify_(body)
        ex.check(f"a modify with {what} is refused", st == 400 and says(r, word), r)
        now = lab(); ex.check("and changes nothing", now == before, (before, now))
    # What it deletes is free for what it adds.
    st, r = modify_({"delete": {"nodes": ["h3"], "links": [old]}, "add": {"nodes": [host("h3")], "links": [link("h1", "eth1", "h3", "eth1", 6), link("h2", "eth1", "h3", "eth2", 7)]}})
    ex.check("one that uses again the name and the interfaces it frees", st == 200, r if st != 200 else "")
    ok, det, w = retry(contains(ns, "h1-0", "ping -c 2 -W 2 10.9.6.2", " 0% packet loss"), 60); ex.check("and its links carry traffic", ok, det, w)

    # A link to a replica the same modify makes keeps what it declares.
    declared = {"mtu": 1400, "delay": "30ms"}
    up = link("h1", "eth2", "h2-1", "eth1", 2, **declared); up["localIp"] = ["10.9.2.1/24", "10.9.3.1/24"]
    st, r = modify_({"scale": [{"name": "h2", "replicas": 2}], "add": {"links": [up]}})
    ex.check("a scale-up with a link to the new replica", st == 200 and r.get("add_links_count") == 1, r)
    if st == 200:
        if r.get("warnings"): ex.note(f"scale-up warnings: {r['warnings']}")
        ok, det, w = retry(end("h1-0", "eth2", "10.9.2.2", 1400, "10.9.3.1/24", True), 60); ex.check("the link has its MTU, its second address and its delay", ok, det, w)
        ok, det, w = retry(contains(ns, "h2-1", "cat /sys/class/net/eth1/mtu", "1400"), 30); ex.check("on the new replica's end too", ok, det, w)
        ex.check("h1-0 holds the link's attributes", attrs("h1-0") == ["eth2"], attrs("h1-0"))
        # And a scale-down takes them from the pod that stays.
        st, r = modify_({"scale": [{"name": "h2", "replicas": 1}]})
        ex.check("the scale-down", st == 200, r if st != 200 else "")
        ex.check("h1-0 keeps no attributes of the link that went", attrs("h1-0") == [], attrs("h1-0"))
        st, r = modify_({"add": {"links": [link("h2-0", "eth2", "h1", "eth2", 4)]}})
        ex.check("a plain link on the interface that was freed", st == 200, r if st != 200 else "")
        ok, det, w = retry(end("h1-0", "eth2", "10.9.4.1", 1450, "", False), 60); ex.check("which carries nothing of the old one", ok and "10.9.3.1" not in str(det), det, w)

        # A node changed in place: only what the request names, and a node that does not come up goes back.
        uid = lambda pod: C.kubectl_json(["-n", ns, "get", "pod", pod])["metadata"]["uid"]
        node = lambda name: next(n for n in api("GET", f"/network/get-network/{ns}")[1]["nodes"] if n["name"] == name)
        st, r = api("POST", f"/network/configure/{ns}", body={"targets": [{"pod": "h1-0", "actions": [{"type": "add_static_route", "dst_cidr": "10.99.0.0/16", "gateway": "10.9.4.2"}]}]})
        ex.check("a route on h1", st == 200 and r.get("failures") == 0, r)
        routed = contains(ns, "h1-0", "ip route", "10.99.0.0/16 via 10.9.4.2")
        was, pods = node("h1"), (uid("h1-0"), uid("h2-0"))
        for what, body, word in (("of a node that is not there", {"update": {"nodes": [{"name": "ghost", "image": "x"}]}}, "does not exist"),
                                 ("with a field no node has", {"update": {"nodes": [{"name": "h1", "imagee": "x"}]}}, "unknown field"),
                                 ("of the replicas, which are scale's", {"update": {"nodes": [{"name": "h1", "replicas": 2}]}}, "'scale'"),
                                 ("of a node it deletes", {"update": {"nodes": [{"name": "h1", "image": "x"}]}, "delete": {"nodes": ["h1"]}}, "delete.nodes"),
                                 ("of a link's address", {"update": {"links": [{"node": "h1", "localIntf": "eth2", "localIp": "10.9.8.1/24"}]}}, "an address"),
                                 ("of a link that is not there", {"update": {"links": [{"node": "h1", "localIntf": "eth7", "mtu": 1400}]}}, "eth7"),
                                 ("of a link it deletes", {"update": {"links": [{"node": "h1", "localIntf": "eth2", "mtu": 1400}]}, "delete": {"links": [link("h2-0", "eth2", "h1", "eth2", 4)]}}, "delete")):
            st, r = modify_(body); ex.check(f"an update {what} is refused", st == 400 and says(r, word), r)
        st, r = modify_({"update": {"nodes": [{"name": "h1", "image": was["image"], "icon": "server"}]}})
        ex.check("an update of the icon alone recreates nothing", st == 200 and (uid("h1-0"), uid("h2-0")) == pods and node("h1").get("icon") == "server", r if st != 200 else "")
        st, r = modify_({"update": {"nodes": [{"name": "h1", "env": {"GREETING": "hello"}}]}})
        ex.check("an update of its env", st == 200 and r.get("updated_nodes") == ["h1"] and "h1-0" in (r.get("restarted_pods") or []), r)
        ok, det, w = retry(contains(ns, "h1-0", "echo $GREETING", "hello"), 30); ex.check("is in the pod", ok and uid("h1-0") != pods[0], det, w)
        ex.check("and what it does not name stays", {**node("h1"), "env": None, "icon": None} == {**was, "env": None, "icon": None}, (was, node("h1")))
        ok, det, w = retry(routed, 30); ex.check("with its route replayed", ok, det, w)
        good = node("h1")
        st, r = modify_({"update": {"nodes": [{"name": "h1", "commands": ["sh", "-c", "echo bye; exit 0"]}]}, "delete": {"links": [link("h1", "eth1", "h3", "eth1", 6)]}})
        ex.check("a node that ends as updated goes back", st == 500 and r.get("not_updated") == ["h1"] and "bye" in str(r.get("pod_logs")), r)
        ex.check("to what it was", node("h1") == good, (good, node("h1")))
        ok, det, w = retry(routed, 30); ex.check("route included", ok, det, w)
        ex.check("and the rest of the request is applied", not any("h3-0" in (l["node"], l["peerNode"]) and "h1-0" in (l["node"], l["peerNode"]) for l in api("GET", f"/network/get-network/{ns}")[1]["links"]))

        # A link changed in place: no pod is made again and what was configured on it stays.
        pods = pod_uids(ns)
        st, r = modify_({"update": {"links": [{"node": "h1", "localIntf": "eth2", "mtu": 1400, "delay": "30ms", "name": "slow"}]}})
        ex.check("a link with another MTU, a delay and a name", st == 200 and r.get("updated_links") == ["h1-0:eth2 - h2-0:eth2"] and not r.get("restarted_pods") and pod_uids(ns) == pods, r)
        ok, det, w = retry(end("h1-0", "eth2", "10.9.4.1", 1400, "", True), 30); ex.check("has them", ok, det, w)
        ok, det, w = retry(contains(ns, "h2-0", "cat /sys/class/net/eth2/mtu", "1400"), 30); ex.check("on both ends", ok, det, w)
        ok, det, w = retry(routed, 30); ex.check("and the route through it stays", ok, det, w)

        # The way from the lab to another topology, asked for and then sent.
        wanted = api("GET", f"/network/get-network/{ns}")[1]
        next(n for n in wanted["nodes"] if n["name"] == "h2")["replicas"] = 2
        wanted["nodes"] = [n for n in wanted["nodes"] if n["name"] != "h3"] + [host("h5", env={"GREETING": "new"})]
        slow = next(l for l in wanted["links"] if l.get("name") == "slow"); slow.pop("delay"); slow["name"] = "fast"
        slow.update({end: "h2-0" for end in ("node", "peerNode") if slow[end] == "h2"})
        wanted["links"] = [slow, link("h5", "eth1", "h2-1", "eth1", 5)]
        turn_into(ex, wanted, "another topology")
        ok, det, w = retry(contains(ns, "h5-0", "ping -c 2 -W 2 10.9.5.2", " 0% packet loss"), 60); ex.check("its new link carries traffic", ok, det, w)
        ok, det, w = retry(end("h1-0", "eth2", "10.9.4.1", 1400, "", False), 60); ex.check("the link it changes lost its delay alone", ok, det, w)
        ok, det, w = retry(routed, 30); ex.check("and the route through it stays, again", ok, det, w)
        wanted["nodes"].append(host("h6", mounts=[{"file": "nope.txt", "mountTo": "/etc/nope.txt"}]))
        st, r = api("POST", f"/network/diff-network/{ns}", body=wanted)
        ex.check("a difference with a file that is missing is refused", st == 400 and says(r, "does not exist"), r)

        # What get-network answers is a file to deploy, and it makes the same lab.
        net = api("GET", f"/network/get-network/{ns}")[1]
        st, r = api("DELETE", f"/network/clear-topology/{ns}")
        if st == 200:
            # With nothing deployed the difference is a deploy, checked as one.
            st, d = api("POST", f"/network/diff-network/{ns}", body=net)
            ex.check("the difference from nothing is a deploy", st == 200 and d.get("deploy") is True and d.get("modify") == {} and sorted(p["pod"] for p in d["pods"]) == sorted(f"{n['name']}-{i}" for n in net["nodes"] for i in range(n["replicas"])), d)
            for what, odd, word in (("a name Kubernetes does not take", host("H9"), "lowercase"), ("a file that is missing", host("h9", mounts=[{"file": "nope.txt", "mountTo": "/etc/nope.txt"}]), "does not exist")):
                st, d = api("POST", f"/network/diff-network/{ns}", body={"nodes": [odd]}); ex.check(f"and {what} is refused", st == 400 and says(d, word), d)
            st, r = deploy_(net)
        ex.check("what get-network answers deploys", st == 200, r if st != 200 else "")
        reads_back(ex, net, "and makes the same lab")
    teardown(ex); return ex


# ---------- accounts ----------
def users():
    """Two accounts on one lab: the forced first change, the password policy, a
    quota, sharing by level and a disabled account. Skipped with auth off or a
    token, since accounts are managed with a session."""
    ns = "users-lab"; ex = Example("users", ns)
    st, me = api("GET", "/auth/me")
    if not (st == 200 and me.get("enabled") and me.get("role") in ("owner", "admin")) or client.token:
        ex.note("auth is off or the run uses a token, accounts not exercised"); return ex
    alice, bob = "reg-alice", "reg-bob"
    pw = {alice: "alice-regression", bob: "bob-regression"}
    two_hosts = lambda n: {"nodes": [{"name": "pc", "image": "alpine:3.24.2", "type": "host", "replicas": n}],
                           "links": [{"localIntf": "eth1", "node": "pc-0", "peerNode": "pc-1", "peerIntf": "eth1", "localIp": "10.9.0.1/24", "peerIp": "10.9.0.2/24"}]}
    code = lambda r: r.get("code") if isinstance(r, dict) else None

    # Leftovers of a broken run.
    for left in (ns, ns + "-opt"):
        if left in client.namespaces():
            api("DELETE", f"/network/clear-topology/{left}"); api("DELETE", f"/namespaces/{left}?deletePositions=true&deleteFiles=true")
            retry(lambda: (left not in client.namespaces(), "still terminating"), 120)
    for u in (alice, bob):
        api("DELETE", f"/users/{u}")

    first = {}
    for u, extra in ((alice, {"can_create_namespaces": True, "quota_namespaces": 1, "quota_pods": 3}), (bob, {})):
        st, r = api("POST", "/users", body={"username": u, "role": "user", **extra})
        first[u] = r.get("password") if isinstance(r, dict) else None
        ex.check(f"create {u} with a generated password", st == 201 and bool(first[u]), r)
    st, r = api("POST", "/users", body={"username": "reg-carol", "password": "short"})
    ex.check("an account with a short password is refused", st == 400 and code(r) == "WEAK_PASSWORD", r)

    as_ = {}
    for u in (alice, bob):
        c = C.Client(client.base, first[u], username=u)
        st, r = c.api("GET", "/namespaces/"); ex.check(f"{u} must change the password first", st == 403 and code(r) == "PASSWORD_CHANGE_REQUIRED", r)
        st, r = c.api("PUT", "/auth/password", body={"current_password": first[u], "new_password": "short"}); ex.check(f"{u}: a short new password is refused", st == 400 and code(r) == "WEAK_PASSWORD", r)
        st, r = c.api("PUT", "/auth/password", body={"current_password": first[u], "new_password": pw[u]}); ex.check(f"{u} changes the password", st == 200, r)
        as_[u] = C.Client(client.base, pw[u], username=u)
    a, b = as_[alice], as_[bob]

    st, r = b.api("POST", "/namespaces/", body={"namespace": "users-lab-bob"}); ex.check("bob may not create namespaces", st == 403, r)
    st, r = a.api("POST", "/namespaces/", body={"namespace": ns}); ex.check("alice creates her namespace", st == 200, r)
    st, r = a.api("POST", "/namespaces/", body={"namespace": "users-lab-2"}); ex.check("a second namespace is over her quota", st == 403 and code(r) == "QUOTA_EXCEEDED", r)
    st, r = a.api("GET", "/users"); ex.check("alice does not see the accounts", st == 403, r)

    ex.check("bob does not see alice's namespace", ns not in b.namespaces())
    st, r = b.api("GET", f"/network/get-network/{ns}"); ex.check("nor reads it", st == 403, r)

    st, r = a.api("POST", f"/network/deploy-network/{ns}", body=two_hosts(4)); ex.check("a deploy over the pod quota is refused", st == 403 and code(r) == "QUOTA_EXCEEDED", r)
    st, r = a.api("POST", f"/network/deploy-network/{ns}", body=two_hosts(2)); ex.check("alice deploys within it", st == 200, r if st != 200 else "")
    if st == 200:
        ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 60); ex.check("pc-0 ping pc-1", ok, det, w)
        st, r = a.api("POST", f"/network/modify-network/{ns}", body={"scale": [{"name": "pc", "replicas": 4}]}); ex.check("a scale over the pod quota is refused", st == 403 and code(r) == "QUOTA_EXCEEDED", r)

        # What is applied on the lab, its history, is the lab's too: read by who may look, changed by who may edit.
        route = {"targets": [{"pod": "pc-0", "actions": [{"type": "add_static_route", "dst_cidr": "10.77.0.0/16", "gateway": "10.9.0.2"}]}]}
        st, r = a.api("POST", f"/network/configure/{ns}", body=route); ex.check("alice puts a route on pc-0", st == 200 and r.get("failures") == 0, r if st != 200 else "")
        rows = lambda c: [o for o in (c.api("GET", f"/drivers/history/{ns}/pc-0")[1] or {}).get("operations") or [] if o["action_type"] == "add_static_route"]
        row = (rows(a) or [{}])[0]; ref = {"pod": "pc-0", "id": row.get("id")}
        ex.check("its row says what undoes it", row.get("undo", {}).get("type") == "remove_static_route", row)
        history = {"reads the history": ("GET", f"/drivers/history/{ns}/pc-0", None), "reads the namespace's": ("GET", f"/drivers/history/{ns}", None),
                   "plans the removal of a row": ("POST", f"/network/undo-conf/{ns}", {"rows": [ref]}),
                   "deletes a row by its pod": ("DELETE", f"/drivers/history/namespace/{ns}/pod/pc-0/{ref['id']}", None),
                   "deletes a row by its id": ("DELETE", f"/drivers/history/{ref['id']}", None),
                   "deletes the pod's history": ("DELETE", f"/drivers/history/namespace/{ns}/pod/pc-0", None),
                   "deletes the namespace's": ("DELETE", f"/drivers/history/namespace/{ns}", None)}
        changes = [k for k in history if k.startswith(("plans", "deletes"))]
        def refused(c, which):
            got = {k: c.api(*history[k][:2], body=history[k][2]) for k in which}
            return all(st == 403 for st, _ in got.values()), {k: (st, r) for k, (st, r) in got.items() if st != 403}
        ok, det = refused(b, history); ex.check("bob, who is not in the lab, reads and changes nothing of its history", ok, det)
        ex.check("and the row is still there", len(rows(a)) == 1, rows(a))

        share = lambda level: a.api("PUT", f"/namespaces/access/{ns}", body={"owner": alice, "guests": {bob: level}})
        level_of = lambda: next((n.get("level") for n in (b.api("GET", "/namespaces/")[1].get("namespaces") or []) if n["name"] == ns), None)
        conf = {"targets": [{"pod": "pc-0", "actions": [{"type": "custom", "command": "true"}]}]}
        # A file marked sensitive: its content is not for an account that may only look.
        body, ct = C.multipart({"path": "keys/app.env"}, "app.env", b"TOKEN=regression\n")
        a.api("POST", f"/files/{ns}/", raw=body, ctype=ct); a.api("PUT", f"/file-meta/{ns}/keys/app.env", body={"sensitive": True})
        st, r = share("viewer"); ex.check("alice shares it with bob as a viewer", st == 200, r)
        # The backend caches a namespace's access for a few seconds.
        ok, det, w = retry(lambda: (level_of() == "viewer", level_of()), 30, every=2); ex.check("bob sees it as a viewer", ok, det, w)
        st, r = b.api("GET", f"/files/{ns}/keys/app.env"); ex.check("a viewer does not read a sensitive file", st == 403 and code(r) == "SENSITIVE_FILE", r)
        st, r = b.api("GET", f"/network/get-network/{ns}"); ex.check("a viewer reads the topology", st == 200, r if st != 200 else "")
        st, r = b.api("GET", f"/trace/run/{ns}/pc-0?dest=10.9.0.2"); ex.check("a viewer runs no tool", st == 403, r)
        st, r = b.api("POST", f"/network/configure/{ns}", body=conf); ex.check("a viewer configures nothing", st == 403, r)
        ex.check("a viewer reads the history", len(rows(b)) == 1 and rows(b)[0]["id"] == ref["id"], rows(b))
        ok, det = refused(b, changes); ex.check("and plans or deletes nothing of it", ok and len(rows(a)) == 1, det)
        st, r = share("operator"); ex.check("bob raised to operator", st == 200, r)
        ok, det, w = retry(lambda: (level_of() == "operator", level_of()), 30, every=2); ex.check("bob sees it as an operator", ok, det, w)
        st, r = b.api("GET", f"/files/{ns}/keys/app.env"); ex.check("an operator reads it", st == 200 and "TOKEN=regression" in str(r), st)
        st, r = b.api("GET", f"/trace/run/{ns}/pc-0?dest=10.9.0.2", timeout=180); ex.check("an operator runs a trace", st == 200, r if st != 200 else "")
        st, r = b.api("POST", f"/network/configure/{ns}", body=conf); ex.check("an operator configures nothing", st == 403, r)
        ok, det = refused(b, changes); ex.check("nor plans or deletes anything of the history", ok and len(rows(a)) == 1, det)
        st, r = share("editor"); ex.check("bob raised to editor", st == 200, r)
        ok, det, w = retry(lambda: (level_of() == "editor", level_of()), 30, every=2); ex.check("bob sees it as an editor", ok, det, w)
        st, r = b.api("POST", f"/network/configure/{ns}", body=conf); ex.check("an editor configures", st == 200 and r.get("failures") == 0, r if st != 200 else "")
        st, plan = b.api("POST", f"/network/undo-conf/{ns}", body={"rows": [ref]})
        ex.check("an editor plans the removal of the route", st == 200 and [x["type"] for t in plan["configure"]["targets"] for x in t["actions"]] == ["remove_static_route"] and not plan["restart"], plan)
        st, r = b.api("POST", f"/network/configure/{ns}", body=plan["configure"]) if st == 200 else (st, plan)
        ex.check("and takes it away with what the plan says", st == 200 and r.get("failures") == 0 and not rows(a) and "10.77.0.0/16" not in kexec(ns, "pc-0", "ip route")[1], r if st != 200 else rows(a))
        custom = next((o["id"] for o in (b.api("GET", f"/drivers/history/{ns}/pc-0")[1] or {}).get("operations") or [] if o["action_type"] == "custom"), 0)
        st, r = b.api("DELETE", f"/drivers/history/namespace/{ns}/pod/pc-1/{custom}"); ex.check("a row asked of another pod is not there", st == 404, r)
        st, r = b.api("DELETE", f"/drivers/history/namespace/{ns}/pod/pc-0/{custom}"); ex.check("an editor deletes a row by its pod", st == 200, r)
        # A port on the workers has no login, so it is the admins' unless the platform says otherwise.
        port = {"port": 80}
        st, r = b.api("POST", f"/pods/expose/{ns}/pc-0", body=port); ex.check("an editor opens no port on the workers", st == 403 and code(r) == "EXPOSE_REFUSED", r)
        st, r = a.api("POST", f"/pods/expose/{ns}/pc-0", body=port); ex.check("nor does the namespace's owner", st == 403 and code(r) == "EXPOSE_REFUSED", r)
        st, r = b.api("GET", f"/pods/{ns}"); ex.check("and the pods' listing tells them so", st == 200 and r.get("exposePorts") is False, r if st != 200 else r.get("exposePorts"))
        st, r = a.api("POST", f"/network/modify-network/{ns}", body={"add": {"nodes": [{"name": "srv", "image": "alpine:3.24.2", "type": "host", "expose": [port]}]}})
        ex.check("a node that declares a port is refused to them too, and nothing is made", st == 403 and code(r) == "EXPOSE_REFUSED" and "srv-0" not in C.kubectl(["-n", ns, "get", "pods", "--no-headers"])[1], r)
        st, r = api("POST", f"/pods/expose/{ns}/pc-0", body=port); ex.check("an admin opens one", st == 200 and bool(r.get("nodePort")), r)
        st, r = b.api("GET", f"/pods/{ns}"); seen = next((p.get("exposed") for p in (r.get("pods") or []) if p["name"] == "pc-0"), None) if st == 200 else None
        ex.check("which the editor sees", bool(seen) and seen[0]["port"] == 80, seen)
        st, r = b.api("DELETE", f"/pods/expose/{ns}/pc-0/80"); ex.check("and may close", st == 200, r)

        # Bob edits the lab: what the others send to change it waits, what does not change it goes on.
        lock = lambda c: (c.api("GET", f"/namespaces/operation/{ns}")[1] or {}).get("edit_lock")
        scale = {"scale": [{"name": "pc", "replicas": 2}]}
        ex.check("nobody edits the lab", lock(a) is None, lock(a))
        st, r = b.api("POST", f"/namespaces/edit/{ns}"); first_edit = r.get("id") if isinstance(r, dict) else None
        ex.check("an editor starts an edit", st == 200 and bool(first_edit) and r.get("by") == bob, r)
        ex.check("the owner sees whose it is and may end it", (lock(a) or {}).get("by") == bob and lock(a).get("may_end") is True and "id" not in lock(a), lock(a))
        st, r = a.api("POST", f"/namespaces/edit/{ns}"); ex.check("a second edit is refused with the first's name", st == 409 and code(r) == "BEING_EDITED" and r.get("edited_by") == bob, r)
        waits = {"a modify": ("POST", f"/network/modify-network/{ns}", scale), "a configure": ("POST", f"/network/configure/{ns}", conf),
                 "a row of the history": ("DELETE", f"/drivers/history/namespace/{ns}/pod/pc-0/1", None),
                 "a restart": ("PATCH", f"/pods/restart/{ns}/pc-0", None), "a folder": ("POST", f"/file-ops/{ns}/folder", {"path": "late"}),
                 "a clear": ("DELETE", f"/network/clear-topology/{ns}", None), "the namespace's deletion": ("DELETE", f"/namespaces/{ns}", None)}
        got = {k: a.api(m, p, body=body) for k, (m, p, body) in waits.items()}
        ex.check("what the owner sends to change the lab waits", all(st == 409 and code(r) == "BEING_EDITED" for st, r in got.values()), {k: (st, code(r)) for k, (st, r) in got.items() if st != 409})
        st, r = b.api("POST", f"/network/modify-network/{ns}", body=scale); ex.check("so does what the editor sends outside the edit", st == 409 and code(r) == "BEING_EDITED", r)
        st, net = a.api("GET", f"/network/get-network/{ns}"); st2, r = a.api("POST", f"/network/diff-network/{ns}", body=net)
        ex.check("the lab is read and compared meanwhile", st == 200 and st2 == 200, r if st2 != 200 else "")
        st, r = a.api("POST", f"/network/undo-conf/{ns}", body={"rows": [{"pod": "pc-0", "id": 1}]}); ex.check("and the removal of a row planned, which changes nothing", st == 400 and "no such row" in str(r), r)
        st, r = a.api("GET", f"/trace/run/{ns}/pc-0?dest=10.9.0.2", timeout=180); ex.check("and traced", st == 200, r if st != 200 else "")
        b.edit = first_edit
        st, r = b.api("PUT", f"/namespaces/edit/{ns}"); ex.check("the edit is kept", st == 200 and r.get("expires_in_seconds", 0) > 60, r)
        st, r = b.api("POST", f"/network/configure/{ns}", body=conf); ex.check("the edit's own configure goes through", st == 200 and r.get("failures") == 0, r if st != 200 else "")
        st, r = b.api("POST", f"/network/modify-network/{ns}", body=scale); ex.check("and its own modify", st == 200, r if st != 200 else "")
        st, r = a.api("DELETE", f"/namespaces/edit/{ns}"); ex.check("the owner ends it", st == 200 and r.get("ended") is True and lock(b) is None, r)
        st, r = b.api("PUT", f"/namespaces/edit/{ns}"); ex.check("which the editor's window is told", st == 409 and code(r) == "EDIT_LOST", r)
        st, r = b.api("POST", f"/network/modify-network/{ns}", body=scale); ex.check("and it changes nothing with an edit that is over", st == 409 and code(r) == "EDIT_LOST", r)
        b.edit = None
        st, r = a.api("POST", f"/namespaces/edit/{ns}"); a_edit = r.get("id") if isinstance(r, dict) else None; ex.check("the owner starts one", st == 200 and bool(a_edit), r)
        st, r = b.api("DELETE", f"/namespaces/edit/{ns}"); ex.check("which an editor may not end", st == 403 and (lock(b) or {}).get("may_end") is False, r)
        a.edit = a_edit; st, r = a.api("DELETE", f"/namespaces/edit/{ns}"); a.edit = None
        ex.check("she ends hers", st == 200 and r.get("ended") is True and lock(a) is None, r)
        st, r = b.api("PUT", f"/namespaces/access/{ns}", body={"owner": bob, "guests": {}}); ex.check("an editor does not share or take the namespace", st == 403, r)
        st, r = b.api("DELETE", f"/namespaces/{ns}"); ex.check("nor deletes it", st == 403, r)
        st, r = b.api("GET", f"/state/{ns}"); ex.check("nor opens its state", st == 403, r)
        st, r = a.api("GET", f"/state/{ns}"); ex.check("its owner does", st == 200, r if st != 200 else "")

        # The lab's options: its owner turns configuring through KubeNDT off, and then nobody configures it, an admin neither.
        turn = lambda c, on: c.api("PUT", f"/namespaces/configuration/{ns}", body={"configuration": on})
        configures = lambda c, body: c.api("POST", f"/network/configure/{ns}", body=body)
        is_off = lambda st, r: st == 403 and code(r) == "CONFIGURATION_OFF"
        link = lambda state: {"type": f"link_{state}", "iface": "eth1", "options": {"persist_history": False}}
        on_pc0 = lambda *actions: {"targets": [{"pod": "pc-0", "actions": list(actions)}]}
        st, r = configures(a, route); ex.check("alice puts the route back", st == 200 and r.get("failures") == 0 and len(rows(a)) == 1, r if st != 200 else rows(a))
        st, r = turn(b, False); ex.check("an editor does not turn configuring off", st == 403, r)
        st, r = turn(a, False); ex.check("its owner does", st == 200 and r.get("configuration") is False, r)
        st, r = b.api("GET", f"/namespaces/access/{ns}"); ex.check("which a guest reads", st == 200 and r.get("configuration") is False and r.get("external") is True, r)
        got = {"its owner": configures(a, route), "an editor": configures(b, conf), "an admin": configures(client, route),
               "a plan": a.api("POST", f"/network/undo-conf/{ns}", body={"rows": [{"pod": "pc-0", "id": (rows(a) or [{}])[0].get("id")}]})}
        ex.check("nobody configures it then, an admin neither, nor plans a removal", all(is_off(*v) for v in got.values()), {k: v for k, v in got.items() if not is_off(*v)})
        st, r = configures(a, on_pc0(link("down"), conf["targets"][0]["actions"][0])); ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 30)
        ex.check("a request is refused whole for one action that configures", is_off(st, r) and ok, r if ok else det)
        st, r = configures(b, on_pc0(link("down"))); ok, det, w = retry(lambda: (not ping(ns, "pc-0", "10.9.0.2", 1)()[0], "pc-0 still reaches pc-1"), 30)
        ex.check("an interface is still taken down", st == 200 and r.get("failures") == 0 and ok, r if st != 200 else det)
        st, r = configures(b, on_pc0(link("up"))); ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 60); ex.check("and brought up", st == 200 and ok, r if st != 200 else det, w)
        st, r = configures(b, {"links": [{"node": "pc-0", "localIntf": "eth1", "shaping": {"delay": "20ms"}, "symmetric": True}]})
        q = (client.qdisc(ns, "pc-0", "eth1") or {}).get("tcparams") or {}
        ex.check("and a link shaped", st == 200 and r.get("failures") == 0 and q.get("delay") == "20ms", r if st != 200 else q)
        configures(b, {"links": [{"node": "pc-0", "localIntf": "eth1", "remove": True}]})
        st, r = a.api("PATCH", f"/pods/restart/{ns}/pc-0", timeout=300)
        ok, det, w = retry(lambda: ("10.77.0.0/16" in kexec(ns, "pc-0", "ip route")[1], "no route on pc-0"), 90)
        ex.check("a restart puts back what was applied before", st == 200 and ok and len(rows(a)) == 1, r if st != 200 else det, w)
        st, r = turn(a, True); ex.check("on again", st == 200 and r.get("configuration") is True, r)
        st, r = configures(b, conf); ex.check("an editor configures again", st == 200 and r.get("failures") == 0, r if st != 200 else "")

    # A namespace made with who is in it and its options, which its maker may set.
    opt = ns + "-opt"
    st, r = a.api("POST", "/namespaces/", body={"namespace": opt, "external": False}); ex.check("alice does not say whether a new namespace links outside", st == 403 and code(r) == "FORBIDDEN", r)
    st, r = api("POST", "/namespaces/", body={"namespace": opt, "guests": {bob: "boss"}}); ex.check("a guest with a level that is none is refused", st == 400, r)
    st, r = api("POST", "/namespaces/", body={"namespace": opt, "guests": {"reg-nobody": "viewer"}}); ex.check("and so is one that is no account", st == 400 and "no such user" in str(r), r)
    ex.check("and nothing was made", opt not in client.namespaces(), client.namespaces())
    st, r = api("POST", "/namespaces/", body={"namespace": opt, "guests": {alice: "editor", bob: "viewer"}, "configuration": False, "external": False})
    ex.check("an admin makes one with its guests and both options off", st == 200, r)
    st, r = a.api("GET", f"/namespaces/access/{opt}")
    ex.check("which it says from the start", st == 200 and r.get("guests") == {alice: "editor", bob: "viewer"} and r.get("configuration") is False and r.get("external") is False and isinstance(r.get("registries"), list), r)
    st, r = a.api("PUT", f"/namespaces/configuration/{opt}", body={"configuration": True}); ex.check("a guest there turns nothing on", st == 403, r)
    st, r = api("DELETE", f"/namespaces/{opt}?deletePositions=true&deleteFiles=true"); ex.check("and it is deleted", st == 200, r if st != 200 else "")

    st, r = a.api("POST", "/auth/tokens", body={"name": "regression"}); tok = r.get("token") if isinstance(r, dict) else None
    ex.check("alice mints a token", st in (200, 201) and bool(tok), r)
    if tok:
        t = C.Client(client.base, token=tok)
        st, r = t.api("GET", "/auth/me"); ex.check("the token acts as alice", st == 200 and r.get("identity") == alice and r.get("role") == "user", r)
        st, r = t.api("GET", "/users"); ex.check("and no higher", st in (401, 403), r)

    st, r = api("PUT", f"/users/{bob}", body={"disabled": True}); ex.check("the admin disables bob", st == 200, r)
    st, r = b.api("GET", "/namespaces/"); ex.check("bob's session ends", st == 401, r)

    # The login limit is per client address, the one a trusted proxy forwards. From this
    # machine the header is believed, from elsewhere the tries would count on the run itself.
    owner_pw = os.environ.get("KUBENDT_PASSWORD")
    if owner_pw and re.match(r"https?://(localhost|127\.0\.0\.1)[:/]", client.base + "/"):
        def sign_in(user, password, addr):
            req = urllib.request.Request(client.base + "/auth/login", data=json.dumps({"username": user, "password": password}).encode(), method="POST")
            req.add_header("Content-Type", "application/json"); req.add_header("X-Forwarded-For", addr)
            try:
                with urllib.request.urlopen(req, timeout=30) as resp:
                    return resp.status
            except urllib.error.HTTPError as e:
                return e.code
        codes = [sign_in("reg-nobody", "wrong", "203.0.113.5") for _ in range(9)]
        ex.check("the ninth wrong password from one client is told to wait", codes == [401] * 8 + [429], codes)
        st = sign_in("", owner_pw, "198.51.100.7"); ex.check("another client signs in meanwhile", st == 200, st)
    else:
        ex.note("the backend is not on this machine, the login limit per client not exercised")

    if ex.name in os.environ.get("KEEP", "").split(","):
        ex.note(f"namespace {ns} and the accounts left on request"); ex.timing("total_s", round(time.time() - ex.t0, 1)); return ex
    st, r = a.api("DELETE", f"/network/clear-topology/{ns}"); ex.check("alice clears her topology", st == 200, r if st != 200 else "")
    st, r = a.api("DELETE", f"/namespaces/{ns}?deletePositions=true&deleteFiles=true"); ex.check("and deletes her namespace", st == 200, r if st != 200 else "")
    for u in (alice, bob):
        st, r = api("DELETE", f"/users/{u}"); ex.check(f"delete {u}", st == 200, r)
    st, r = t.api("GET", "/auth/me") if tok else (401, ""); ex.check("the token went with its account", st == 401 or (isinstance(r, dict) and not r.get("authenticated")), r)
    ex.timing("total_s", round(time.time() - ex.t0, 1)); return ex


# ---------- private registries ----------
STORE = "registries-store"
STORE_AT = "localhost:15500"
STORE_ACCOUNTS = {"puller": ("pull-regression", "$2b$10$D3qTmzB0io8VbwqgrQAEMujVC38ZWC635bH8t07ChxFMIHdc.Jpj."),
                  "puller2": ("pull-regression-2", "$2b$10$vmgoHi.UgP0qr9clJW5Za.UEqMQ8ZheD.u7ZlK9TIFH1vwJKMowJC")}


def store_up(ex):
    """A registry with a password on one worker, on its loopback, with a few images
    under two paths. Returns the worker, or None."""
    C.kubectl(["delete", "ns", STORE, "--ignore-not-found", "--wait=true"], 180)
    C.kubectl(["create", "ns", STORE])
    C.kubectl(["-n", STORE, "create", "secret", "generic", "accounts", "--from-literal=htpasswd=" + "\n".join(f"{u}:{h}" for u, (_, h) in STORE_ACCOUNTS.items())])
    env = {"REGISTRY_HTTP_ADDR": "127.0.0.1:15500", "REGISTRY_AUTH": "htpasswd", "REGISTRY_AUTH_HTPASSWD_REALM": "store", "REGISTRY_AUTH_HTPASSWD_PATH": "/auth/htpasswd"}
    pod = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "store", "namespace": STORE}, "spec": {
        "hostNetwork": True, "terminationGracePeriodSeconds": 1,
        "volumes": [{"name": "accounts", "secret": {"secretName": "accounts"}}, {"name": "data", "emptyDir": {}}],
        "containers": [{"name": "registry", "image": "registry:2", "env": [{"name": k, "value": v} for k, v in env.items()],
                        "volumeMounts": [{"name": "accounts", "mountPath": "/auth"}, {"name": "data", "mountPath": "/var/lib/registry"}]},
                       {"name": "crane", "image": "gcr.io/go-containerregistry/crane:debug", "command": ["sleep", "3600"]}]}}
    C.kubectl(["apply", "-f", "-"], input_text=json.dumps(pod))
    rc, _, err = C.kubectl(["-n", STORE, "wait", "--for=condition=Ready", "pod/store", "--timeout=120s"], 150)
    push = " && ".join([f"crane auth login {STORE_AT} -u puller -p {STORE_ACCOUNTS['puller'][0]}"] +
                       [f"crane copy --platform linux/amd64 alpine:3.24.2 {STORE_AT}/{image}" for image in ("net/alpine:1", "net/alpine:2", "net/probe:1", "closed/alpine:1")])
    if rc == 0:
        rc, _, err = C.kubectl(["-n", STORE, "exec", "store", "-c", "crane", "--", "sh", "-c", push], 180)
    if not ex.check("a registry with a password is up on a worker", rc == 0, err[-300:]):
        return None
    return C.kubectl_json(["-n", STORE, "get", "pod", "store"])["spec"]["nodeName"]


def registries():
    """Two registries on one host, each a path of it: who may use them, a lab that pulls
    from one, its access taken away, another credential and the registry deleted. The
    workers are given nothing."""
    ns = "registries-lab"; ex = Example("registries", ns)
    st, me = api("GET", "/auth/me")
    if not (st == 200 and me.get("enabled") and me.get("role") in ("owner", "admin")) or client.token:
        ex.note("auth is off or the run uses a token, registries not exercised"); return ex
    alice, names = "reg-rita", ("reg-net", "reg-closed")
    code = lambda r: r.get("code") if isinstance(r, dict) else None
    net, closed = f"{STORE_AT}/net", f"{STORE_AT}/closed"

    def held():
        rc, out, _ = C.kubectl(["-n", ns, "get", "secrets", "-l", "kubendt/kind=pull-secret", "-o", "name"], 30)
        return sorted(l.split("/", 1)[1] for l in out.split())

    def clean():
        if ns in client.namespaces():
            api("DELETE", f"/network/clear-topology/{ns}"); api("DELETE", f"/namespaces/{ns}?deletePositions=true&deleteFiles=true")
            retry(lambda: (ns not in client.namespaces(), "still terminating"), 120)
        for n in names:
            api("DELETE", f"/registries/{n}")
        api("DELETE", f"/users/{alice}")

    clean()
    worker = store_up(ex)
    forward = None
    # The backend asks the registry too. On this machine it does it through a port-forward.
    local = bool(re.match(r"https?://(localhost|127\.0\.0\.1)[:/]", client.base + "/"))
    if worker and local:
        forward = subprocess.Popen(["kubectl"] + (["--context", C.CONTEXT] if C.CONTEXT else []) + ["-n", STORE, "port-forward", "pod/store", "15500:15500"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        time.sleep(3)
    try:
        if worker:
            registries_on(ex, ns, worker, local, alice, names, net, closed, code, held)
    finally:
        failure_evidence(ex)
        if ex.name not in os.environ.get("KEEP", "").split(","):
            clean()
            if forward: forward.terminate()
            C.kubectl(["delete", "ns", STORE, "--wait=false"])
    ex.timing("total_s", round(time.time() - ex.t0, 1)); return ex


def registries_on(ex, ns, worker, local, alice, names, net, closed, code, held):
    st, r = api("POST", "/users", body={"username": alice, "role": "user", "can_create_namespaces": True})
    c = C.Client(client.base, r.get("password"), username=alice)
    c.api("PUT", "/auth/password", body={"current_password": r.get("password"), "new_password": "alice-regression"})
    a = C.Client(client.base, "alice-regression", username=alice)
    st, r = a.api("POST", "/namespaces/", body={"namespace": ns}); ex.check("alice creates her namespace", st == 200, r)

    of = lambda name, at, **more: {"name": name, "address": at, "username": "puller", "password": STORE_ACCOUNTS["puller"][0], **more}
    if local:
        st, r = api("POST", "/registries", body=of(names[0], net, password="wrong")); ex.check("a credential the registry refuses is not saved", st == 400 and code(r) == "REGISTRY_CREDENTIALS", r)
    st, r = api("POST", "/registries", body=of(names[0], net, images=["probe", "gone"]))
    said = lambda r: {i["image"].removeprefix(net + "/"): i["state"] for i in r.get("images") or []}
    ex.check("a registry is added and its images read, the drivers' found on their own", st == 201 and (not local or said(r.get("check") or {}) == {"alpine:1": "found", "alpine:2": "found", "probe:1": "found", "gone": "missing"}), r)
    st, r = api("GET", f"/registries/{names[0]}/images"); ex.check("the answer is kept", st == 200 and (not local or r["state"] == "ok" and len(r["images"]) == 4), r)
    st, r = api("POST", "/registries", body=of(names[1], closed)); ex.check("another on the same host", st == 201, r)
    st, r = api("POST", "/registries", body=of("reg-again", net)); ex.check("an address twice is refused", st == 409, r)
    st, r = api("GET", "/registries"); ex.check("the listing has no password", st == 200 and STORE_ACCOUNTS["puller"][0] not in json.dumps(r) and "password" not in json.dumps(r), st)
    st, r = a.api("GET", "/registries"); ex.check("alice does not see the registries", st == 403, r)
    images = lambda: [i["image"] for i in (a.api("GET", f"/network/images/{ns}")[1].get("images") or [])]
    ex.check("nor has any image of them", images() == [], images())

    host = lambda name, image, **more: {"name": name, "image": image, "type": "host", "nodeName": worker, **more}
    lab = {"nodes": [host("pc", f"{net}/alpine:1", replicas=2), host("srv", "alpine:3.24.2")],
           "links": [{"localIntf": "eth1", "node": "pc-0", "peerNode": "pc-1", "peerIntf": "eth1", "localIp": "10.9.0.1/24", "peerIp": "10.9.0.2/24"}]}
    deploy_it = lambda body: a.api("POST", f"/network/deploy-network/{ns}", body=body)
    modify_it = lambda body: a.api("POST", f"/network/modify-network/{ns}", body=body)
    st, r = deploy_it(lab); ex.check("a deploy with an image she may not use is refused, and nothing is made", st == 403 and code(r) == "REGISTRY_REFUSED" and not C.kubectl(["-n", ns, "get", "pods", "--no-headers"])[1].strip(), r)

    st, r = api("PUT", f"/registries/{names[0]}", body={"namespaces": [ns]}); ex.check("the admin gives her namespace one of them", st == 200 and r["registry"]["namespaces"] == [ns], r)
    if local:
        ex.check("she is offered its images alone", images() == [f"{net}/alpine:2", f"{net}/alpine:1", f"{net}/probe:1"], images())
    broken = {**lab, "nodes": [host("pc", f"{net}/alpine:404", replicas=2)]}
    st, r = deploy_it(broken); ex.check("an image that is not there is rolled back, its credential too", st >= 400 and "alpine:404" in json.dumps(r) and held() == [], (st, held(), str(r)[:200]))
    st, r = deploy_it(lab); ex.check("the lab deploys, its workers without a credential", st == 200, r if st != 200 else "")
    if st != 200:
        return
    ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 60); ex.check("pc-0 ping pc-1", ok, det, w)
    ex.check("the lab holds that registry's credential alone", held() == [f"kubendt-registry-{names[0]}"], held())
    st, r = api("GET", "/registries"); ex.check("the listing says the lab uses it", next(x for x in r["registries"] if x["name"] == names[0])["used_by"] == [ns], r)
    st, topo = a.api("GET", f"/network/get-network/{ns}"); ex.check("its topology names no Secret", st == 200 and "kubendt-registry" not in json.dumps(topo), st)
    st, r = modify_it({"add": {"nodes": [host("x", f"{closed}/alpine:1")]}}); ex.check("a node of the other registry is refused", st == 403 and code(r) == "REGISTRY_REFUSED", r)
    st, r = modify_it({"update": {"nodes": [{"name": "srv", "image": f"{closed}/alpine:1"}]}}); ex.check("so is a node moved to it", st == 403 and code(r) == "REGISTRY_REFUSED", r)

    st, r = api("PUT", f"/registries/{names[0]}", body={"namespaces": []}); ex.check("the admin takes it back", st == 200 and r["registry"]["used_by"] == [ns], r)
    st, r = a.api("PATCH", f"/pods/restart/{ns}/pc-0"); ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 90)
    ex.check("what runs goes on, through a restart", st == 200 and ok, det if st == 200 else r, w)
    st, r = modify_it({"update": {"nodes": [{"name": "pc", "env": {"A": "1"}}]}}); ok, det, w = retry(ping(ns, "pc-0", "10.9.0.2"), 90)
    ex.check("and through a change of the node", st == 200 and ok, det if st == 200 else r, w)
    st, r = modify_it({"add": {"nodes": [host("y", f"{net}/alpine:1")]}}); ex.check("a new node is refused", st == 403 and code(r) == "REGISTRY_REFUSED", r)

    st, r = api("PUT", f"/registries/{names[0]}", body={"username": "puller2"}); ex.check("another username without its password is refused", st == 400, r)
    st, r = api("PUT", f"/registries/{names[0]}", body={"username": "puller2", "password": STORE_ACCOUNTS["puller2"][0], "users": [alice]}); ex.check("a new credential, and alice may use it", st == 200, r)
    rc, out, _ = C.kubectl(["-n", ns, "get", "secret", f"kubendt-registry-{names[0]}", "-o", "go-template={{index .data \".dockerconfigjson\" | base64decode}}"])
    ex.check("it reaches the lab", '"username":"puller2"' in out, rc)
    st, r = modify_it({"update": {"nodes": [{"name": "srv", "image": f"{net}/alpine:1"}]}, "scale": [{"name": "pc", "replicas": 3}]}); ex.check("a node moves to it and another scales", st == 200, r if st != 200 else "")
    st, r = modify_it({"update": {"nodes": [{"name": "srv", "image": "alpine:3.24.2"}]}, "delete": {"nodes": ["pc"]}}); ex.check("with no node on it the credential leaves the lab", st == 200 and held() == [], (st, held()))
    st, r = modify_it({"add": {"nodes": [host("z", f"{net}/alpine:1")]}}); ex.check("and comes back with one", st == 200 and held() == [f"kubendt-registry-{names[0]}"], (st, held()))

    st, r = api("DELETE", f"/registries/{names[0]}"); ex.check("the registry is deleted, and the lab is named", st == 200 and r.get("used_by") == [ns], r)
    st, r = a.api("PATCH", f"/pods/restart/{ns}/z-0"); ex.check("the lab goes on without it", st == 200, r if st != 200 else "")
    st, r = api("POST", "/registries", body=of(names[0], f"{STORE_AT}/other")); ex.check("its name is not another's while the lab holds it", st == 409 and ns in json.dumps(r), r)
    st, r = a.api("DELETE", f"/network/clear-topology/{ns}"); ex.check("a clear takes the credential away", st == 200 and held() == [], (st, held()))


ALL = {"1": ex1, "2": ex2, "3": ex3, "4": ex4, "5": ex5, "6": ex6, "7": ex7, "8": ex8, "9": ex9, "10": ex10, "11": ex11, "12": ex12, "13": ex13, "14": ex14, "checks": checks, "users": users, "registries": registries}


def main():
    global client
    ap = C.base_parser(__doc__)
    ap.add_argument("examples", nargs="*", help="example numbers to run (default all)")
    args = ap.parse_args()
    client = C.client_from(args)
    rec = C.Recorder("regression", client, args.out, args)
    results = []
    for k in args.examples or list(ALL):
        log(f"===== example {k} =====")
        try:
            results.append(ALL[k]())
        except Exception as e:  # noqa: BLE001 - one broken example must not stop the others
            log(f"  !! exception in example {k}: {e}")
    for r in results:
        for c in r.checks:
            rec.add(example=r.name, **c)
        rec.save(f"{r.name}.json", {"checks": r.checks, "timings": r.timings, "notes": r.notes, **({"evidence": r.evidence} if r.evidence else {})})
    rec.finish({r.name: {"ok": sum(c["ok"] for c in r.checks), "checks": len(r.checks), "total_s": r.timings.get("total_s")} for r in results})
    print("\n===== SUMMARY =====")
    failed = 0
    for r in results:
        n_ok = sum(c["ok"] for c in r.checks)
        failed += len(r.checks) - n_ok
        print(f"{r.name}: {n_ok}/{len(r.checks)} checks ok, {r.timings.get('total_s')} s")
        for c in r.checks:
            if not c["ok"]:
                print(f"   FAIL {c['check']}: {c['detail'][:160]}")
        for n in r.notes:
            print(f"   note: {n}")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
