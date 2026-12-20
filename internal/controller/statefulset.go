/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// desiredStatefulSet returns the StatefulSet that runs the MoneDB instances of
// a cluster. Like desiredConfigMap and desiredService, it only describes the
// object: no call to the API server, the same cluster always gives the same
// StatefulSet.
//
// The StatefulSet:
//   - is named like the cluster, in its namespace, with the same three labels as
//     the ConfigMap and the Service (app.kubernetes.io/name, instance and
//     managed-by);
//   - has spec.instances replicas;
//   - has serviceName "<cluster name>-headless". The StatefulSet does not create
//     or look for that Service: it only names the Service that will give each
//     pod a DNS name (demo-0.demo-headless.<namespace>.svc). The Service does
//     not exist yet (it comes with the replication) and Kubernetes does not
//     check it: the pods run, only that DNS name resolves to nothing. The field
//     cannot be changed once the StatefulSet exists, so the final name is chosen
//     now;
//   - selects its pods with app.kubernetes.io/name=monedb and
//     app.kubernetes.io/instance=<cluster name>, and nothing else. The pods carry
//     the three labels, which makes them the pods that desiredService selects.
//
// The pod has one container, "monedb":
//   - the image of spec.image, and the resources of spec.resources;
//   - two ports: "monedb" (5433, the database) and "probes" (8080, the HTTP
//     probes);
//   - its environment comes from the ConfigMap of the cluster (envFrom);
//   - a liveness probe on GET /healthz and a readiness probe on GET /readyz, both
//     on the port named "probes";
//   - the volume "data" mounted on /var/lib/monedb.
//
// The pod runs as the user of the image (65532), not as root, and its volumes
// belong to the group 65532 (fsGroup), so that the user can write on the
// volume.
//
// The volume is created by one volume claim template named "data": ReadWriteOnce,
// the size of spec.storage.size and the storage class of spec.storage.storageClassName
// (the default class of the cluster when it is nil).
//
// The owner reference is added in reconcileStatefulSet, not here.
func desiredStatefulSet(cluster *dbv1alpha1.Cluster) *appsv1.StatefulSet {
	sts := &appsv1.StatefulSet{}
	sts.Name = cluster.Name
	sts.Namespace = cluster.Namespace
	sts.Labels = map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   cluster.Name,
		"app.kubernetes.io/managed-by": "monedb-controller",
	}

	// A copy: the address of cluster.Spec.Instances would point into the cluster.
	replicas := cluster.Spec.Instances
	sts.Spec.Replicas = &replicas

	sts.Spec.Selector = &metav1.LabelSelector{
		MatchLabels: map[string]string{
			"app.kubernetes.io/name":     "monedb",
			"app.kubernetes.io/instance": cluster.Name,
		},
	}
	sts.Spec.ServiceName = cluster.Name + "-headless"
	// The pods carry the three labels: the selector above must match them.
	// Its own map, shared with neither the StatefulSet nor the selector.
	sts.Spec.Template.Labels = map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   cluster.Name,
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	sts.Spec.Template.Spec.Containers = []corev1.Container{
		{
			Name:      "monedb",
			Image:     cluster.Spec.Image,
			Resources: *cluster.Spec.Resources.DeepCopy(),
			Ports: []corev1.ContainerPort{
				{
					Name:          "monedb",
					ContainerPort: 5433,
					Protocol:      corev1.ProtocolTCP,
				},
				{
					Name:          "probes",
					ContainerPort: 8080,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			LivenessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: "/healthz",
						Port: intstr.FromString("probes"),
					},
				},
			},
			ReadinessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: "/readyz",
						Port: intstr.FromString("probes"),
					},
				},
			},
			EnvFrom: []corev1.EnvFromSource{
				{
					ConfigMapRef: &corev1.ConfigMapEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: cluster.Name + "-config",
						},
					},
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      "data",
					MountPath: "/var/lib/monedb",
				},
			},
		},
	}
	runAsNonRoot := true
	sts.Spec.Template.Spec.SecurityContext = &corev1.PodSecurityContext{
		RunAsNonRoot: &runAsNonRoot,
		RunAsUser:    ptrInt64(65532),
		RunAsGroup:   ptrInt64(65532),
		FSGroup:      ptrInt64(65532),
	}
	sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name: "data",
			},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{
					corev1.ReadWriteOnce,
				},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceStorage: cluster.Spec.Storage.Size,
					},
				},
				StorageClassName: cluster.Spec.Storage.StorageClassName,
			},
		},
	}
	return sts
}

