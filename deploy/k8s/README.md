# KubeNDT in the cluster

> Last reviewed: 4 Dec 2026

`kubectl apply -k deploy/k8s` installs KubeNDT inside the cluster it manages: the `kubendt-system` namespace, the ServiceAccount with the ClusterRole the backend needs (`rbac.yaml`, verb by verb), the backend and the UI. The admin password goes in a Secret named `kubendt-backend-env` made beforehand, `optional/ingress.yaml` is an Ingress to adapt, `optional/nodeport.yaml` puts the UI on port 30080 of every node, and `kustomization.yaml` pins the image tag of a release. The NodePort is the UI's own Service under another type, so apply that file again after every `kubectl apply -k`, an upgrade included. The backend reaches the cluster with its ServiceAccount and serves that cluster only. To run it outside the cluster on a kubeconfig, use `deploy/compose`. The steps and how the two installs differ are in [doc/DEPLOYMENT.md](../../doc/DEPLOYMENT.md).
