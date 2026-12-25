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
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// newStatusReconciler is newReconciler for a fake API server that, like the real
// one, has a status subresource on the Cluster: Update does not write the
// status, only Status().Update does.
func newStatusReconciler(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) *ClusterReconciler {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := dbv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().
		WithScheme(s).
		WithStatusSubresource(&dbv1alpha1.Cluster{}).
		WithObjects(objs...).
		WithInterceptorFuncs(funcs).
		Build()
	return &ClusterReconciler{Client: c, Scheme: s}
}

// storedCluster reads the cluster the way Reconcile does.
func storedCluster(t *testing.T, r *ClusterReconciler) *dbv1alpha1.Cluster {
	t.Helper()
	cluster := &dbv1alpha1.Cluster{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: "prod", Name: "demo"}, cluster); err != nil {
		t.Fatalf("get Cluster: %v", err)
	}
	return cluster
}

func reconcileStoredStatus(t *testing.T, r *ClusterReconciler) {
	t.Helper()
	if err := r.reconcileStatus(context.Background(), storedCluster(t, r)); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileStatusWithoutStatefulSetIsPending(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID())
	reconcileStoredStatus(t, r)

	status := storedCluster(t, r).Status
	if status.Phase != dbv1alpha1.ClusterPhasePending || status.ReadyInstances != 0 {
		t.Errorf("status = %q/%d, want Pending/0", status.Phase, status.ReadyInstances)
	}
	if c := readyCondition(t, status); c.Status != metav1.ConditionFalse {
		t.Errorf("Ready = %s, want False", c.Status)
	}
}

func TestReconcileStatusWithAStatefulSetThatIsNotReadyIsCreating(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), stsWithReady(0))
	reconcileStoredStatus(t, r)

	if got := storedCluster(t, r).Status.Phase; got != dbv1alpha1.ClusterPhaseCreating {
		t.Errorf("phase = %q, want Creating", got)
	}
}

func TestReconcileStatusWithAReadyStatefulSetIsReady(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), stsWithReady(1))
	reconcileStoredStatus(t, r)

	status := storedCluster(t, r).Status
	if status.Phase != dbv1alpha1.ClusterPhaseReady || status.ReadyInstances != 1 {
		t.Errorf("status = %q/%d, want Ready/1", status.Phase, status.ReadyInstances)
	}
	if c := readyCondition(t, status); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %s, want True", c.Status)
	}
}

func TestReconcileStatusFollowsTheStatefulSet(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), stsWithReady(0))
	reconcileStoredStatus(t, r)

	sts := &appsv1.StatefulSet{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: "prod", Name: "demo"}, sts); err != nil {
		t.Fatal(err)
	}
	sts.Status.ReadyReplicas = 1
	if err := r.Status().Update(context.Background(), sts); err != nil {
		t.Fatal(err)
	}
	reconcileStoredStatus(t, r)

	status := storedCluster(t, r).Status
	if status.Phase != dbv1alpha1.ClusterPhaseReady || status.ReadyInstances != 1 {
		t.Errorf("status = %q/%d, want Ready/1", status.Phase, status.ReadyInstances)
	}
}

func TestReconcileStatusWritesNothingWhenNothingChanged(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), stsWithReady(1))
	reconcileStoredStatus(t, r)
	before := storedCluster(t, r).ResourceVersion

	reconcileStoredStatus(t, r)
	if after := storedCluster(t, r).ResourceVersion; after != before {
		t.Errorf("resourceVersion %s -> %s: the status was written for nothing", before, after)
	}
}

// The status is written through the status subresource: the spec that the
// reconciler holds in memory is never written.
func TestReconcileStatusNeverWritesTheSpec(t *testing.T) {
	stored := clusterWithUID()
	stored.Spec.Image = "stored:1"
	r := newStatusReconciler(t, interceptor.Funcs{}, stored, stsWithReady(1))

	cluster := storedCluster(t, r)
	cluster.Spec.Image = "in-memory:2"
	if err := r.reconcileStatus(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}

	got := storedCluster(t, r)
	if got.Spec.Image != "stored:1" {
		t.Errorf("image = %q, want stored:1: the spec was written", got.Spec.Image)
	}
	if got.Status.Phase != dbv1alpha1.ClusterPhaseReady {
		t.Errorf("phase = %q, want Ready: the status was not written", got.Status.Phase)
	}
}

func TestReconcileStatusGivesTheNewStatusToTheCluster(t *testing.T) {
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), stsWithReady(1))
	cluster := storedCluster(t, r)
	if err := r.reconcileStatus(context.Background(), cluster); err != nil {
		t.Fatal(err)
	}
	if cluster.Status.Phase != dbv1alpha1.ClusterPhaseReady {
		t.Errorf("phase on the object given = %q, want Ready", cluster.Status.Phase)
	}
}

func TestReconcileStatusIgnoresTheStatefulSetOfAnotherCluster(t *testing.T) {
	other := stsWithReady(1)
	other.Name = "other"
	r := newStatusReconciler(t, interceptor.Funcs{}, clusterWithUID(), other)
	reconcileStoredStatus(t, r)

	if got := storedCluster(t, r).Status.Phase; got != dbv1alpha1.ClusterPhasePending {
		t.Errorf("phase = %q, want Pending: the StatefulSet of another cluster was used", got)
	}
}

func TestReconcileStatusReturnsTheErrorWhenTheStatefulSetCannotBeRead(t *testing.T) {
	boom := errors.New("boom")
	r := newStatusReconciler(t, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*appsv1.StatefulSet); ok {
				return boom
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}, clusterWithUID())

	err := r.reconcileStatus(context.Background(), storedCluster(t, r))
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v: only NotFound means that there is no StatefulSet", err, boom)
	}
	if got := storedCluster(t, r).Status.Phase; got != "" {
		t.Errorf("phase = %q, want nothing written", got)
	}
}

func TestReconcileStatusReturnsTheErrorWhenTheStatusCannotBeWritten(t *testing.T) {
	boom := errors.New("boom")
	r := newStatusReconciler(t, interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return boom
		},
	}, clusterWithUID(), stsWithReady(1))

	err := r.reconcileStatus(context.Background(), storedCluster(t, r))
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
}
