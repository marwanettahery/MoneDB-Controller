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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// newDesiredStatefulSet calls desiredStatefulSet and stops the test, with a
// clear message, if it returns nil.
func newDesiredStatefulSet(t *testing.T, cluster *dbv1alpha1.Cluster) *appsv1.StatefulSet {
	t.Helper()
	sts := desiredStatefulSet(cluster)
	if sts == nil {
		t.Fatal("desiredStatefulSet returned nil")
	}
	return sts
}

// monedbContainer returns the only container of the pod, "monedb".
func monedbContainer(t *testing.T, sts *appsv1.StatefulSet) corev1.Container {
	t.Helper()
	containers := sts.Spec.Template.Spec.Containers
	if len(containers) != 1 || containers[0].Name != "monedb" {
		t.Fatalf("containers = %v, want exactly one, named monedb", containers)
	}
	return containers[0]
}

func strPtr(s string) *string { return &s }

func TestDesiredStatefulSetIsNotNil(t *testing.T) {
	if desiredStatefulSet(sampleCluster("demo", "prod")) == nil {
		t.Fatal("desiredStatefulSet returned nil")
	}
}

func TestDesiredStatefulSetNameAndNamespace(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	if sts.Name != "demo" || sts.Namespace != "prod" {
		t.Errorf("got %s/%s, want prod/demo", sts.Namespace, sts.Name)
	}
}

func TestDesiredStatefulSetLabels(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	want := map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   "demo",
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	if !maps.Equal(sts.Labels, want) {
		t.Errorf("labels = %v, want %v", sts.Labels, want)
	}
}

func TestDesiredStatefulSetReplicas(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	sts := newDesiredStatefulSet(t, cluster)
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want 1", sts.Spec.Replicas)
	}

	cluster.Spec.Instances = 3
	sts = newDesiredStatefulSet(t, cluster)
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 3 {
		t.Errorf("replicas = %v, want 3", sts.Spec.Replicas)
	}
}

func TestDesiredStatefulSetServiceName(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	if sts.Spec.ServiceName != "demo-headless" {
		t.Errorf("serviceName = %q, want demo-headless", sts.Spec.ServiceName)
	}
}

func TestDesiredStatefulSetSelector(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	if sts.Spec.Selector == nil {
		t.Fatal("no selector")
	}
	want := map[string]string{
		"app.kubernetes.io/name":     "monedb",
		"app.kubernetes.io/instance": "demo",
	}
	if !maps.Equal(sts.Spec.Selector.MatchLabels, want) {
		t.Errorf("selector = %v, want %v", sts.Spec.Selector.MatchLabels, want)
	}
	// A StatefulSet whose selector does not match its own pods is refused.
	if !containsAll(sts.Spec.Template.Labels, sts.Spec.Selector.MatchLabels) {
		t.Errorf("the pod labels %v do not match the selector %v",
			sts.Spec.Template.Labels, sts.Spec.Selector.MatchLabels)
	}
}

// The Service of the cluster sends the clients to the pods that it selects: the
// pods of the StatefulSet must be those.
func TestDesiredStatefulSetPodsAreSelectedByTheService(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	podLabels := newDesiredStatefulSet(t, cluster).Spec.Template.Labels
	selector := newDesiredService(t, cluster).Spec.Selector
	if !containsAll(podLabels, selector) {
		t.Errorf("pod labels %v do not match the selector %v of the Service", podLabels, selector)
	}
}

func TestDesiredStatefulSetContainerImage(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	cluster.Spec.Image = "me/monedb:1.2.3"
	c := monedbContainer(t, newDesiredStatefulSet(t, cluster))
	if c.Image != "me/monedb:1.2.3" {
		t.Errorf("image = %q, want me/monedb:1.2.3", c.Image)
	}
}

