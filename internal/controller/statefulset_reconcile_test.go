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
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func int32Ptr(v int32) *int32 { return &v }
func int64Ptr(v int64) *int64 { return &v }

func getStatefulSet(t *testing.T, r *ClusterReconciler) *appsv1.StatefulSet {
	t.Helper()
	sts := &appsv1.StatefulSet{}
	key := types.NamespacedName{Namespace: "prod", Name: "demo"}
	if err := r.Get(context.Background(), key, sts); err != nil {
		t.Fatalf("get StatefulSet: %v", err)
	}
	return sts
}

// settled returns a reconciler whose fake API server already holds the
// StatefulSet of clusterWithUID(), created by reconcileStatefulSet itself: the
// tests then change one thing at a time. It does not depend on how the
// controller remembers what it wrote (annotation, hash...).
func settled(t *testing.T) *ClusterReconciler {
	t.Helper()
	r := newReconciler(t)
	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	return r
}

// settledObject returns a copy of that StatefulSet, ready to be given to
// another reconciler.
func settledObject(t *testing.T) *appsv1.StatefulSet {
	t.Helper()
	sts := getStatefulSet(t, settled(t)).DeepCopy()
	sts.ResourceVersion = ""
	return sts
}

func updateStatefulSet(t *testing.T, r *ClusterReconciler, sts *appsv1.StatefulSet) {
	t.Helper()
	if err := r.Update(context.Background(), sts); err != nil {
		t.Fatalf("update StatefulSet: %v", err)
	}
}

func TestReconcileStatefulSetCreatesIt(t *testing.T) {
	r := settled(t)

	sts := getStatefulSet(t, r)
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want 1", sts.Spec.Replicas)
	}
	c := monedbContainer(t, sts)
	if c.Image != "monedb:test" {
		t.Errorf("image = %q, want monedb:test", c.Image)
	}
	if len(sts.Spec.VolumeClaimTemplates) != 1 {
		t.Fatalf("volume claim templates = %v, want one", sts.Spec.VolumeClaimTemplates)
	}
	size := sts.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests["storage"]
	if size.Cmp(resource.MustParse("1Gi")) != 0 {
		t.Errorf("storage = %s, want 1Gi", size.String())
	}
}

func TestReconcileStatefulSetIsOwnedByTheCluster(t *testing.T) {
	sts := getStatefulSet(t, settled(t))
	if !metav1.IsControlledBy(sts, clusterWithUID()) {
		t.Errorf("owner references = %v, want a controller reference to the cluster", sts.OwnerReferences)
	}
}

func TestReconcileStatefulSetFollowsTheInstances(t *testing.T) {
	r := settled(t)
	cluster := clusterWithUID()
	cluster.Spec.Instances = 3
	if err := r.reconcileStatefulSet(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}
	if got := getStatefulSet(t, r).Spec.Replicas; got == nil || *got != 3 {
		t.Errorf("replicas = %v, want 3", got)
	}
}

func TestReconcileStatefulSetFollowsTheImage(t *testing.T) {
	r := settled(t)
	cluster := clusterWithUID()
	cluster.Spec.Image = "monedb:next"
	if err := r.reconcileStatefulSet(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}
	if got := monedbContainer(t, getStatefulSet(t, r)).Image; got != "monedb:next" {
		t.Errorf("image = %q, want monedb:next", got)
	}
}

func TestReconcileStatefulSetFollowsTheResources(t *testing.T) {
	r := settled(t)
	cluster := clusterWithUID()
	cluster.Spec.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")}
	if err := r.reconcileStatefulSet(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}
	limit := monedbContainer(t, getStatefulSet(t, r)).Resources.Limits["memory"]
	if limit.Cmp(resource.MustParse("1Gi")) != 0 {
		t.Errorf("memory limit = %s, want 1Gi", limit.String())
	}
}

func TestReconcileStatefulSetWritesNothingWhenNothingChanged(t *testing.T) {
	r := settled(t)
	before := getStatefulSet(t, r).ResourceVersion
	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	if after := getStatefulSet(t, r).ResourceVersion; after != before {
		t.Errorf("resourceVersion %s -> %s: the StatefulSet was written for nothing", before, after)
	}
}

// The API server fills in the pod template with dozens of defaults. The live
// template is then never equal to the desired one, and a controller that
// compares them writes at every reconcile (and so wakes itself up forever).
func TestReconcileStatefulSetWritesNothingWhenTheServerFilledDefaults(t *testing.T) {
	r := settled(t)

	sts := getStatefulSet(t, r)
	sts.Spec.Template.Spec.TerminationGracePeriodSeconds = int64Ptr(30)
	sts.Spec.Template.Spec.DNSPolicy = "ClusterFirst"
	sts.Spec.Template.Spec.Containers[0].ImagePullPolicy = "IfNotPresent"
	sts.Spec.Template.Spec.Containers[0].LivenessProbe.TimeoutSeconds = 1
	sts.Spec.Template.Spec.Containers[0].LivenessProbe.PeriodSeconds = 10
	sts.Spec.PodManagementPolicy = "OrderedReady"
	updateStatefulSet(t, r, sts)

	before := getStatefulSet(t, r).ResourceVersion
	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	if after := getStatefulSet(t, r).ResourceVersion; after != before {
		t.Errorf("resourceVersion %s -> %s: the defaults of the server made the controller write", before, after)
	}
}

