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
	"maps"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// desiredService returns the Service through which the clients of a cluster
// reach its MoneDB instance. Like desiredConfigMap, it only describes the
// object: no call to the API server, the same cluster always gives the same
// Service.
//
// The Service:
//   - is named "<cluster name>-rw" (rw: the clients that read and write) and
//     lives in the namespace of the cluster;
//   - has the same three labels as the ConfigMap of the cluster
//     (app.kubernetes.io/name, instance and managed-by);
//   - is of type ClusterIP;
//   - selects the pods of the cluster with the labels app.kubernetes.io/name=monedb
//     and app.kubernetes.io/instance=<cluster name>, and nothing else: they are
//     the labels that the pods will carry;
//   - exposes one port: named "monedb", 5433 (TCP), targeting the port 5433 of
//     the pod.
//
// The owner reference is added in reconcileService, not here.
func desiredService(cluster *dbv1alpha1.Cluster) *corev1.Service {
	svc := &corev1.Service{}
	svc.Name = cluster.Name + "-rw"
	svc.Labels = map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   cluster.Name,
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	svc.Spec.Selector = map[string]string{
		"app.kubernetes.io/name":     "monedb",
		"app.kubernetes.io/instance": cluster.Name,
	}
	svc.Spec.Type = corev1.ServiceTypeClusterIP
	svc.Spec.Ports = []corev1.ServicePort{
		{
			Name:       "monedb",
			Port:       5433,
			TargetPort: intstr.FromInt32(5433),
			Protocol:   corev1.ProtocolTCP,
		},
	}
	svc.Namespace = cluster.Namespace
	return svc
}

// reconcileService makes the Service of the cluster exist and match
// desiredService: it creates it when it is missing, corrects it when it
// differs, and writes nothing when nothing differs.
//
// The Service is owned by the cluster (controller owner reference), and a
// Service already controlled by another owner is an error.
//
// On an existing Service, only what the controller owns is touched:
//   - the ports and the selector are set to the desired ones;
//   - the desired labels are added or corrected, but the labels and the
//     annotations of someone else are kept;
//   - everything else of the spec is left as it is. In particular the cluster
//     IP (spec.clusterIP, spec.clusterIPs) is allocated by the API server and
//     cannot be changed: replacing the whole spec would be refused.
func (r *ClusterReconciler) reconcileService(ctx context.Context, cluster *dbv1alpha1.Cluster) error {
	desired := desiredService(cluster)
	if err := controllerutil.SetControllerReference(cluster, desired, r.Scheme); err != nil {
		return err
	}

	svc := &corev1.Service{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(desired), svc); err != nil {
		if apierrors.IsNotFound(err) {
			return r.Create(ctx, desired)
		}
		return err
	}

	if !equality.Semantic.DeepEqual(svc.Spec.Ports, desired.Spec.Ports) ||
		!maps.Equal(svc.Spec.Selector, desired.Spec.Selector) ||
		!containsAll(svc.Labels, desired.Labels) ||
		!metav1.IsControlledBy(svc, cluster) {
		// Only what the controller owns: the rest of the spec (the cluster IP
		// allocated by the API server) must stay as it is.
		svc.Spec.Ports = desired.Spec.Ports
		svc.Spec.Selector = desired.Spec.Selector
		if svc.Labels == nil {
			svc.Labels = map[string]string{}
		}
		maps.Copy(svc.Labels, desired.Labels)
		if err := controllerutil.SetControllerReference(cluster, svc, r.Scheme); err != nil {
			return err
		}
		return r.Update(ctx, svc)
	}
	return nil
}
