/*
Copyright 2025.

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
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	failoverv1alpha1 "github.com/SiRain/redis-failover-operator/api/v1alpha1"
)

// RedisClusterReconciler reconciles a RedisCluster object
type RedisClusterReconciler struct {
	client.Client
	Scheme     *runtime.Scheme
	RESTConfig *rest.Config // Added RESTConfig field
}

// redisNode represents a Redis node in the cluster
type redisNode struct {
	ID      string
	PodName string
	IP      string
	Role    string
}

//+kubebuilder:rbac:groups=failover.sirain.github.io,resources=redisclusters,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=failover.sirain.github.io,resources=redisclusters/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=failover.sirain.github.io,resources=redisclusters/finalizers,verbs=update
//+kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch
//+kubebuilder:rbac:groups=core,resources=pods,verbs=get;list;watch
//+kubebuilder:rbac:groups=core,resources=pods/exec,verbs=create

// Reconcile is the main reconciliation loop
func (r *RedisClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx)

	// Fetch RedisCluster instance
	var redisCluster failoverv1alpha1.RedisCluster
	if err := r.Get(ctx, req.NamespacedName, &redisCluster); err != nil {
		if errors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		log.Error(err, "Unable to fetch RedisCluster")
		return ctrl.Result{}, err
	}

	// Validate InitialMasterNodeMap
	if err := redisCluster.Validate(); err != nil {
		log.Error(err, "Invalid InitialMasterNodeMap")
		condition := metav1.Condition{
			Type:    "InvalidConfiguration",
			Status:  metav1.ConditionTrue,
			Reason:  "InvalidInitialMasterNodeMap",
			Message: err.Error(),
		}
		redisCluster.Status.Conditions = append(redisCluster.Status.Conditions, condition)
		if err := r.Status().Update(ctx, &redisCluster); err != nil {
			log.Error(err, "Unable to update RedisCluster status")
		}
		return ctrl.Result{}, err
	}

	// Get StatefulSet
	var sts appsv1.StatefulSet
	stsName := types.NamespacedName{Name: redisCluster.Spec.StatefulSetName, Namespace: redisCluster.Spec.Namespace}
	if err := r.Get(ctx, stsName, &sts); err != nil {
		log.Error(err, "Unable to fetch StatefulSet", "name", stsName)
		return ctrl.Result{}, err
	}

	// Query Redis pods
	podList := &corev1.PodList{}
	if err := r.List(ctx, podList, client.InNamespace(redisCluster.Spec.Namespace),
		client.MatchingLabels{"app.kubernetes.io/name": "redis-cluster"}); err != nil {
		log.Error(err, "Unable to list Pods")
		return ctrl.Result{}, err
	}

	// Map pods to nodes and IPs
	podNodeMap := make(map[string]string) // pod -> node
	podIPMap := make(map[string]string)   // pod -> IP
	for _, pod := range podList.Items {
		if pod.Spec.NodeName != "" && pod.Status.PodIP != "" {
			podNodeMap[pod.Name] = pod.Spec.NodeName
			podIPMap[pod.Name] = pod.Status.PodIP
		}
	}

	// Initialize Redis client
	redisClient := redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%d", redisCluster.Spec.RedisConnection.ServiceName, redisCluster.Spec.RedisConnection.Port),
		Password: redisCluster.Spec.RedisConnection.Password,
	})
	defer redisClient.Close()

	// Get cluster nodes
	nodes, err := redisClient.ClusterNodes(ctx).Result()
	if err != nil {
		log.Error(err, "Failed to get cluster nodes")
		return ctrl.Result{RequeueAfter: 30 * time.Second}, err
	}

	nodeMap := make(map[string]redisNode)
	currentMasters := []string{}
	for _, line := range strings.Split(nodes, "\n") {
		parts := strings.Fields(line)
		if len(parts) < 8 {
			continue
		}
		nodeID, addr, role := parts[0], parts[1], parts[2]
		ip := addr[:strings.Index(addr, ":")]
		var podName string
		for pName, pIP := range podIPMap {
			if pIP == ip {
				podName = pName
				break
			}
		}
		if podName == "" {
			log.Error(nil, "Could not map IP to pod", "ip", ip)
			continue
		}
		nodeMap[podName] = redisNode{ID: nodeID, PodName: podName, IP: ip, Role: role}
		if strings.Contains(role, "master") {
			currentMasters = append(currentMasters, podName)
		}
	}

	// Map masters to nodes
	mastersOnNodes := make(map[string][]string) // node -> list of master pod names
	for _, pod := range currentMasters {
		if node, exists := podNodeMap[pod]; exists {
			mastersOnNodes[node] = append(mastersOnNodes[node], pod)
		}
	}

	// Convert to status format
	mastersDistribution := make(map[string]int32)
	for node, masters := range mastersOnNodes {
		mastersDistribution[node] = int32(len(masters))
	}

	// Check if balanced and initial masters are correct
	balanced := true
	for node, count := range mastersDistribution {
		if count > redisCluster.Spec.DesiredMastersPerNode {
			balanced = false
			log.Info("Unbalanced master distribution", "node", node, "masters", count)
			break
		}
	}
	mastersCorrect := true
	for initialMaster, expectedNode := range redisCluster.Spec.InitialMasterNodeMap {
		if node, exists := nodeMap[initialMaster]; !exists || !strings.Contains(node.Role, "master") {
			mastersCorrect = false
			log.Info("Initial master is not a master", "pod", initialMaster)
			break
		}
		if currentNode, exists := podNodeMap[initialMaster]; exists && currentNode != expectedNode {
			mastersCorrect = false
			log.Info("Initial master is on wrong node", "pod", initialMaster, "currentNode", currentNode, "expectedNode", expectedNode)
			break
		}
	}

	// Update status
	redisCluster.Status.MastersDistribution = mastersDistribution
	redisCluster.Status.CurrentMasters = currentMasters
	redisCluster.Status.Balanced = balanced && mastersCorrect
	if redisCluster.Status.Balanced {
		now := metav1.Now()
		redisCluster.Status.LastBalancedTime = &now
	}
	if err := r.Status().Update(ctx, &redisCluster); err != nil {
		log.Error(err, "Unable to update RedisCluster status")
		return ctrl.Result{}, err
	}

	// If unbalanced or masters incorrect, perform failover
	if !balanced || !mastersCorrect {
		if err := r.performFailover(ctx, &redisCluster, mastersOnNodes, podNodeMap, nodeMap); err != nil {
			log.Error(err, "Failed to perform failover")
			condition := metav1.Condition{
				Type:    "FailoverFailed",
				Status:  metav1.ConditionTrue,
				Reason:  "FailoverError",
				Message: err.Error(),
			}
			redisCluster.Status.Conditions = append(redisCluster.Status.Conditions, condition)
			if err := r.Status().Update(ctx, &redisCluster); err != nil {
				log.Error(err, "Unable to update RedisCluster status")
			}
			return ctrl.Result{RequeueAfter: 30 * time.Second}, err
		}
		log.Info("Initiated failover to restore initial masters and balance distribution")
	}

	return ctrl.Result{}, nil
}

// performFailover restores initial masters and balances distribution
func (r *RedisClusterReconciler) performFailover(ctx context.Context, rc *failoverv1alpha1.RedisCluster, mastersOnNodes map[string][]string, podNodeMap map[string]string, nodeMap map[string]redisNode) error {
	log := log.FromContext(ctx)

	// Restore initial masters that are currently slaves or on wrong nodes
	for initialMaster, expectedNode := range rc.Spec.InitialMasterNodeMap {
		if node, exists := nodeMap[initialMaster]; exists && (strings.Contains(node.Role, "slave") || podNodeMap[initialMaster] != expectedNode) {
			// Find a current master to demote (preferably on a node with multiple masters)
			var targetMaster redisNode
			for _, masters := range mastersOnNodes {
				if len(masters) > int(rc.Spec.DesiredMastersPerNode) {
					for _, masterPod := range masters {
						if mNode, mExists := nodeMap[masterPod]; mExists && strings.Contains(mNode.Role, "master") && rc.Spec.InitialMasterNodeMap[masterPod] == "" {
							targetMaster = mNode
							break
						}
					}
					if targetMaster.ID != "" {
						break
					}
				}
			}
			if targetMaster.ID == "" {
				// Fallback: find any non-initial master
				for _, mNode := range nodeMap {
					if strings.Contains(mNode.Role, "master") && rc.Spec.InitialMasterNodeMap[mNode.PodName] == "" {
						targetMaster = mNode
						break
					}
				}
			}
			if targetMaster.ID == "" {
				return fmt.Errorf("no suitable master found to demote for restoring %s", initialMaster)
			}

			// Execute CLUSTER FAILOVER on the initial master (slave)
			slaveClient := redis.NewClient(&redis.Options{
				Addr:     fmt.Sprintf("%s.%s:%d", initialMaster, rc.Spec.RedisConnection.ServiceName, rc.Spec.RedisConnection.Port),
				Password: rc.Spec.RedisConnection.Password,
			})
			defer slaveClient.Close()

			log.Info("Executing CLUSTER FAILOVER to restore initial master", "slave", initialMaster, "currentMaster", targetMaster.PodName)
			if err := slaveClient.ClusterFailover(ctx).Err(); err != nil {
				return fmt.Errorf("failed to execute CLUSTER FAILOVER on %s: %w", initialMaster, err)
			}
		}
	}

	// Balance any remaining uneven distribution
	for node, masters := range mastersOnNodes {
		if len(masters) <= int(rc.Spec.DesiredMastersPerNode) {
			continue
		}
		// Select a master to demote
		var masterToDemote string
		for _, masterPod := range masters {
			if rc.Spec.InitialMasterNodeMap[masterPod] == "" {
				masterToDemote = masterPod
				break
			}
		}
		if masterToDemote == "" {
			masterToDemote = masters[0] // Fallback
		}

		// Find a slave on a different node with no or fewer masters
		var targetSlave redisNode
		for _, n := range nodeMap {
			if strings.Contains(n.Role, "slave") && podNodeMap[n.PodName] != node && (len(mastersOnNodes[podNodeMap[n.PodName]]) == 0 || len(mastersOnNodes[podNodeMap[n.PodName]]) < int(rc.Spec.DesiredMastersPerNode)) {
				targetSlave = n
				break
			}
		}
		if targetSlave.ID == "" {
			return fmt.Errorf("no suitable slave found for failover from %s", masterToDemote)
		}

		// Execute CLUSTER FAILOVER on the slave
		slaveClient := redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("%s.%s:%d", targetSlave.PodName, rc.Spec.RedisConnection.ServiceName, rc.Spec.RedisConnection.Port),
			Password: rc.Spec.RedisConnection.Password,
		})
		defer slaveClient.Close()

		log.Info("Executing CLUSTER FAILOVER to balance masters", "master", masterToDemote, "slave", targetSlave.PodName)
		if err := slaveClient.ClusterFailover(ctx).Err(); err != nil {
			return fmt.Errorf("failed to execute CLUSTER FAILOVER on %s: %w", targetSlave.PodName, err)
		}
	}

	return nil
}

// SetupWithManager sets up the controller with the Manager
func (r *RedisClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.RESTConfig = mgr.GetConfig()
	return ctrl.NewControllerManagedBy(mgr).
		For(&failoverv1alpha1.RedisCluster{}).
		Owns(&appsv1.StatefulSet{}).
		Complete(r)
}