func ptrInt64(value int64) *int64 {
	return &value
}

// reconcileStatefulSet makes the StatefulSet of the cluster exist and match
// desiredStatefulSet: it creates it when it is missing, corrects it when it
// differs, and writes nothing when nothing differs.
//
// The StatefulSet is owned by the cluster (controller owner reference), and a
// StatefulSet already controlled by another owner is an error.
//
// On an existing StatefulSet, only the replicas and the pod template are set to
// the desired ones, plus the desired labels (the labels and annotations of
// someone else are kept). The selector, the serviceName and the volume claim
// templates are never changed: Kubernetes refuses to change them, so a new
// storage size does not reach a StatefulSet that already exists.
//
// How to know that the pod template differs? Comparing the desired template with
// the live one does not work: the API server fills in dozens of defaults
// (terminationGracePeriodSeconds, dnsPolicy, imagePullPolicy, the timeouts of
// the probes...), so the two are never equal and the StatefulSet would be
// written at every reconcile. Compare with what the controller computed the last
// time instead: for example keep a hash of the desired replicas and template in
// an annotation of the StatefulSet.
func (r *ClusterReconciler) reconcileStatefulSet(ctx context.Context, cluster *dbv1alpha1.Cluster) error {
	sts := &appsv1.StatefulSet{}
	desired := desiredStatefulSet(cluster)
	// The hash of what we want now, kept in an annotation: next time it is
	// compared with the one we wrote, never with the live template (the API
	// server fills it with defaults).
	hash, err := specHash(desired)
	if err != nil {
		return err
	}
	desired.Annotations = map[string]string{specHashAnnotation: hash}
	if err := r.Get(ctx, client.ObjectKey{Namespace: cluster.Namespace, Name: cluster.Name}, sts); err != nil {
		if apierrors.IsNotFound(err) {
			if err := controllerutil.SetControllerReference(cluster, desired, r.Scheme); err != nil {
				return err
			}
			return r.Create(ctx, desired)
		}
		return err
	}
	if sts.Annotations[specHashAnnotation] != hash ||
		!containsAll(sts.Labels, desired.Labels) ||
		!metav1.IsControlledBy(sts, cluster) {
		// Only what the controller owns: the selector, serviceName and volume
		// claim templates are immutable and are never sent.
		sts.Spec.Replicas = desired.Spec.Replicas
		sts.Spec.Template = desired.Spec.Template
		if sts.Labels == nil {
			sts.Labels = map[string]string{}
		}
		maps.Copy(sts.Labels, desired.Labels)
		if sts.Annotations == nil {
			sts.Annotations = map[string]string{}
		}
		sts.Annotations[specHashAnnotation] = hash
		if err := controllerutil.SetControllerReference(cluster, sts, r.Scheme); err != nil {
			return err
		}

		if err := r.Update(ctx, sts); err != nil {
			return err
		}
	}
	return nil
}

// specHashAnnotation holds the hash of the replicas and the pod template that
// the controller wrote last.
const specHashAnnotation = "db.monedb.io/spec-hash"

// specHash returns a hash of what the controller owns in a StatefulSet: its
// replicas and its pod template.
func specHash(sts *appsv1.StatefulSet) (string, error) {
	rData, err := json.Marshal(sts.Spec.Replicas)
	if err != nil {
		return "", err
	}
	tData, err := json.Marshal(sts.Spec.Template)
	if err != nil {
		return "", err
	}
	b := append(rData, tData...)
	hash := sha256.Sum256(b)
	return base64.StdEncoding.EncodeToString(hash[:]), nil
}
