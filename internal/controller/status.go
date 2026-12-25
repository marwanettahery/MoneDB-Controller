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
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// desiredStatus returns the status that the cluster should have, given the
// StatefulSet that runs it (nil when it does not exist yet). Like the other
// desiredXxx functions it is pure: no call to the API server, and the cluster
// it receives is not modified.
//
// Let "wanted" be cluster.Spec.Instances and "ready" the number of ready
// replicas reported by the StatefulSet (0 when there is none).
//
// The returned status has:
//   - ReadyInstances: "ready";
//   - Phase: Pending when there is no StatefulSet; Ready when ready >= wanted;
//     Creating in every other case (the StatefulSet exists and not all the
//     instances are ready). Failed and Deleting are not computed here;
//   - Conditions: the conditions of the cluster, plus one of type "Ready" that
//     is added or updated:
//   - Status True when the phase is Ready, False otherwise;
//   - Reason "StatefulSetNotFound" (no StatefulSet), "InstancesNotReady"
//     (Creating) or "AllInstancesReady" (Ready);
//   - Message "<ready>/<wanted> instances ready", for example "2/3 instances
//     ready";
//   - ObservedGeneration: the generation of the cluster, which tells the reader
//     which version of the spec this condition talks about;
//   - LastTransitionTime: the moment the Status last changed. It is kept when
//     the Status is the same as before, and set to now when it flips (or when
//     the condition is new). meta.SetStatusCondition does exactly that.
//     The other conditions of the cluster are kept as they are, and there is
//     never two conditions of type "Ready".
//
// The conditions slice of the cluster must not be modified in place: the
// result is built on a copy.
func desiredStatus(cluster *dbv1alpha1.Cluster, sts *appsv1.StatefulSet) dbv1alpha1.ClusterStatus {
	desiredStatus := cluster.Status.DeepCopy()
	var ready int32
	if sts == nil {
		ready = 0
	} else {
		ready = countReadyInstances(sts)
	}
	desiredStatus.ReadyInstances = ready
	desiredStatus.Phase = computePhase(sts, ready, cluster.Spec.Instances)
	meta.SetStatusCondition(&desiredStatus.Conditions, buildReadyCondition(cluster.Generation, desiredStatus.Phase, ready, cluster.Spec.Instances))
	return *desiredStatus
}

// reconcileStatus makes the status of the cluster match desiredStatus.
//
// It reads the StatefulSet of the cluster (same name and namespace as the
// cluster; a StatefulSet that is not found is not an error, it gives a nil
// StatefulSet to desiredStatus, and any other error is returned), computes the
// status, and writes it only when it differs from cluster.Status.
//
// The status is written through the status subresource (r.Status().Update):
// a plain Update does not write the status of a resource that has one, and the
// spec of the cluster must never be written here. The cluster must be the
// object that Reconcile read (it carries the resourceVersion), and it gets the
// new status.
//
// When the status did not change nothing is written. This is not an
// optimisation: writing the cluster wakes up its own reconcile, so a status
// that is rewritten at every reconcile makes the controller loop forever.
func (r *ClusterReconciler) reconcileStatus(ctx context.Context, cluster *dbv1alpha1.Cluster) error {
	sts, err := r.getStatefulSet(ctx, cluster)
	if err != nil {
		return err
	}
	clusterStatus := desiredStatus(cluster, sts)
	if equality.Semantic.DeepEqual(clusterStatus, cluster.Status) {
		return nil
	}
	cluster.Status = clusterStatus
	return r.Status().Update(ctx, cluster)
}

// countReadyInstances returns how many instances the StatefulSet says are ready:
// its Status.ReadyReplicas, and 0 for a nil StatefulSet (it does not exist yet).
func countReadyInstances(sts *appsv1.StatefulSet) int32 {
	if sts != nil {
		return sts.Status.ReadyReplicas
	}
	return 0
}

// computePhase returns the phase of a cluster that wants "wanted" instances, of
// which "ready" are ready, running in sts (nil when there is none): Pending
// without a StatefulSet, Ready when ready >= wanted, Creating otherwise. The
// StatefulSet is tested first: without one, comparing ready and wanted means
// nothing.
func computePhase(sts *appsv1.StatefulSet, ready, wanted int32) dbv1alpha1.ClusterPhase {
	if sts == nil {
		return dbv1alpha1.ClusterPhasePending
	}
	switch {
	case ready >= wanted:
		return dbv1alpha1.ClusterPhaseReady
	default:
		return dbv1alpha1.ClusterPhaseCreating
	}
}

// buildReadyCondition returns the "Ready" condition for the given phase: its
// Status, Reason and Message (see desiredStatus), and ObservedGeneration set to
// generation. It leaves LastTransitionTime empty: meta.SetStatusCondition sets
// it, and only when the Status flips.
func buildReadyCondition(generation int64, phase dbv1alpha1.ClusterPhase, ready, wanted int32) metav1.Condition {
	condition := metav1.Condition{}
	condition.Type = "Ready"
	if phase == dbv1alpha1.ClusterPhaseReady {
		condition.Status = metav1.ConditionTrue
	} else {
		condition.Status = metav1.ConditionFalse
	}
	condition.Message = fmt.Sprintf("%d/%d instances ready", ready, wanted)
	condition.ObservedGeneration = generation
	switch phase {
	case dbv1alpha1.ClusterPhasePending:
		condition.Reason = "StatefulSetNotFound"
	case dbv1alpha1.ClusterPhaseCreating:
		condition.Reason = "InstancesNotReady"
	case dbv1alpha1.ClusterPhaseReady:
		condition.Reason = "AllInstancesReady"
	}
	return condition
}

// getStatefulSet returns the StatefulSet of the cluster (same name and
// namespace), or nil and no error when it does not exist: for the status, a
// missing StatefulSet is a state ("Pending"), not a failure. Any other error is
// returned.
func (r *ClusterReconciler) getStatefulSet(ctx context.Context, cluster *dbv1alpha1.Cluster) (*appsv1.StatefulSet, error) {
	if cluster == nil {
		return nil, fmt.Errorf("the cluster is nil")

	}
	sts := &appsv1.StatefulSet{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(cluster), sts); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return sts, nil
}
