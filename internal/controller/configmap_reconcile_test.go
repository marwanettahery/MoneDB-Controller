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
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

func boolPtr(b bool) *bool { return &b }

// newReconciler returns a reconciler that talks to an in-memory API server
// holding objs.
func newReconciler(t *testing.T, objs ...client.Object) *ClusterReconciler {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := dbv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
	return &ClusterReconciler{Client: c, Scheme: s}
}

func clusterWithUID() *dbv1alpha1.Cluster {
	c := sampleCluster("demo", "prod")
	c.UID = types.UID("uid-demo")
	return c
}

func getConfigMap(t *testing.T, r *ClusterReconciler) *corev1.ConfigMap {
	t.Helper()
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: "prod", Name: "demo-config"}
	if err := r.Get(context.Background(), key, cm); err != nil {
		t.Fatalf("get ConfigMap: %v", err)
	}
	return cm
}

func TestReconcileConfigMapCreatesIt(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	cm := getConfigMap(t, r)
	want := desiredConfigMap(clusterWithUID())
	if !maps.Equal(cm.Data, want.Data) {
		t.Errorf("data = %v, want %v", cm.Data, want.Data)
	}
	if !maps.Equal(cm.Labels, want.Labels) {
		t.Errorf("labels = %v, want %v", cm.Labels, want.Labels)
	}
}

func TestReconcileConfigMapIsOwnedByTheCluster(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	owners := getConfigMap(t, r).OwnerReferences
	if len(owners) != 1 {
		t.Fatalf("owner references = %v, want exactly one", owners)
	}
	got := owners[0]
	want := metav1.OwnerReference{
		APIVersion:         "db.monedb.io/v1alpha1",
		Kind:               "Cluster",
		Name:               "demo",
		UID:                "uid-demo",
		Controller:         boolPtr(true),
		BlockOwnerDeletion: boolPtr(true),
	}
	if got.APIVersion != want.APIVersion || got.Kind != want.Kind || got.Name != want.Name || got.UID != want.UID {
		t.Errorf("owner = %+v, want %+v", got, want)
	}
	if got.Controller == nil || !*got.Controller {
		t.Errorf("owner is not the controller: %+v", got)
	}
	if got.BlockOwnerDeletion == nil || !*got.BlockOwnerDeletion {
		t.Errorf("owner does not block the deletion: %+v", got)
	}
}

func TestReconcileConfigMapCorrectsADriftedOne(t *testing.T) {
	drifted := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo-config", Namespace: "prod",
			Labels: map[string]string{"app.kubernetes.io/name": "wrong"},
		},
		Data: map[string]string{"MONEDB_DATA_DIR": "/tmp/elsewhere"},
	}
	r := newReconciler(t, drifted)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	cm := getConfigMap(t, r)
	want := desiredConfigMap(clusterWithUID())
	if !maps.Equal(cm.Data, want.Data) {
		t.Errorf("data = %v, want %v", cm.Data, want.Data)
	}
	if cm.Labels["app.kubernetes.io/name"] != "monedb" {
		t.Errorf("label name = %q, want monedb", cm.Labels["app.kubernetes.io/name"])
	}
}

func TestReconcileConfigMapRemovesAKeyThatIsNoLongerDesired(t *testing.T) {
	stale := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-config", Namespace: "prod"},
		Data:       map[string]string{"OLD_KEY": "old"},
	}
	r := newReconciler(t, stale)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	if _, ok := getConfigMap(t, r).Data["OLD_KEY"]; ok {
		t.Error("OLD_KEY is still there")
	}
}

func TestReconcileConfigMapKeepsTheLabelsAndAnnotationsOfOthers(t *testing.T) {
	touched := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo-config", Namespace: "prod",
			Labels:      map[string]string{"team": "db"},
			Annotations: map[string]string{"note": "kept"},
		},
	}
	r := newReconciler(t, touched)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	cm := getConfigMap(t, r)
	if cm.Labels["team"] != "db" {
		t.Errorf("the label of someone else was lost: %v", cm.Labels)
	}
	if cm.Annotations["note"] != "kept" {
		t.Errorf("the annotation of someone else was lost: %v", cm.Annotations)
	}
	if cm.Labels["app.kubernetes.io/instance"] != "demo" {
		t.Errorf("the desired labels are missing: %v", cm.Labels)
	}
}

func TestReconcileConfigMapWritesNothingWhenNothingChanges(t *testing.T) {
	r := newReconciler(t)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	before := getConfigMap(t, r).ResourceVersion

	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}
	if after := getConfigMap(t, r).ResourceVersion; after != before {
		t.Errorf("resourceVersion went from %s to %s: the second call wrote the object", before, after)
	}
}

func TestReconcileConfigMapRefusesAConfigMapOwnedBySomeoneElse(t *testing.T) {
	foreign := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo-config", Namespace: "prod",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1", Kind: "Deployment", Name: "other", UID: "uid-other",
				Controller: boolPtr(true),
			}},
		},
	}
	r := newReconciler(t, foreign)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err == nil {
		t.Fatal("expected an error: the ConfigMap is controlled by another owner")
	}
}

func TestReconcileConfigMapDoesNotTouchAnotherClusterConfigMap(t *testing.T) {
	other := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "other-config", Namespace: "prod"},
		Data:       map[string]string{"KEEP": "me"},
	}
	r := newReconciler(t, other)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	got := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: "prod", Name: "other-config"}
	if err := r.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got.Data, map[string]string{"KEEP": "me"}) {
		t.Errorf("another ConfigMap was changed: %v", got.Data)
	}
}

// ownedConfigMap returns a ConfigMap that is already right (data and owner),
// with the given labels.
func ownedConfigMap(labels map[string]string) *corev1.ConfigMap {
	cm := desiredConfigMap(clusterWithUID())
	cm.Labels = labels
	cm.OwnerReferences = []metav1.OwnerReference{{
		APIVersion:         "db.monedb.io/v1alpha1",
		Kind:               "Cluster",
		Name:               "demo",
		UID:                "uid-demo",
		Controller:         boolPtr(true),
		BlockOwnerDeletion: boolPtr(true),
	}}
	return cm
}

func TestReconcileConfigMapCorrectsALabelThatWasChanged(t *testing.T) {
	wrong := ownedConfigMap(map[string]string{
		"app.kubernetes.io/name":       "changed-by-someone",
		"app.kubernetes.io/instance":   "demo",
		"app.kubernetes.io/managed-by": "monedb-controller",
		"team":                         "db",
	})
	r := newReconciler(t, wrong)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	cm := getConfigMap(t, r)
	if cm.Labels["app.kubernetes.io/name"] != "monedb" {
		t.Errorf("the changed label was not corrected: %v", cm.Labels)
	}
	if cm.Labels["team"] != "db" {
		t.Errorf("the label of someone else was lost: %v", cm.Labels)
	}
}

func TestReconcileConfigMapRestoresALabelThatWasRemoved(t *testing.T) {
	missing := ownedConfigMap(map[string]string{
		"app.kubernetes.io/name": "monedb",
	})
	r := newReconciler(t, missing)
	if err := r.reconcileConfigMap(context.Background(), clusterWithUID()); err != nil {
		t.Fatal(err)
	}

	want := desiredConfigMap(clusterWithUID()).Labels
	cm := getConfigMap(t, r)
	for k, v := range want {
		if cm.Labels[k] != v {
			t.Errorf("label %s = %q, want %q", k, cm.Labels[k], v)
		}
	}
}
