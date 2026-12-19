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

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

func sampleCluster(name, namespace string) *dbv1alpha1.Cluster {
	return &dbv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: dbv1alpha1.ClusterSpec{
			Image:     "monedb:test",
			Instances: 1,
			Storage:   dbv1alpha1.StorageSpec{Size: resource.MustParse("1Gi")},
		},
	}
}

func TestDesiredConfigMapIsNotNil(t *testing.T) {
	if desiredConfigMap(sampleCluster("demo", "prod")) == nil {
		t.Fatal("desiredConfigMap returned nil")
	}
}

func TestDesiredConfigMapNameAndNamespace(t *testing.T) {
	cm := desiredConfigMap(sampleCluster("demo", "prod"))
	if cm.Name != "demo-config" {
		t.Errorf("name = %q, want %q", cm.Name, "demo-config")
	}
	if cm.Namespace != "prod" {
		t.Errorf("namespace = %q, want %q", cm.Namespace, "prod")
	}
}

func TestDesiredConfigMapNameFollowsTheCluster(t *testing.T) {
	cm := desiredConfigMap(sampleCluster("other", "dev"))
	if cm.Name != "other-config" || cm.Namespace != "dev" {
		t.Errorf("got %s/%s, want dev/other-config", cm.Namespace, cm.Name)
	}
}

func TestDesiredConfigMapLabels(t *testing.T) {
	cm := desiredConfigMap(sampleCluster("demo", "prod"))
	want := map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   "demo",
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	if !maps.Equal(cm.Labels, want) {
		t.Errorf("labels = %v, want %v", cm.Labels, want)
	}
}

func TestDesiredConfigMapData(t *testing.T) {
	cm := desiredConfigMap(sampleCluster("demo", "prod"))
	want := map[string]string{
		"MONEDB_CLUSTER_NAME": "demo",
		"MONEDB_DATA_DIR":     "/var/lib/monedb",
	}
	if !maps.Equal(cm.Data, want) {
		t.Errorf("data = %v, want %v", cm.Data, want)
	}
}

func TestDesiredConfigMapIsRepeatable(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	first := desiredConfigMap(cluster)
	second := desiredConfigMap(cluster)
	if first.Name != second.Name || !maps.Equal(first.Labels, second.Labels) || !maps.Equal(first.Data, second.Data) {
		t.Errorf("two calls differ: %v and %v", first, second)
	}
}

func TestDesiredConfigMapSharesNothingBetweenCalls(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	first := desiredConfigMap(cluster)
	first.Data["MONEDB_DATA_DIR"] = "changed"
	first.Labels["app.kubernetes.io/name"] = "changed"

	second := desiredConfigMap(cluster)
	if second.Data["MONEDB_DATA_DIR"] != "/var/lib/monedb" || second.Labels["app.kubernetes.io/name"] != "monedb" {
		t.Errorf("a change on one ConfigMap leaked into the next one: %v %v", second.Data, second.Labels)
	}
}

func TestDesiredConfigMapDoesNotChangeTheCluster(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	before := cluster.DeepCopy()
	desiredConfigMap(cluster)

	if cluster.Name != before.Name || cluster.Namespace != before.Namespace ||
		cluster.Spec.Image != before.Spec.Image || len(cluster.Labels) != 0 {
		t.Errorf("the cluster changed: %+v", cluster)
	}
}

func TestDesiredConfigMapHasNoOwnerYet(t *testing.T) {
	cm := desiredConfigMap(sampleCluster("demo", "prod"))
	if len(cm.OwnerReferences) != 0 {
		t.Errorf("owner references = %v, want none: they come with the next step", cm.OwnerReferences)
	}
}
