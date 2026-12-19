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
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func getService(t *testing.T, r *ClusterReconciler) *corev1.Service {
	t.Helper()
	svc := &corev1.Service{}
	key := types.NamespacedName{Namespace: "prod", Name: "demo-rw"}
	if err := r.Get(context.Background(), key, svc); err != nil {
		t.Fatalf("get Service: %v", err)
	}
	return svc
}

// ownedService returns a Service that is already right and owned by the
// cluster, so that a test can break one thing at a time.
func ownedService(t *testing.T) *corev1.Service {
	t.Helper()
	svc := newDesiredService(t, clusterWithUID())
	svc.OwnerReferences = []metav1.OwnerReference{{
		APIVersion:         "db.monedb.io/v1alpha1",
		Kind:               "Cluster",
		Name:               "demo",
		UID:                "uid-demo",
		Controller:         boolPtr(true),
		BlockOwnerDeletion: boolPtr(true),
	}}
	return svc
}

func TestReconcileServiceCreatesIt(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	svc := getService(t, r)
	want := newDesiredService(t, clusterWithUID())
	if !maps.Equal(svc.Spec.Selector, want.Spec.Selector) {
		t.Errorf("selector = %v, want %v", svc.Spec.Selector, want.Spec.Selector)
	}
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 5433 {
		t.Errorf("ports = %v, want 5433", svc.Spec.Ports)
	}
	if !maps.Equal(svc.Labels, want.Labels) {
		t.Errorf("labels = %v, want %v", svc.Labels, want.Labels)
	}
}

func TestReconcileServiceIsOwnedByTheCluster(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	owners := getService(t, r).OwnerReferences
	if len(owners) != 1 {
		t.Fatalf("owner references = %v, want exactly one", owners)
	}
	got := owners[0]
	if got.Kind != "Cluster" || got.Name != "demo" || got.UID != "uid-demo" {
		t.Errorf("owner = %+v", got)
	}
	if got.Controller == nil || !*got.Controller {
		t.Errorf("owner is not the controller: %+v", got)
	}
}

func TestReconcileServiceCorrectsTheSelector(t *testing.T) {
	svc := ownedService(t)
	svc.Spec.Selector = map[string]string{"app": "other"}
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	want := newDesiredService(t, clusterWithUID()).Spec.Selector
	if got := getService(t, r).Spec.Selector; !maps.Equal(got, want) {
		t.Errorf("selector = %v, want %v", got, want)
	}
}

func TestReconcileServiceCorrectsThePorts(t *testing.T) {
	svc := ownedService(t)
	svc.Spec.Ports = []corev1.ServicePort{{
		Name: "monedb", Port: 80, TargetPort: intstr.FromInt32(80), Protocol: corev1.ProtocolTCP,
	}}
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	ports := getService(t, r).Spec.Ports
	if len(ports) != 1 || ports[0].Port != 5433 || ports[0].TargetPort != intstr.FromInt32(5433) {
		t.Errorf("ports = %v, want 5433 -> 5433", ports)
	}
}

// The API server allocates the cluster IP and refuses to change it: replacing
// the whole spec would lose it.
func TestReconcileServiceKeepsTheClusterIP(t *testing.T) {
	svc := ownedService(t)
	svc.Spec.ClusterIP = "10.96.0.10"
	svc.Spec.ClusterIPs = []string{"10.96.0.10"}
	svc.Spec.Ports[0].Port = 80 // forces an update
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := getService(t, r)
	if got.Spec.ClusterIP != "10.96.0.10" || len(got.Spec.ClusterIPs) != 1 || got.Spec.ClusterIPs[0] != "10.96.0.10" {
		t.Errorf("the cluster IP was lost: %q %v", got.Spec.ClusterIP, got.Spec.ClusterIPs)
	}
	if got.Spec.Ports[0].Port != 5433 {
		t.Errorf("the port was not corrected: %v", got.Spec.Ports)
	}
}

func TestReconcileServiceCorrectsALabelThatWasChanged(t *testing.T) {
	svc := ownedService(t)
	svc.Labels["app.kubernetes.io/name"] = "changed-by-someone"
	svc.Labels["team"] = "db"
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := getService(t, r)
	if got.Labels["app.kubernetes.io/name"] != "monedb" {
		t.Errorf("the changed label was not corrected: %v", got.Labels)
	}
	if got.Labels["team"] != "db" {
		t.Errorf("the label of someone else was lost: %v", got.Labels)
	}
}

func TestReconcileServiceKeepsTheLabelsAndAnnotationsOfOthers(t *testing.T) {
	svc := ownedService(t)
	svc.Labels["team"] = "db"
	svc.Annotations = map[string]string{"note": "kept"}
	svc.Spec.Selector = map[string]string{"app": "other"} // forces an update
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := getService(t, r)
	if got.Labels["team"] != "db" || got.Annotations["note"] != "kept" {
		t.Errorf("labels = %v, annotations = %v", got.Labels, got.Annotations)
	}
}

func TestReconcileServiceAdoptsAServiceWithoutOwner(t *testing.T) {
	svc := ownedService(t)
	svc.OwnerReferences = nil
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	if owners := getService(t, r).OwnerReferences; len(owners) != 1 {
		t.Errorf("owner references = %v, want the cluster", owners)
	}
}

func TestReconcileServiceWritesNothingWhenNothingChanges(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	before := getService(t, r).ResourceVersion

	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	if after := getService(t, r).ResourceVersion; after != before {
		t.Errorf("resourceVersion went from %s to %s: the second call wrote the object", before, after)
	}
}

func TestReconcileServiceRefusesAServiceOwnedBySomeoneElse(t *testing.T) {
	svc := ownedService(t)
	svc.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "apps/v1", Kind: "Deployment", Name: "other", UID: "uid-other",
		Controller: boolPtr(true),
	}}
	r := newReconciler(t, svc)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err == nil {
		t.Fatal("expected an error: the Service is controlled by another owner")
	}
}

func TestReconcileServiceDoesNotTouchAnotherService(t *testing.T) {
	other := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "other-rw", Namespace: "prod"},
		Spec:       corev1.ServiceSpec{Selector: map[string]string{"keep": "me"}},
	}
	r := newReconciler(t, other)
	if err := r.reconcileService(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := &corev1.Service{}
	key := types.NamespacedName{Namespace: "prod", Name: "other-rw"}
	if err := r.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got.Spec.Selector, map[string]string{"keep": "me"}) {
		t.Errorf("another Service was changed: %v", got.Spec.Selector)
	}
}
