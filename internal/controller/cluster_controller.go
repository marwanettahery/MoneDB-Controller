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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	dbv1alpha1 "github.com/marwanettahery/MoneDB-Controller/api/v1alpha1"
)

// ClusterReconciler reconciles a Cluster object
type ClusterReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=db.monedb.io,resources=clusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=db.monedb.io,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=db.monedb.io,resources=clusters/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create;update

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the Cluster object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/reconcile
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := logf.FromContext(ctx)
	logger.Info("reconcile called")
	cluster := dbv1alpha1.Cluster{}
	if err := r.Get(ctx, req.NamespacedName, &cluster); err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("cluster deleted")
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if err := r.reconcileConfigMap(ctx, &cluster); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileService(ctx, &cluster); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileStatefulSet(ctx, &cluster); err != nil {
		return ctrl.Result{}, err
	}
	// Last: the status describes what the steps above have just done.
	if err := r.reconcileStatus(ctx, &cluster); err != nil {
		return ctrl.Result{}, err
	}
	logger.Info("reconciling", "image", cluster.Spec.Image, "instances", cluster.Spec.Instances)
	return ctrl.Result{}, nil
}

// desiredConfigMap returns the ConfigMap that the cluster must have: the
// configuration that its MoneDB instances read through environment variables.
//
// It only describes the object. It does not call the API server, does not
// create anything and does not change the cluster, so the same cluster always
// gives the same ConfigMap.
//
// The ConfigMap:
//   - is named "<cluster name>-config" and lives in the namespace of the cluster;
//   - has the labels app.kubernetes.io/name=monedb,
//     app.kubernetes.io/instance=<cluster name> and
//     app.kubernetes.io/managed-by=monedb-controller;
//   - has two entries in Data: MONEDB_CLUSTER_NAME (the name of the cluster) and
//     MONEDB_DATA_DIR (/var/lib/monedb).
//
// The owner reference is added in a later step, not here.
func desiredConfigMap(cluster *dbv1alpha1.Cluster) *corev1.ConfigMap {
	cm := &corev1.ConfigMap{}
	cm.Name = cluster.Name + "-config"
	cm.Labels = map[string]string{
		"app.kubernetes.io/name":       "monedb",
		"app.kubernetes.io/instance":   cluster.Name,
		"app.kubernetes.io/managed-by": "monedb-controller",
	}
	cm.Data = map[string]string{
		"MONEDB_CLUSTER_NAME": cluster.Name,
		"MONEDB_DATA_DIR":     "/var/lib/monedb",
	}
	cm.Namespace = cluster.Namespace
	return cm
}

// reconcileConfigMap makes the ConfigMap of the cluster exist and match
// desiredConfigMap. It creates the ConfigMap when it is missing and updates it
// when it differs. It is idempotent: when nothing differs, it writes nothing.
//
// The ConfigMap is owned by the cluster (a controller owner reference, see
// controllerutil.SetControllerReference), so that Kubernetes deletes it when
// the cluster is deleted. Calling it with a ConfigMap that is already
// controlled by another owner is an error.
//
// On an existing ConfigMap:
//   - Data is replaced as a whole: a key that is no longer desired is removed;
//   - the desired labels are added or corrected, but the labels and the
//     annotations set by someone else are kept.
//

func (r *ClusterReconciler) reconcileConfigMap(ctx context.Context, cluster *dbv1alpha1.Cluster) error {
	desiredCm := desiredConfigMap(cluster)
	if err := controllerutil.SetControllerReference(cluster, desiredCm, r.Scheme); err != nil {
		return err
	}

	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(desiredCm), cm); err != nil {
		if apierrors.IsNotFound(err) {
			if err := r.Create(ctx, desiredCm); err != nil {
				return err
			}
			return nil
		}
		return err
	}
	if !maps.Equal(desiredCm.Data, cm.Data) ||
		!containsAll(cm.Labels, desiredCm.Labels) ||
		!metav1.IsControlledBy(cm, cluster) {
		cm.Data = desiredCm.Data
		if cm.Labels == nil {
			cm.Labels = map[string]string{}
		}
		maps.Copy(cm.Labels, desiredCm.Labels)
		if err := controllerutil.SetControllerReference(cluster, cm, r.Scheme); err != nil {
			return err
		}
		if err := r.Update(ctx, cm); err != nil {
			return err
		}
	}
	return nil
}

// containsAll reports whether have holds every key of want with the same value.
// Keys of have that are not in want are ignored: they belong to someone else.
func containsAll(have, want map[string]string) bool {
	for k, v := range want {
		if got, ok := have[k]; !ok || got != v {
			return false
		}
	}
	return true
}

// SetupWithManager sets up the controller with the Manager.
func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&dbv1alpha1.Cluster{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.Service{}).
		Owns(&appsv1.StatefulSet{}).
		Named("cluster").
		Complete(r)
}