func TestDesiredStatefulSetContainerPorts(t *testing.T) {
	c := monedbContainer(t, newDesiredStatefulSet(t, sampleCluster("demo", "prod")))
	got := map[string]int32{}
	for _, p := range c.Ports {
		got[p.Name] = p.ContainerPort
	}
	want := map[string]int32{"monedb": 5433, "probes": 8080}
	if !maps.Equal(got, want) {
		t.Errorf("ports = %v, want %v", got, want)
	}
}

func TestDesiredStatefulSetEnvironmentComesFromTheConfigMap(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	c := monedbContainer(t, newDesiredStatefulSet(t, cluster))
	if len(c.EnvFrom) != 1 || c.EnvFrom[0].ConfigMapRef == nil {
		t.Fatalf("envFrom = %v, want one ConfigMap", c.EnvFrom)
	}
	if got, want := c.EnvFrom[0].ConfigMapRef.Name, desiredConfigMap(cluster).Name; got != want {
		t.Errorf("envFrom ConfigMap = %q, want %q (the ConfigMap of the cluster)", got, want)
	}
}

func TestDesiredStatefulSetResources(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	cluster.Spec.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
	}
	c := monedbContainer(t, newDesiredStatefulSet(t, cluster))
	if !equality.Semantic.DeepEqual(c.Resources, cluster.Spec.Resources) {
		t.Errorf("resources = %v, want %v", c.Resources, cluster.Spec.Resources)
	}
}

func TestDesiredStatefulSetProbes(t *testing.T) {
	c := monedbContainer(t, newDesiredStatefulSet(t, sampleCluster("demo", "prod")))
	check := func(name string, p *corev1.Probe, path string) {
		t.Helper()
		if p == nil || p.HTTPGet == nil {
			t.Errorf("%s probe: want an HTTP probe, got %v", name, p)
			return
		}
		if p.HTTPGet.Path != path {
			t.Errorf("%s probe path = %q, want %q", name, p.HTTPGet.Path, path)
		}
		if p.HTTPGet.Port != intstr.FromString("probes") {
			t.Errorf("%s probe port = %v, want the port named probes", name, p.HTTPGet.Port)
		}
	}
	check("liveness", c.LivenessProbe, "/healthz")
	check("readiness", c.ReadinessProbe, "/readyz")
}

func TestDesiredStatefulSetMountsTheDataVolume(t *testing.T) {
	c := monedbContainer(t, newDesiredStatefulSet(t, sampleCluster("demo", "prod")))
	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].Name != "data" || c.VolumeMounts[0].MountPath != "/var/lib/monedb" {
		t.Errorf("volume mounts = %v, want data on /var/lib/monedb", c.VolumeMounts)
	}
}

func TestDesiredStatefulSetRunsAsTheUserOfTheImage(t *testing.T) {
	sc := newDesiredStatefulSet(t, sampleCluster("demo", "prod")).Spec.Template.Spec.SecurityContext
	if sc == nil {
		t.Fatal("no pod security context")
	}
	if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
		t.Errorf("runAsNonRoot = %v, want true", sc.RunAsNonRoot)
	}
	if sc.RunAsUser == nil || *sc.RunAsUser != 65532 {
		t.Errorf("runAsUser = %v, want 65532", sc.RunAsUser)
	}
	if sc.FSGroup == nil || *sc.FSGroup != 65532 {
		t.Errorf("fsGroup = %v, want 65532: without it the user cannot write on the volume", sc.FSGroup)
	}
}

func TestDesiredStatefulSetVolumeClaimTemplate(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	cluster.Spec.Storage.Size = resource.MustParse("5Gi")
	templates := newDesiredStatefulSet(t, cluster).Spec.VolumeClaimTemplates
	if len(templates) != 1 || templates[0].Name != "data" {
		t.Fatalf("volume claim templates = %v, want exactly one, named data", templates)
	}
	spec := templates[0].Spec

	if len(spec.AccessModes) != 1 || spec.AccessModes[0] != corev1.ReadWriteOnce {
		t.Errorf("access modes = %v, want ReadWriteOnce", spec.AccessModes)
	}
	size := spec.Resources.Requests[corev1.ResourceStorage]
	if size.Cmp(resource.MustParse("5Gi")) != 0 {
		t.Errorf("requested storage = %s, want 5Gi", size.String())
	}
}

