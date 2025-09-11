package v1alpha1

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func (r *RedisCluster) SetupWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr).
		For(r).
		Complete()
}

// +kubebuilder:webhook:path=/mutate-failover-sirain-github-io-v1alpha1-rediscluster,mutating=true,failurePolicy=fail,sideEffects=None,groups=failover.sirain.github.io,resources=redisclusters,verbs=create;update,versions=v1alpha1,name=mrediscluster.kb.io,admissionReviewVersions=v1
// +kubebuilder:webhook:path=/validate-failover-sirain-github-io-v1alpha1-rediscluster,mutating=false,failurePolicy=fail,sideEffects=None,groups=failover.sirain.github.io,resources=redisclusters,verbs=create;update,versions=v1alpha1,name=vrediscluster.kb.io,admissionReviewVersions=v1

func (r *RedisCluster) Default() {
	if r.Spec.Namespace == "" {
		r.Spec.Namespace = "prod"
	}
	if r.Spec.DesiredMastersPerNode == 0 {
		r.Spec.DesiredMastersPerNode = 1
	}
	if r.Spec.RedisConnection.Port == 0 {
		r.Spec.RedisConnection.Port = 6379
	}
}

func (r *RedisCluster) ValidateCreate() (admission.Warnings, error) {
	return r.validateRedisCluster(nil)
}

func (r *RedisCluster) ValidateUpdate(old runtime.Object) (admission.Warnings, error) {
	return r.validateRedisCluster(old.(*RedisCluster))
}

func (r *RedisCluster) ValidateDelete() (admission.Warnings, error) {
	return nil, nil
}

func (r *RedisCluster) validateRedisCluster(old *RedisCluster) (admission.Warnings, error) {
	var warnings admission.Warnings

	if r.Spec.Replicas < 1 {
		return warnings, fmt.Errorf("spec.replicas must be at least 1, got %d", r.Spec.Replicas)
	}
	if r.Spec.StatefulSetName == "" {
		return warnings, fmt.Errorf("spec.statefulSetName cannot be empty")
	}
	if r.Spec.Namespace == "" {
		return warnings, fmt.Errorf("spec.namespace cannot be empty")
	}
	if r.Spec.RedisConnection.ServiceName == "" {
		return warnings, fmt.Errorf("spec.redisConnection.serviceName cannot be empty")
	}
	if r.Spec.RedisConnection.Port <= 0 || r.Spec.RedisConnection.Port > 65535 {
		return warnings, fmt.Errorf("spec.redisConnection.port must be between 1 and 65535, got %d", r.Spec.RedisConnection.Port)
	}
	if r.Spec.RedisConnection.Password == "" {
		warnings = append(warnings, "spec.redisConnection.password is empty, consider setting a secure password")
	}
	if len(r.Spec.InitialMasterNodeMap) == 0 {
		return warnings, fmt.Errorf("spec.initialMasterNodeMap cannot be empty")
	}
	for podName := range r.Spec.InitialMasterNodeMap {
		if !strings.HasPrefix(podName, r.Spec.StatefulSetName+"-") {
			return warnings, fmt.Errorf("invalid pod name %s in initialMasterNodeMap, must start with %s-", podName, r.Spec.StatefulSetName)
		}
		indexStr := strings.TrimPrefix(podName, r.Spec.StatefulSetName+"-")
		var index int
		if _, err := fmt.Sscanf(indexStr, "%d", &index); err != nil || index < 0 || index >= int(r.Spec.Replicas) {
			return warnings, fmt.Errorf("invalid pod index in %s, must be between 0 and %d", podName, r.Spec.Replicas-1)
		}
	}
	masterNodes := make(map[string]bool)
	for _, masterName := range r.Spec.InitialMasterNodeMap {
		if masterName == "" {
			return warnings, fmt.Errorf("master node name in initialMasterNodeMap cannot be empty")
		}
		if masterNodes[masterName] {
			return warnings, fmt.Errorf("duplicate master node name %s in initialMasterNodeMap", masterName)
		}
		masterNodes[masterName] = true
	}
	if r.Spec.DesiredMastersPerNode < 1 {
		return warnings, fmt.Errorf("spec.desiredMastersPerNode must be at least 1, got %d", r.Spec.DesiredMastersPerNode)
	}
	if int32(len(r.Spec.InitialMasterNodeMap)) > r.Spec.Replicas {
		return warnings, fmt.Errorf("initialMasterNodeMap size (%d) exceeds replicas (%d)", len(r.Spec.InitialMasterNodeMap), r.Spec.Replicas)
	}
	if r.Spec.DesiredMastersPerNode > 1 {
		warnings = append(warnings, "desiredMastersPerNode > 1 may lead to multiple masters on the same node, ensure proper scheduling")
	}
	if old != nil {
		for oldPodName, oldMasterName := range old.Spec.InitialMasterNodeMap {
			newMasterName, exists := r.Spec.InitialMasterNodeMap[oldPodName]
			if !exists || newMasterName != oldMasterName {
				return warnings, fmt.Errorf("initialMasterNodeMap cannot be modified: %s changed from %s to %s", oldPodName, oldMasterName, newMasterName)
			}
		}
		for newPodName := range r.Spec.InitialMasterNodeMap {
			if _, exists := old.Spec.InitialMasterNodeMap[newPodName]; !exists {
				return warnings, fmt.Errorf("initialMasterNodeMap cannot be modified: new pod %s added", newPodName)
			}
		}
	}
	return warnings, nil
}
