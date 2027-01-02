# Cluster Bootstrap Guide for KubeNDT

This document provides a practical and formal procedure to prepare a Kubernetes cluster for KubeNDT in four scenarios:

1. Single-node lab with Minikube
2. Multi-node local cluster with kind (one control-plane, two workers)
3. Two-node production-style cluster with kubeadm
4. Single-node k3s

The same Meshnet installation method is used in all scenarios. Each option below tells you when to install it, always after the cluster is created (see §4.2, §5.3, §6.5 and §7.2). The method is always one command, either of these:

```bash
kubectl apply -k "https://github.com/emigcm98/kubendt/deploy/meshnet?ref=v1.24.0"   # a release of KubeNDT: the Meshnet it pins
kubectl apply -k deploy/meshnet                                                     # the same from a checkout of KubeNDT
```

On k3s the folder is `deploy/meshnet-k3s` in both (§7.2). That installs KubeNDT Meshnet, our fork of `networkop/meshnet-cni` at [emigcm98/meshnet-cni](https://github.com/emigcm98/meshnet-cni) (DOI [10.5281/zenodo.24797879](https://doi.org/10.5281/zenodo.24797879)): its CRD, RBAC and DaemonSet at the release `deploy/meshnet/kustomization.yaml` pins, the one that KubeNDT is made for, so the two always match. KubeNDT 1.x also runs on the stock Meshnet (`networkop/meshnet-cni`, `kubectl apply -k manifests/base` from its repository), with less: a link between running pods is wired by recreating one of them, and a lab is not healed when a pod comes back on another worker. §13 has the upgrade and the move from the stock Meshnet.

## 1. Scope and Assumptions

This guide focuses on cluster preparation. KubeNDT application startup is included at the end.

KubeNDT runs inside the cluster it manages or outside it, with the compose. Outside, the backend reads the kubeconfig mounted from the host and starts on its current context, so the active kubectl context on your machine is the cluster that KubeNDT will manage.

## 2. Common Requirements

- Linux host (or Linux VMs for kubeadm)
- Kubernetes 1.25+ (ephemeral containers, which the toolbox needs; the rest of what the backend uses is older, the table in `doc/DEPLOYMENT.md` says what and since when); 1.30 or newer recommended, since pod execs go over WebSocket there and an older API server falls back to SPDY, about a third slower per exec
- kubectl configured and working
- Docker and Docker Compose, to run KubeNDT outside the cluster
- Git, which kubectl uses to fetch the Meshnet manifests
- Minimum recommended lab resources: 4 vCPU, 8 GB RAM
- Optional, for WireGuard tunnels on OpenWrt routers: the `wireguard` kernel module on every worker, in the kernel since Linux 5.6. It need not be loaded, the kernel loads it when a node makes its first tunnel; `modinfo wireguard` on a worker says whether it is there
- Optional, for GRE and VXLAN tunnels on FRR, Linux and VyOS routers: the `ip_gre` and `vxlan` kernel modules on every worker, loaded by the kernel the same way at a node's first tunnel. A VyOS router is a VM with a kernel of its own and needs nothing of the worker
- Optional, for MPLS on FRR routers: the `mpls_router` and `mpls_iptunnel` kernel modules loaded on every worker before the lab is deployed (`modprobe -a mpls_router mpls_iptunnel`, and a file under `/etc/modules-load.d/` to keep them). The kernel does not load them by itself, FRR looks for MPLS once as it starts, and an action that needs it is refused saying which is missing. A freeRtr, a VyOS or an XRd router forwards labels itself and needs nothing of the worker for it
- Optional, for VRRP on FRR routers and for a link to the host network: the `macvlan` kernel module on every worker (`modprobe macvlan` when the kernel does not load it by itself)
- Optional, for OpenWrt routers: nftables in the workers' kernel, which the router's firewall and NAT are written in
- Optional, for Cisco XRd routers: `fs.inotify.max_user_instances` raised on every worker, in a file under `/etc/sysctl.d/` (`fs.inotify.max_user_instances = 64000`). Each router wants 4000 and a default Ubuntu worker allows a user 128, so a router there may never get Ready. A router takes about 2 GiB of memory and up to three and a half cores while it boots. Cisco's `host-check -p xrd-control-plane` says what else a host is short of, see [the image's README](../deploy/custom_images/xrd/README-xrd.md#what-the-workers-need)
- Optional, for Extreme EXOS switches and VyOS routers, which are VMs: KVM on every worker that runs one (`/dev/kvm`, and `egrep -c 'vmx|svm' /proc/cpuinfo` not 0)
- Recommended on every worker: `net.core.fb_tunnels_only_for_init_net=1`, in a file under `/etc/sysctl.d/`. By the kernel's default a tunnel module loaded on a worker (`ip_gre`, `ipip`, `sit`) gives every pod there devices of its own (`gre0`, `gretap0`, `erspan0`, `tunl0`, `sit0`); with this they stay in the worker's own namespace. KubeNDT works either way and leaves them out of what it lists
- One of the following, depending on the option you pick:
  - [Minikube](https://minikube.sigs.k8s.io/docs/start/) (Option 1)
  - [kind](https://kind.sigs.k8s.io/docs/user/quick-start/#installation) (Option 2)
  - [kubeadm](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/install-kubeadm/) (Option 3)
  - [k3s](https://docs.k3s.io/quick-start) (Option 4)

## 3. Mandatory Validation Checks (All Options)

Run these checks after cluster creation and after Meshnet installation:

```bash
kubectl get nodes -o wide
kubectl get pods -A
kubectl get ds -A | grep -i meshnet
kubectl get crd | grep topologies.networkop.co.uk
kubectl api-resources | grep -i topology
kubectl -n meshnet get cm meshnet-vxlan-mtu -o jsonpath='{.data}'
```

Expected outcome:

- All nodes are Ready
- Meshnet workloads are running, one pod per node
- Topology CRD is registered and discoverable
- The ConfigMap names every node with the MTU its links to other nodes carry without fragmenting (§12)

## 4. Option 1: Single Node with Minikube

Use this option for quick functional validation of KubeNDT.

### 4.1 Create cluster

```bash
minikube start --driver=docker --cpus=4 --memory=8192 --disk-size=30g \
  --extra-config=kubelet.allowed-unsafe-sysctls="net.ipv4.ip_forward,net.ipv6.conf.all.forwarding"
minikube addons enable metrics-server   # optional: CPU and RAM in the UI, off otherwise (§11.2)
kubectl config current-context
kubectl get nodes -o wide
```

Verify current context is minikube before proceeding.

> **Why `--extra-config=kubelet.allowed-unsafe-sysctls`?** KubeNDT router and switch pods set `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` via pod security context `sysctls`, so they forward both families. Without this flag the kubelet will reject those pods with `SysctlForbidden`.

### 4.2 Install Meshnet (required)

With the release URL of the introduction, or from a checkout:

```bash
kubectl apply -k deploy/meshnet
kubectl -n meshnet rollout status ds/meshnet
```

Then validate:

```bash
kubectl get pods -A | grep -i meshnet
kubectl get ds -A | grep -i meshnet
kubectl get crd | grep -i topologies.networkop.co.uk
```

### 4.3 Ready state

When the checks pass, the cluster is ready for KubeNDT, installed in it or run outside it (§9).

For KubeNDT outside the cluster, the compose's backend has to reach the API server, which listens on minikube's own Docker network. Add `--embed-certs --apiserver-ips=<host IP> --listen-address=0.0.0.0` to the `minikube start` of §4.1, then point the kubeconfig at the port Docker publishes on the host. Run it after each `minikube start`, which writes minikube's entry in the kubeconfig again.

```bash
kubectl config set-cluster minikube --server=https://<host IP>:$(docker port minikube 8443 | cut -d: -f2)
```

`--embed-certs` puts the credentials in the kubeconfig the compose mounts, which otherwise names files under `~/.minikube`.

For KubeNDT in the cluster, the docker driver puts the NodePort of `deploy/k8s/optional/nodeport.yaml` at `$(minikube ip):30080`, which only the host reaches. For a browser elsewhere, forward a port over ssh to that address or put a reverse proxy on the host, set up as [DEPLOYMENT.md](DEPLOYMENT.md#deployment-in-the-cluster) says for a proxy outside the cluster.

A minikube meant to stay up does not come back by itself when the host reboots, and starting its container with Docker is not enough. Run `minikube start` again, by hand or from a systemd unit that runs it as your user once Docker is up. KubeNDT then recovers the labs.

> Optional: to see per-pod CPU and RAM in the UI, install metrics-server (see §11).

## 5. Option 2: Multi-node cluster with kind

Use this option for reproducible multi-node local testing. The example below creates one control-plane node and two worker nodes. A multi-worker cluster is recommended over a single node because it lets you validate that KubeNDT topologies work **inter-node**: meshnet stitches links between pods that the scheduler places on different workers, so this layout exercises the cross-node data plane that a single-node cluster cannot.

> You can add more workers by appending additional `- role: worker` blocks with the same `kubeadmConfigPatches`. Two workers is the minimum to observe inter-node behaviour.

### 5.1 Create cluster definition

Create file kind-cluster.yaml:

```yaml
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
name: kubendt
networking:
  # Bind the API server to a routable host IP instead of 127.0.0.1 so the
  # kubeconfig KubeNDT mounts can reach the cluster from its container, and so
  # the API server certificate is valid for that address. kind adds this
  # address to the cert SANs automatically.
  apiServerAddress: "192.168.1.50" # replace with your host IP (see note)
  apiServerPort: 6443
nodes:
  - role: control-plane
    kubeadmConfigPatches:
      - |
        kind: InitConfiguration
        nodeRegistration:
          kubeletExtraArgs:
            allowed-unsafe-sysctls: "net.ipv4.ip_forward,net.ipv6.conf.all.forwarding"
  - role: worker
    kubeadmConfigPatches:
      - |
        kind: JoinConfiguration
        nodeRegistration:
          kubeletExtraArgs:
            allowed-unsafe-sysctls: "net.ipv4.ip_forward,net.ipv6.conf.all.forwarding"
  - role: worker
    kubeadmConfigPatches:
      - |
        kind: JoinConfiguration
        nodeRegistration:
          kubeletExtraArgs:
            allowed-unsafe-sysctls: "net.ipv4.ip_forward,net.ipv6.conf.all.forwarding"
```

> The `kubeletExtraArgs` entries are required for KubeNDT router and switch nodes, which set `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` as pod-level sysctls. Without them the kubelet rejects those pods with `SysctlForbidden`.

> Replace `apiServerAddress` with your host's LAN IP (find it with `hostname -I` or `ip -4 addr`). Using `127.0.0.1` here makes the generated kubeconfig unreachable from the KubeNDT backend container and produces a certificate that is only valid for localhost.

### 5.2 Create cluster

```bash
kind create cluster --config kind-cluster.yaml
kubectl cluster-info --context kind-kubendt
kubectl config use-context kind-kubendt
kubectl get nodes -o wide
```

### 5.3 Install Meshnet (required)

With the release URL of the introduction, or from a checkout:

```bash
kubectl apply -k deploy/meshnet
kubectl -n meshnet rollout status ds/meshnet
```

Then validate:

```bash
kubectl get nodes -o wide
kubectl get pods -A | grep -i meshnet
kubectl get ds -A | grep -i meshnet
kubectl get crd | grep -i topologies.networkop.co.uk
```

### 5.4 Ready state

When all nodes (control-plane and both workers) are Ready and Meshnet is healthy, the cluster is ready for KubeNDT, installed in it or run outside it (§9). The `apiServerAddress` of §5.1 is only needed outside it, for the compose.

> Optional: to see per-pod CPU and RAM in the UI, install metrics-server (see §11).

## 6. Option 3: Two Nodes with kubeadm

Use this option for a production-style setup with one control-plane node and one worker node.

This section assumes Ubuntu/Debian-like systems. Unlike Minikube and kind, kubeadm installs no pod network, so this option adds one (flannel, §6.4) before Meshnet.

### 6.1 Prepare both nodes

Run on both control-plane and worker, on machines with no container runtime installed yet.

```bash
sudo swapoff -a
sudo sed -i -E '/^[^#].*[[:space:]]swap[[:space:]]/ s/^/#/' /etc/fstab

cat <<'EOF' | sudo tee /etc/modules-load.d/k8s.conf
overlay
br_netfilter
EOF
sudo modprobe overlay
sudo modprobe br_netfilter

cat <<'EOF' | sudo tee /etc/sysctl.d/k8s.conf
net.bridge.bridge-nf-call-iptables  = 1
net.bridge.bridge-nf-call-ip6tables = 1
net.ipv4.ip_forward                 = 1
EOF
sudo sysctl --system
```

Install containerd:

```bash
sudo apt-get update
sudo apt-get install -y ca-certificates curl gpg apt-transport-https containerd
sudo mkdir -p /etc/containerd
containerd config default | sudo tee /etc/containerd/config.toml >/dev/null
sudo sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
sudo systemctl restart containerd
sudo systemctl enable containerd
```

Install kubeadm, kubelet, kubectl. Pick the minor you want on pkgs.k8s.io, 1.31 or newer: the `kubeadm.yaml` of §6.1b is `v1beta4`, which an older kubeadm does not read.

```bash
sudo mkdir -p /etc/apt/keyrings
curl -fsSL https://pkgs.k8s.io/core:/stable:/v1.37/deb/Release.key | sudo gpg --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
echo 'deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/v1.37/deb/ /' | sudo tee /etc/apt/sources.list.d/kubernetes.list
sudo apt-get update
sudo apt-get install -y kubelet kubeadm kubectl
sudo apt-mark hold kubelet kubeadm kubectl
```

### 6.1b Allow unsafe sysctls, cluster wide

KubeNDT router and switch pods set `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` through the pod security context. The kubelet must allow both or those pods stay in `SysctlForbidden`.

Put the allowlist in the kubelet configuration that kubeadm manages, not in `/var/lib/kubelet/config.yaml` by hand. kubeadm regenerates that file from the `kubelet-config` ConfigMap on every `kubeadm upgrade node`, so a hand edit is lost with the next minor upgrade.

Pass a configuration file to `kubeadm init` with the cluster's pod subnet and a `KubeletConfiguration` document:

```yaml
# kubeadm.yaml
apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
networking:
  podSubnet: 10.244.0.0/16
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
allowedUnsafeSysctls:
  - net.ipv4.ip_forward
  - net.ipv6.conf.all.forwarding
```

The pod subnet is the one flannel's manifest expects (§6.4). Nodes that join afterwards download this configuration from the cluster, so nothing else is needed on the workers. Section 6.2 uses this file.

Each node takes a /24 of that subnet for its pods, 254 addresses, and its kubelet allows 110 pods. Either can be what stops a large lab on one worker, and a node's panel on KubeNDT's cluster page shows how much of both is taken. For more room, give every node a /22 (1022 addresses, 64 nodes in a /16) and raise the pod limit with it, in the same file:

```yaml
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
networking:
  podSubnet: 10.244.0.0/16
controllerManager:
  extraArgs:
    - name: node-cidr-mask-size
      value: "22"
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
maxPods: 500
allowedUnsafeSysctls:
  - net.ipv4.ip_forward
  - net.ipv6.conf.all.forwarding
```

A node keeps the range it registered with: on a running cluster the new size only reaches a node that is drained, deleted and joined again.

### 6.2 Initialize control-plane

Run only on control-plane, with the file from 6.1b:

```bash
sudo kubeadm init --config kubeadm.yaml
```

Configure kubeconfig for your user on control-plane:

```bash
mkdir -p $HOME/.kube
sudo cp /etc/kubernetes/admin.conf $HOME/.kube/config
sudo chown $(id -u):$(id -g) $HOME/.kube/config
kubectl get nodes -o wide
```

The node shows `NotReady` until the pod network of §6.4 is in. That is expected.

### 6.3 Join worker

On control-plane, print join command:

```bash
kubeadm token create --print-join-command
```

Run that full join command on worker. Then verify from control-plane:

```bash
kubectl get nodes -o wide
```

A worker that joins later, months after `kubeadm init`, is prepared with §6.1 the same way and joins with a token made then (they last a day). It takes the sysctl allowlist from the cluster's `kubelet-config`; check it with `grep -A2 allowedUnsafeSysctls /var/lib/kubelet/config.yaml` on the new node. A cluster whose allowlist was only written in each node's file gives it to no new worker: §8 has the fix, before the join.

### 6.4 Install the pod network (flannel)

Meshnet is a chained CNI: it wires the lab links and leaves `eth0` and the cluster network to a primary plugin. Without one every node stays `NotReady` and the Meshnet pods never schedule. flannel is what the reference clusters run and its manifest uses the subnet set in §6.1b. Any other primary CNI works as long as it goes in before Meshnet.

```bash
kubectl apply -f https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
kubectl -n kube-flannel rollout status ds/kube-flannel-ds
kubectl get nodes -o wide
```

Both nodes must be Ready before going on.

### 6.5 Install Meshnet (required)

From the machine that has admin kubeconfig for this cluster, with the release URL of the introduction or from a checkout:

```bash
kubectl apply -k deploy/meshnet
kubectl -n meshnet rollout status ds/meshnet
```

If your environment also requires NetworkAttachmentDefinition CRD, apply:

```bash
kubectl apply -f deploy/others/network-attachment-definition-crd.yaml
```

Validate:

```bash
kubectl get nodes -o wide
kubectl get pods -A
kubectl get ds -A | grep -i meshnet
kubectl get crd | grep -E 'topologies.networkop.co.uk|network-attachment-definitions.k8s.cni.cncf.io'   # the second only if applied above
```

### 6.6 Ready state

When both nodes are Ready and Meshnet resources are healthy, the cluster is ready for KubeNDT.

> Optional: to see per-pod CPU and RAM in the UI, install metrics-server (see §11).

## 7. Option 4: Single node with k3s

A one-node cluster on the host itself, with k3s's own containerd and flannel.

### 7.1 Create cluster

```bash
curl -sfL https://get.k3s.io | sudo INSTALL_K3S_EXEC="server --disable=traefik --write-kubeconfig-mode=644 \
  --kubelet-arg=allowed-unsafe-sysctls=net.ipv4.ip_forward,net.ipv6.conf.all.forwarding" sh -
mkdir -p ~/.kube && cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
kubectl config set-cluster default --server=https://<host IP>:6443
kubectl get nodes -o wide
```

> `allowed-unsafe-sysctls` is the same allowance as in the other options. `--disable=traefik` keeps ports 80 and 443 of the host free, since k3s's bundled Traefik takes them and the compose serves the UI on 80. The kubeconfig k3s writes names `127.0.0.1`, which a container cannot reach, and the host's address is already in the API server's certificate, so `set-cluster` points it there for the compose.

### 7.2 Install Meshnet (required)

k3s keeps its CNI configuration and plugins under `/var/lib/rancher/k3s`, while Meshnet's DaemonSet mounts `/etc/cni/net.d` and `/opt/cni/bin`, so k3s has a kustomization of its own, `deploy/meshnet-k3s`, the same install with those two paths changed. With the plain `deploy/meshnet` the DaemonSet never becomes ready there, its configuration does not reach k3s's CNI directory and Meshnet is not in the chain.

```bash
kubectl apply -k deploy/meshnet-k3s    # or the release URL of the introduction, ending in deploy/meshnet-k3s?ref=...
kubectl -n meshnet rollout status ds/meshnet
sudo ls /var/lib/rancher/k3s/agent/etc/cni/net.d   # 00-meshnet.conflist, then 10-flannel.conflist
```

Those paths are the ones of k3s installed on the host. k3s in containers (k3d) keeps its plugins elsewhere (`bin_dir` in its containerd's configuration, `/bin` at the time of writing), so there the `cni-bin` path of the kustomization has to be that one.

### 7.3 Ready state

When the node is Ready and `00-meshnet.conflist` is in k3s's CNI directory, the cluster is ready for KubeNDT, installed in it or run outside it (§9). An image built locally, such as the VyOS one, goes into k3s's containerd with `sudo k3s ctr images import <file>.tar`.

## 8. Operational Troubleshooting

```bash
kubectl config current-context
kubectl get nodes -o wide
kubectl get pods -A
kubectl get ds -A | grep -i meshnet
kubectl describe pod -n <namespace> <pod>
kubectl -n meshnet logs ds/meshnet
```

Most common root causes:

- Wrong kubeconfig context selected
- Nodes `NotReady` on a kubeadm cluster, no pod network installed (§6.4)
- `kubeadm init` or `join` stops at the container runtime (`unknown service runtime.v1.RuntimeService`) on a machine that has Docker: the containerd Docker installs comes with its CRI plugin disabled, which kubeadm cannot use. Take a machine without Docker for the node, or put the distribution's containerd of §6.1 in its place
- Meshnet not running on all nodes
- On k3s, Meshnet out of the CNI chain and its DaemonSet never ready, installed from `deploy/meshnet` and not from `deploy/meshnet-k3s` (§7.2)
- Missing CRDs required by networking components
- Insufficient CPU/RAM in local environments
- **`SysctlForbidden` on switch/router pods**, the kubelet does not allow setting unsafe sysctls. See below.

### SysctlForbidden, switch or router pods stuck at 0/1

Symptom:

```
NAME    READY   STATUS            RESTARTS   AGE
ovs-0   0/1     SysctlForbidden   0          0s
sw-0    0/1     SysctlForbidden   0          0s
```

Cause: KubeNDT router and switch pods set `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` as pod-level sysctls and the kubelet is not configured to allow them. An allowlist with only the first one ran every version before 1.6.0 and refuses these pods since, so an older cluster needs the second entry.

Fix for an existing kubeadm cluster: add the allowlist to the cluster's kubelet configuration and let kubeadm write it to every node, so it also survives upgrades.

```bash
kubectl -n kube-system edit configmap kubelet-config
```

Add under the `KubeletConfiguration` document:

```yaml
allowedUnsafeSysctls:
  - net.ipv4.ip_forward
  - net.ipv6.conf.all.forwarding
```

Then on every node, control plane included:

```bash
sudo kubeadm upgrade node phase kubelet-config
sudo systemctl restart kubelet
```

Verify the kubelet restarted cleanly and the key is in place:

```bash
sudo systemctl status kubelet
grep -A2 allowedUnsafeSysctls /var/lib/kubelet/config.yaml
kubectl get nodes -o wide
```

After any `kubeadm upgrade`, run that `grep` again on each node. If the allowlist was only in the file, the upgrade dropped it and the pods come back `SysctlForbidden`.

Then delete the failing pods so they are recreated with the updated policy:

```bash
kubectl delete pod -n <namespace> ovs-0 sw-0
```

For new clusters, see the `allowedUnsafeSysctls` steps in each option above (§4.1, §5.1, §6.1b, §7.1).

## 9. Start KubeNDT after cluster bootstrap

KubeNDT runs inside the cluster or outside it, and [DEPLOYMENT.md](DEPLOYMENT.md#in-the-cluster-or-outside-it) compares the two.

- **In the cluster**, follow [Deployment in the cluster](DEPLOYMENT.md#deployment-in-the-cluster): a Secret with the admin password and `kubectl apply -k`. The UI is then at http://localhost:8080 through `kubectl -n kubendt-system port-forward svc/kubendt-frontend 8080:80`, or on port 30080 of any node with `deploy/k8s/optional/nodeport.yaml`.
- **Outside it**, run `docker compose up -d` from `deploy/compose` and open http://localhost. The backend reads `~/.kube/config` and starts on its current context, so its container has to reach the API server at the address that kubeconfig names: kind with the `apiServerAddress` of §5.1, minikube as in §4.3, k3s as in §7.1.

Verify the backend through the UI's proxy:

```bash
curl http://localhost:8080/api/readyz   # in the cluster, through the port-forward
curl http://localhost/api/readyz        # with the compose
```

The API docs are at `/api/swagger/index.html` once signed in.

## 10. Recommended minimal smoke check

After startup, validate end-to-end control-plane connectivity:

1. Create one namespace from the UI.
2. Import example `deploy/examples/1-test-small/topology-network-test-small.json`.
3. Confirm pods reach Running/Ready.
4. Open one pod shell and run:

```bash
ip a
```

If these steps pass, the cluster bootstrap is considered successful for KubeNDT lab usage.

## 11. Optional: Install metrics-server (pod CPU/RAM monitoring)

KubeNDT can display real-time CPU and RAM usage per pod in the node info panel. This feature requires **metrics-server** to be running in the cluster. If it is not installed, the UI will show `n/a` with a tooltip indicating the missing component.

### 11.1 Standard installation (kubeadm / kind / most clusters)

```bash
kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml
```

Verify it is running:

```bash
kubectl get deployment metrics-server -n kube-system
kubectl top nodes
```

### 11.2 Minikube

Minikube ships metrics-server as an addon. Enable it with:

```bash
minikube addons enable metrics-server
```

Verify:

```bash
minikube addons list | grep metrics-server
kubectl top pods -A
```

### 11.3 Insecure TLS (self-signed certificates)

If metrics-server fails to start due to TLS certificate errors (common in kubeadm clusters with self-signed certs), patch the deployment to skip TLS verification:

```bash
kubectl patch deployment metrics-server -n kube-system \
  --type=json \
  -p='[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]'
```

Check that the pods are ready after patching:

```bash
kubectl rollout status deployment/metrics-server -n kube-system
```

### 11.4 Validation

Once metrics-server is running, wait 60 seconds for the first scrape cycle, then verify:

```bash
kubectl top pod -n <your-kubendt-namespace>
```

The CPU and RAM values should now appear in the KubeNDT pod info panel (Summary tab) and update every 10 seconds automatically while the panel is open.

## 12. Link MTU and jumbo frames

KubeNDT sets the same MTU on every link of a namespace, 1450 by default, and a link can ask for its own. One value for the whole namespace keeps a lab independent of where its pods landed: a link between two workers rides a VXLAN tunnel, which costs 50 bytes of the worker NIC's MTU (70 over an IPv6 underlay), so 1450 is the largest value that crosses a 1500 underlay whole. Mixed values hurt silently: a Linux bridge drops frames larger than its egress port without ICMP, so TCP stalls on full-size segments and OSPF neighbours with different MTUs stay in ExStart.

With KubeNDT Meshnet every pod end is a veth that takes any MTU, and the tunnel between two workers is the node's. A link set above what that tunnel carries still works, the node fragmenting the outer packet, at a cost in throughput and with losses on a network that drops fragments. What each node carries without fragmenting is in a ConfigMap its daemon keeps:

```bash
kubectl -n meshnet get cm meshnet-vxlan-mtu -o jsonpath='{.data}'   # {"worker-1":"1450","worker-2":"1450"}
```

Set `KUBENDT_LINK_MTU` on the backend to the smallest of those values when it is not 1450, in either direction. KubeNDT reads the same ConfigMap: a node's panel on the cluster page shows its value, the page says when the platform MTU is above what a worker carries, and a deploy, a modify or a configure that leaves a link between workers above it answers with a `link_mtu_fragments` warning naming the links.

On the stock Meshnet the pod end of a link across workers is the VXLAN device itself and the kernel refuses to raise it above what the worker carries: a value that does not fit fails the deploy, modify or restart with the link, the worker and the value named, and the default is lowered to what fits with a warning in the response.

Jumbo frames: any underlay of 1550 bytes or more lets VXLAN carry 1500, and a 9000 underlay lets it carry 8950. Every hop has to allow it: the physical NIC and the switch ports between the workers, the bridge or bond the workers hang from when they are VMs (and the virtual NIC of each VM), the worker's NIC inside the OS, and any overlay the cluster CNI runs on top (flannel's `flannel.1` follows the NIC's MTU after a restart of its pods). Check the chain end to end with a DF ping between two workers before changing anything in KubeNDT:

```bash
ping -c 3 -M do -s 8972 <other worker>   # 8972 = 9000 - 28
```

Then set `KUBENDT_LINK_MTU=8950` and redeploy. Most public clouds do not allow jumbo between nodes and some carry less than 1500 to begin with; the ConfigMap says what yours carries.

## 13. Upgrading Kubernetes, upgrading Meshnet, and moving from the stock Meshnet

**Kubernetes, on a kubeadm cluster** (Option 3), one minor at a time, which is all kubeadm takes. First make sure the sysctl allowlist is in the cluster's `kubelet-config` and not only in each node's file (§8): every `kubeadm upgrade` writes that file again from the ConfigMap. Then, for each minor, here 1.37:

```bash
# On every node: point apt at the new minor
sudo sed -i 's|/v1.36/|/v1.37/|' /etc/apt/sources.list.d/kubernetes.list
sudo apt-get update

# On the control plane: kubeadm first, then the plan and the upgrade
sudo apt-mark unhold kubeadm && sudo apt-get install -y kubeadm='1.37.3-*' && sudo apt-mark hold kubeadm
sudo kubeadm upgrade plan
sudo kubeadm upgrade apply v1.37.3
```

Then each node, the control plane first and one worker at a time:

```bash
kubectl drain <node> --ignore-daemonsets --delete-emptydir-data   # from the control plane

# on a worker only:
sudo apt-mark unhold kubeadm && sudo apt-get install -y kubeadm='1.37.3-*' && sudo apt-mark hold kubeadm
sudo kubeadm upgrade node

# on every node:
sudo apt-mark unhold kubelet kubectl && sudo apt-get install -y kubelet='1.37.3-*' kubectl='1.37.3-*' && sudo apt-mark hold kubelet kubectl
sudo systemctl daemon-reload && sudo systemctl restart kubelet
grep -A2 allowedUnsafeSysctls /var/lib/kubelet/config.yaml

kubectl uncordon <node>   # from the control plane
```

Drained nodes lose their lab pods for a while, and KubeNDT recovers them where they come back. flannel is upgraded apart, by applying its release manifest again (§6.4). On minikube, kind and k3s the cluster is made again or upgraded by that tool.

**Meshnet, a newer KubeNDT Meshnet.** Apply the kustomization of the newer KubeNDT again, the same command as the install with its release in `?ref=` or from its checkout (`deploy/meshnet`, or `deploy/meshnet-k3s` on k3s, where the plain one would put the DaemonSet's paths back). The CRD is updated, the daemons roll one node at a time and the labs keep running: the links of running pods stay as they are and each daemon picks them up when it starts. KubeNDT 1.16 pins KubeNDT Meshnet 1.1.0, which link kinds need.

```bash
kubectl apply -k deploy/meshnet
kubectl -n meshnet rollout status ds/meshnet
kubectl -n meshnet get ds meshnet -o jsonpath='{.spec.template.spec.containers[0].image}'
```

The cluster page of KubeNDT shows the Meshnet that runs and its version, and says so when it is one this KubeNDT was not made for.

**From the stock Meshnet.** The same command over the stock install replaces its CNI plugin, CRD and DaemonSet in place, but not with labs deployed: KubeNDT Meshnet makes every link end again its own way, and what a lab had configured on the old interfaces (bridge ports, routes, a VM's NICs) goes with them. So:

1. Export the topology and the network conf of each lab you want to keep (the graph's Export menu, or `GET /network/get-network/<namespace>` and `GET /network/export-conf/<namespace>`) and delete the labs.
2. `kubectl apply -k deploy/meshnet` and wait for the rollout.
3. Check §3, then deploy the labs again and apply their network conf.