// nil and "" do not mean the same for a volume claim: nil is the default class
// of the cluster, "" is "no class".
func TestDesiredStatefulSetStorageClass(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	got := newDesiredStatefulSet(t, cluster).Spec.VolumeClaimTemplates[0].Spec.StorageClassName
	if got != nil {
		t.Errorf("storage class = %q, want nil (the default class)", *got)
	}

	cluster.Spec.Storage.StorageClassName = strPtr("fast")
	got = newDesiredStatefulSet(t, cluster).Spec.VolumeClaimTemplates[0].Spec.StorageClassName
	if got == nil || *got != "fast" {
		t.Errorf("storage class = %v, want fast", got)
	}
}

func TestDesiredStatefulSetSharesNothingBetweenCalls(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	first := newDesiredStatefulSet(t, cluster)
	first.Labels["app.kubernetes.io/name"] = "changed"
	first.Spec.Selector.MatchLabels["app.kubernetes.io/name"] = "changed"
	first.Spec.Template.Labels["app.kubernetes.io/name"] = "changed"
	first.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort = 1
	*first.Spec.Replicas = 9

	second := newDesiredStatefulSet(t, cluster)
	c := monedbContainer(t, second)
	if second.Labels["app.kubernetes.io/name"] != "monedb" ||
		second.Spec.Selector.MatchLabels["app.kubernetes.io/name"] != "monedb" ||
		second.Spec.Template.Labels["app.kubernetes.io/name"] != "monedb" ||
		c.Ports[0].ContainerPort == 1 || *second.Spec.Replicas != 1 {
		t.Errorf("a change on one StatefulSet leaked into the next one: %+v", second)
	}
}

// The labels of the StatefulSet and those of its pods are two maps: reconcile
// adds labels to the first one, which must not leak into the pod template (that
// would restart the pods).
func TestDesiredStatefulSetLabelsAreNotSharedWithThePods(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	sts.Labels["team"] = "db"
	if _, leaked := sts.Spec.Template.Labels["team"]; leaked {
		t.Errorf("a label added to the StatefulSet appeared on its pods: %v", sts.Spec.Template.Labels)
	}
	if _, leaked := sts.Spec.Selector.MatchLabels["team"]; leaked {
		t.Errorf("a label added to the StatefulSet appeared in its selector: %v", sts.Spec.Selector.MatchLabels)
	}
}

// The StatefulSet must not point into the memory of the cluster: changing one
// would change the other.
func TestDesiredStatefulSetDoesNotShareMemoryWithTheCluster(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	cluster.Spec.Resources = corev1.ResourceRequirements{
		Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
	}
	sts := newDesiredStatefulSet(t, cluster)
	monedbContainer(t, sts).Resources.Limits[corev1.ResourceMemory] = resource.MustParse("1Gi")

	got := cluster.Spec.Resources.Limits[corev1.ResourceMemory]
	if got.Cmp(resource.MustParse("512Mi")) != 0 {
		t.Errorf("the limits of the cluster changed: %s", got.String())
	}
}

func TestDesiredStatefulSetDoesNotChangeTheCluster(t *testing.T) {
	cluster := sampleCluster("demo", "prod")
	before := cluster.DeepCopy()
	newDesiredStatefulSet(t, cluster)

	if !equality.Semantic.DeepEqual(cluster, before) {
		t.Errorf("the cluster changed: %+v", cluster)
	}
}

func TestDesiredStatefulSetHasNoOwnerYet(t *testing.T) {
	sts := newDesiredStatefulSet(t, sampleCluster("demo", "prod"))
	if len(sts.OwnerReferences) != 0 {
		t.Errorf("owner references = %v, want none: reconcileStatefulSet adds it", sts.OwnerReferences)
	}
}
