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

package v1alpha1

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// RedisClusterSpec defines the desired state of RedisCluster
type RedisClusterSpec struct {
	// StatefulSetName is the name of the Redis StatefulSet
	StatefulSetName string `json:"statefulSetName"`
	// Namespace for the StatefulSet
	Namespace string `json:"namespace"`
	// Replicas is the number of Redis pods (e.g., 6 for 3 masters + 3 slaves)
	Replicas int32 `json:"replicas"`
	// DesiredMastersPerNode: Target number of masters per node (e.g., 1)
	DesiredMastersPerNode int32 `json:"desiredMastersPerNode"`
	// InitialMasterNodeMap: Map of pod names to their initial nodes (e.g., redis-cluster-prod-0: master1)
	InitialMasterNodeMap map[string]string `json:"initialMasterNodeMap"`
	// RedisConnection: Connection details for Redis
	RedisConnection RedisConnection `json:"redisConnection"`
}

// RedisConnection defines connection parameters for Redis
type RedisConnection struct {
	// ServiceName: Kubernetes Service name for Redis (e.g., redis-cluster-prod-headless)
	ServiceName string `json:"serviceName"`
	// Port: Redis port (default 6379)
	Port int32 `json:"port"`
	// Password: Redis auth password
	Password string `json:"password"`
}

// RedisClusterStatus defines the observed state of RedisCluster
type RedisClusterStatus struct {
	// MastersDistribution: Map of node to number of masters
	MastersDistribution map[string]int32 `json:"mastersDistribution,omitempty"`
	// CurrentMasters: List of current master pod names
	CurrentMasters []string `json:"currentMasters,omitempty"`
	// Balanced: Whether the master distribution is even and initial masters are correct
	Balanced bool `json:"balanced"`
	// LastBalancedTime: Timestamp of last successful balance
	LastBalancedTime *metav1.Time `json:"lastBalancedTime,omitempty"`
	// Conditions: Status conditions (e.g., failover errors)
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// Validate ensures InitialMasterNodeMap has at most one master per node
func (r *RedisCluster) Validate() error {
	nodeToMaster := make(map[string]string)
	for pod, node := range r.Spec.InitialMasterNodeMap {
		if existingPod, exists := nodeToMaster[node]; exists {
			return fmt.Errorf("multiple masters assigned to node %s: %s and %s", node, existingPod, pod)
		}
		nodeToMaster[node] = pod
	}
	return nil
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// RedisCluster is the Schema for the redisclusters API
type RedisCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RedisClusterSpec   `json:"spec,omitempty"`
	Status RedisClusterStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
// RedisClusterList contains a list of RedisCluster
type RedisClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RedisCluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(&RedisCluster{}, &RedisClusterList{})
}
