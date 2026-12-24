# MoneDB-Controller

A Kubernetes operator for [MoneDB](https://github.com/marwanettahery/MoneDB), a relational
database written in Go. You describe a database as a `Cluster` resource, and the controller
creates what it needs and keeps it that way.

Built with [Kubebuilder](https://book.kubebuilder.io). **Work in progress**: it runs a single
instance for now.

## What it does

For each `Cluster`, the controller reconciles three objects, all owned by the `Cluster` so that
Kubernetes removes them with it:

| Object | Role |
|---|---|
| `ConfigMap` `<name>-config` | the environment of the MoneDB instances (`MONEDB_CLUSTER_NAME`, `MONEDB_DATA_DIR`) |
| `Service` `<name>` | a `ClusterIP` service on port `5433`, where MoneDB listens |
| `StatefulSet` `<name>` | the instances, with a volume claim for their data, `/healthz` and `/readyz` probes, and a non-root security context |

The controller watches these objects too: if one is changed or deleted by hand, it is put back.

## The `Cluster` resource

```yaml
apiVersion: db.monedb.io/v1alpha1
kind: Cluster
metadata:
  name: cluster-sample
spec:
  image: <your-registry>/monedb:<tag>
  storage:
    size: 1Gi
```

| Field | Meaning |
|---|---|
| `spec.image` | container image of the MoneDB instances (required) |
| `spec.storage.size` | size of the volume of each instance (required) |
| `spec.storage.storageClassName` | storage class of the volume (the cluster default when empty) |
| `spec.instances` | number of instances; `1` is the only value allowed for now |
| `spec.resources` | CPU and memory requests and limits of each instance |

The status (`phase`, `readyInstances` and `conditions`) is defined and is being wired in.

## Getting started

You need Go 1.26+, Docker, `kubectl` and a Kubernetes cluster ([k3d](https://k3d.io) works well
for trying it out).

```sh
make install                      # install the CRD in the cluster
make run                          # run the controller on your machine, against that cluster
kubectl apply -k config/samples/  # create a Cluster
kubectl get statefulset,service,configmap
```

To run the controller inside the cluster instead:

```sh
make docker-build docker-push IMG=<your-registry>/monedb-controller:<tag>
make deploy IMG=<your-registry>/monedb-controller:<tag>
```

To remove everything:

```sh
kubectl delete -k config/samples/   # the Cluster, and the objects it owns
make undeploy                       # the controller, if you deployed it
make uninstall                      # the CRD
```

## Development

```sh
make test    # unit tests and envtest (a local API server)
make lint    # golangci-lint
make help    # every target
```

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
