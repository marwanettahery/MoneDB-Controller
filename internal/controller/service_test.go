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
	"maps"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// newDesiredService calls desiredService and stops the test, with a clear
// message, if it returns nil.
func newDesiredService(t *testing.T, cluster *dbv1alpha1.Cluster) *corev1.Service {
	t.Helper()
	svc := desiredService(cluster)
	if svc == nil {
		t.Fatal("desiredService returned nil")
	}
	return svc
}

func TestDesiredServiceIsNotNil(t *testing.T) {
	if desiredService(sampleCluster("demo", "prod")) == nil {
		t.Fatal("desiredService returned nil")
	}
}

func TestDesiredServiceNameAndNamespace(t *testing.T) {
	svc := newDesiredService(t, sampleCluster("demo", "prod"))
	if svc.Name != "demo-rw" || svc.Namespace != "prod" {
		t.Errorf("got %s/%s, want prod/demo-rw", svc.Namespace, svc.Name)
	}

	svc = newDesiredService(t, sampleCluster("other", "dev"))
	if svc.Name != "other-rw" || svc.Namespace != "dev" {
		t.Errorf("got %s/%s, want dev/other-rw", svc.Namespace, svc.Name)
	}
}

func TestDesiredServiceLabels(t *testing.T) {
	svc := newDesiredService(t, sampleCluster("demo", "prod"))
	want := map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   "demo",
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	if !maps.Equal(svc.Labels, want) {
		t.Errorf("labels = %v, want %v", svc.Labels, want)
	}
}

func TestDesiredServiceSelector(t *testing.T) {
	svc := newDesiredService(t, sampleCluster("demo", "prod"))
	want := map[string]string{
		"app.kubernetes.io/name":     "monedb",
		"app.kubernetes.io/instance": "demo",
	}
	if !maps.Equal(svc.Spec.Selector, want) {
		t.Errorf("selector = %v, want %v", svc.Spec.Selector, want)
	}
}

// The pods will carry the labels of the ConfigMap: the selector of the Service
// must only ask for labels that these have.
func TestDesiredServiceSelectsWhatTheOtherObjectsOfTheClusterAreLabeledWith(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	labels := desiredConfigMap(cluster).Labels
	selector := newDesiredService(t, cluster).Spec.Selector
	if !containsAll(labels, selector) {
		t.Errorf("selector %v is not a subset of the labels %v", selector, labels)
	}
}

func TestDesiredServicePort(t *testing.T) {
	ports := newDesiredService(t, sampleCluster("demo", "prod")).Spec.Ports
	if len(ports) != 1 {
		t.Fatalf("ports = %v, want exactly one", ports)
	}
	p := ports[0]
	if p.Name != "monedb" {
		t.Errorf("port name = %q, want monedb", p.Name)
	}
	if p.Port != 5433 {
		t.Errorf("port = %d, want 5433", p.Port)
	}
	if p.TargetPort != intstr.FromInt32(5433) {
		t.Errorf("target port = %v, want 5433", p.TargetPort)
	}
	if p.Protocol != corev1.ProtocolTCP {
		t.Errorf("protocol = %q, want TCP", p.Protocol)
	}
}

func TestDesiredServiceIsClusterIP(t *testing.T) {
	if got := newDesiredService(t, sampleCluster("demo", "prod")).Spec.Type; got != corev1.ServiceTypeClusterIP {
		t.Errorf("type = %q, want ClusterIP", got)
	}
}

func TestDesiredServiceSharesNothingBetweenCalls(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	first := newDesiredService(t, cluster)
	first.Labels["app.kubernetes.io/name"] = "changed"
	first.Spec.Selector["app.kubernetes.io/name"] = "changed"
	first.Spec.Ports[0].Port = 1

	second := newDesiredService(t, cluster)
	if second.Labels["app.kubernetes.io/name"] != "monedb" ||
		second.Spec.Selector["app.kubernetes.io/name"] != "monedb" ||
		second.Spec.Ports[0].Port != 5433 {
		t.Errorf("a change on one Service leaked into the next one: %+v", second)
	}
}

func TestDesiredServiceDoesNotChangeTheCluster(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	before := cluster.DeepCopy()
	newDesiredService(t, cluster)

	if cluster.Name != before.Name || cluster.Namespace != before.Namespace ||
		cluster.Spec.Image != before.Spec.Image || len(cluster.Labels) != 0 {
		t.Errorf("the cluster changed: %+v", cluster)
	}
}

func TestDesiredServiceHasNoOwnerYet(t *testing.T) {
	svc := newDesiredService(t, sampleCluster("demo", "prod"))
	if len(svc.OwnerReferences) != 0 {
		t.Errorf("owner references = %v, want none: reconcileService adds it", svc.OwnerReferences)
	}
}