// What the API server refuses to change must never be sent: selector,
// serviceName and volume claim templates. A new storage size therefore does not
// reach an existing StatefulSet, and must not break the update of the rest.
func TestReconcileStatefulSetNeverChangesTheImmutableFields(t *testing.T) {
	r := settled(t)
	cluster := clusterWithUID()
	cluster.Spec.Image = "monedb:next"
	cluster.Spec.Storage.Size = resource.MustParse("5Gi")
	cluster.Spec.Storage.StorageClassName = strPtr("fast")
	if err := r.reconcileStatefulSet(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}

	sts := getStatefulSet(t, r)
	if got := monedbContainer(t, sts).Image; got != "monedb:next" {
		t.Errorf("image = %q, want monedb:next", got)
	}
	claim := sts.Spec.VolumeClaimTemplates[0].Spec
	size := claim.Resources.Requests["storage"]
	if size.Cmp(resource.MustParse("1Gi")) != 0 {
		t.Errorf("storage = %s, want 1Gi: the volume claim templates cannot change", size.String())
	}
	if claim.StorageClassName != nil {
		t.Errorf("storage class = %q, want nil: the volume claim templates cannot change", *claim.StorageClassName)
	}
	if sts.Spec.ServiceName != "demo-headless" {
		t.Errorf("serviceName = %q, want demo-headless", sts.Spec.ServiceName)
	}
}

func TestReconcileStatefulSetCorrectsALabelThatWasChanged(t *testing.T) {
	sts := settledObject(t)
	sts.Labels["app.kubernetes.io/instance"] = "someone-else"
	sts.Labels["team"] = "db"
	r := newReconciler(t, sts)

	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	got := getStatefulSet(t, r).Labels
	if got["app.kubernetes.io/instance"] != "demo" {
		t.Errorf("instance label = %q, want demo", got["app.kubernetes.io/instance"])
	}
	if got["team"] != "db" {
		t.Errorf("the label of someone else was lost: %v", got)
	}
}

func TestReconcileStatefulSetKeepsTheLabelsAndAnnotationsOfOthers(t *testing.T) {
	sts := settledObject(t)
	sts.Labels["team"] = "db"
	if sts.Annotations == nil {
		sts.Annotations = map[string]string{}
	}
	sts.Annotations["example.com/note"] = "keep me"
	r := newReconciler(t, sts)

	cluster := clusterWithUID()
	cluster.Spec.Instances = 2 // forces a real update
	if err := r.reconcileStatefulSet(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}
	got := getStatefulSet(t, r)
	if got.Labels["team"] != "db" || got.Annotations["example.com/note"] != "keep me" {
		t.Errorf("labels %v / annotations %v lost what someone else had set", got.Labels, got.Annotations)
	}
	if *got.Spec.Replicas != 2 {
		t.Errorf("replicas = %d, want 2", *got.Spec.Replicas)
	}
}

func TestReconcileStatefulSetAdoptsAStatefulSetWithoutOwner(t *testing.T) {
	sts := settledObject(t)
	sts.OwnerReferences = nil
	r := newReconciler(t, sts)

	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	if got := getStatefulSet(t, r); !metav1.IsControlledBy(got, clusterWithUID()) {
		t.Errorf("owner references = %v, want a controller reference to the cluster", got.OwnerReferences)
	}
}

func TestReconcileStatefulSetRefusesAStatefulSetOwnedBySomeoneElse(t *testing.T) {
	sts := settledObject(t)
	sts.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "example.com/v1", Kind: "Other", Name: "other", UID: "uid-other",
		Controller: boolPtr(true),
	}}
	r := newReconciler(t, sts)
	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err == nil {
		t.Fatal("expected an error: the StatefulSet is controlled by another owner")
	}
}

func TestReconcileStatefulSetDoesNotTouchAnotherStatefulSet(t *testing.T) {
	other := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "prod"},
		Spec:       appsv1.StatefulSetSpec{Replicas: int32Ptr(7)},
	}
	r := newReconciler(t, other)
	if err := r.reconcileStatefulSet(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := &appsv1.StatefulSet{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: "prod", Name: "other"}, got); err != nil {
		t.Fatal(err)
	}
	if *got.Spec.Replicas != 7 {
		t.Errorf("another StatefulSet was changed: replicas = %d, want 7", *got.Spec.Replicas)
	}
}
