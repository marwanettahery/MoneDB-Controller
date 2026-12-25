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
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// stsWithReady returns a StatefulSet that reports "ready" ready replicas.
func stsWithReady(ready int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "prod"},
		Status:     appsv1.StatefulSetStatus{ReadyReplicas: ready},
	}
}

// readyCondition returns the condition of type Ready, and stops the test when
// there is none or when there are several.
func readyCondition(t *testing.T, status dbv1alpha1.ClusterStatus) metav1.Condition {
	t.Helper()
	var found []metav1.Condition
	for _, c := range status.Conditions {
		if c.Type == "Ready" {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one Ready condition, got %d in %v", len(found), status.Conditions)
	}
	return found[0]
}

func clusterWithInstances(n int32) *dbv1alpha1.Cluster {
	c := sampleCluster("demo", "prod")
	c.Spec.Instances = n
	return c
}

func TestDesiredStatusWithoutStatefulSetIsPending(t *testing.T) {
	status := desiredStatus(clusterWithInstances(1), nil)
	if status.Phase != dbv1alpha1.ClusterPhasePending {
		t.Errorf("phase = %q, want Pending", status.Phase)
	}
	if status.ReadyInstances != 0 {
		t.Errorf("readyInstances = %d, want 0", status.ReadyInstances)
	}
	c := readyCondition(t, status)
	if c.Status != metav1.ConditionFalse || c.Reason != "StatefulSetNotFound" || c.Message != "0/1 instances ready" {
		t.Errorf("condition = %s/%s/%q, want False/StatefulSetNotFound/\"0/1 instances ready\"",
			c.Status, c.Reason, c.Message)
	}
}

func TestDesiredStatusWithNothingReadyIsCreating(t *testing.T) {
	status := desiredStatus(clusterWithInstances(1), stsWithReady(0))
	if status.Phase != dbv1alpha1.ClusterPhaseCreating {
		t.Errorf("phase = %q, want Creating", status.Phase)
	}
	c := readyCondition(t, status)
	if c.Status != metav1.ConditionFalse || c.Reason != "InstancesNotReady" || c.Message != "0/1 instances ready" {
		t.Errorf("condition = %s/%s/%q, want False/InstancesNotReady/\"0/1 instances ready\"",
			c.Status, c.Reason, c.Message)
	}
}

func TestDesiredStatusWithSomeInstancesReadyIsStillCreating(t *testing.T) {
	status := desiredStatus(clusterWithInstances(3), stsWithReady(2))
	if status.Phase != dbv1alpha1.ClusterPhaseCreating {
		t.Errorf("phase = %q, want Creating", status.Phase)
	}
	if status.ReadyInstances != 2 {
		t.Errorf("readyInstances = %d, want 2", status.ReadyInstances)
	}
	if c := readyCondition(t, status); c.Status != metav1.ConditionFalse || c.Message != "2/3 instances ready" {
		t.Errorf("condition = %s/%q, want False/\"2/3 instances ready\"", c.Status, c.Message)
	}
}

func TestDesiredStatusWithAllInstancesReadyIsReady(t *testing.T) {
	status := desiredStatus(clusterWithInstances(1), stsWithReady(1))
	if status.Phase != dbv1alpha1.ClusterPhaseReady {
		t.Errorf("phase = %q, want Ready", status.Phase)
	}
	if status.ReadyInstances != 1 {
		t.Errorf("readyInstances = %d, want 1", status.ReadyInstances)
	}
	c := readyCondition(t, status)
	if c.Status != metav1.ConditionTrue || c.Reason != "AllInstancesReady" || c.Message != "1/1 instances ready" {
		t.Errorf("condition = %s/%s/%q, want True/AllInstancesReady/\"1/1 instances ready\"",
			c.Status, c.Reason, c.Message)
	}
}

func TestDesiredStatusReadyInstancesComesFromTheStatefulSet(t *testing.T) {
	if got := desiredStatus(clusterWithInstances(5), stsWithReady(4)).ReadyInstances; got != 4 {
		t.Errorf("readyInstances = %d, want 4", got)
	}
}

func TestDesiredStatusConditionTellsWhichGenerationItTalksAbout(t *testing.T) {
	cluster := clusterWithInstances(1)
	cluster.Generation = 7
	if got := readyCondition(t, desiredStatus(cluster, stsWithReady(1))).ObservedGeneration; got != 7 {
		t.Errorf("observedGeneration = %d, want 7", got)
	}
}

func TestDesiredStatusKeepsTheTransitionTimeWhileTheStatusDoesNotChange(t *testing.T) {
	old := metav1.NewTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	cluster := clusterWithInstances(1)
	cluster.Status.Conditions = []metav1.Condition{{
		Type: "Ready", Status: metav1.ConditionFalse, Reason: "InstancesNotReady",
		Message: "0/1 instances ready", LastTransitionTime: old,
	}}

	// still False: only the reason changes
	c := readyCondition(t, desiredStatus(cluster, nil))
	if !c.LastTransitionTime.Equal(&old) {
		t.Errorf("lastTransitionTime = %v, want %v: the status did not change", c.LastTransitionTime, old)
	}
}

func TestDesiredStatusSetsTheTransitionTimeWhenTheStatusFlips(t *testing.T) {
	old := metav1.NewTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	cluster := clusterWithInstances(1)
	cluster.Status.Conditions = []metav1.Condition{{
		Type: "Ready", Status: metav1.ConditionFalse, Reason: "InstancesNotReady",
		Message: "0/1 instances ready", LastTransitionTime: old,
	}}

	c := readyCondition(t, desiredStatus(cluster, stsWithReady(1)))
	if c.Status != metav1.ConditionTrue {
		t.Fatalf("status = %s, want True", c.Status)
	}
	if !c.LastTransitionTime.After(old.Time) {
		t.Errorf("lastTransitionTime = %v, want a time after %v: the status flipped", c.LastTransitionTime, old)
	}
}

func TestDesiredStatusSetsTheTransitionTimeOfANewCondition(t *testing.T) {
	c := readyCondition(t, desiredStatus(clusterWithInstances(1), nil))
	if c.LastTransitionTime.IsZero() {
		t.Error("lastTransitionTime is zero on a new condition")
	}
}

func TestDesiredStatusKeepsTheOtherConditions(t *testing.T) {
	cluster := clusterWithInstances(1)
	cluster.Status.Conditions = []metav1.Condition{
		{Type: "Custom", Status: metav1.ConditionTrue, Reason: "Because", Message: "keep me"},
		{Type: "Ready", Status: metav1.ConditionFalse, Reason: "Old", Message: "old"},
	}
	status := desiredStatus(cluster, stsWithReady(1))

	custom := meta.FindStatusCondition(status.Conditions, "Custom")
	if custom == nil || custom.Reason != "Because" || custom.Message != "keep me" {
		t.Errorf("the other condition was lost or changed: %v", status.Conditions)
	}
	readyCondition(t, status) // exactly one Ready, however many times it is called
}

func TestDesiredStatusDoesNotChangeTheCluster(t *testing.T) {
	cluster := clusterWithInstances(1)
	cluster.Status.Conditions = []metav1.Condition{
		{Type: "Ready", Status: metav1.ConditionFalse, Reason: "Old", Message: "old"},
	}
	before := cluster.DeepCopy()
	desiredStatus(cluster, stsWithReady(1))

	if !equality.Semantic.DeepEqual(cluster, before) {
		t.Errorf("the cluster changed: %+v", cluster.Status)
	}
}

func TestDesiredStatusDoesNotChangeTheStatefulSet(t *testing.T) {
	sts := stsWithReady(1)
	before := sts.DeepCopy()
	desiredStatus(clusterWithInstances(1), sts)

	if !equality.Semantic.DeepEqual(sts, before) {
		t.Errorf("the StatefulSet changed: %+v", sts)
	}
}

func TestDesiredStatusIsStableWhenCalledAgainOnItsOwnResult(t *testing.T) {
	cluster := clusterWithInstances(1)
	cluster.Status = desiredStatus(cluster, stsWithReady(1))
	again := desiredStatus(cluster, stsWithReady(1))

	if !equality.Semantic.DeepEqual(cluster.Status, again) {
		t.Errorf("second call differs from the first:\n%+v\n%+v", cluster.Status, again)
	}
}
