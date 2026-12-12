package agents

import (
	"context"
	"encoding/json"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/runkora/kora/backend/internal/platform/limits"
)

// TenantUsage returns the usage map in the status of the tenant's KoraTenant,
// keyed by limit name. A tenant whose KoraTenant is missing, or whose status
// holds no usage yet, has an empty map. The KoraTenant is named by the tenant id.
func (p *K8sProvisioner) TenantUsage(ctx context.Context, tenantID string) (map[string]limits.Usage, error) {
	obj, err := p.dynamicClient.Resource(koraTenantGVR).Get(ctx, tenantID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) || isNoKindMatchError(err) {
		return map[string]limits.Usage{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get KoraTenant %s: %w", tenantID, err)
	}
	status, _ := obj.Object["status"].(map[string]any)
	raw, ok := status["usage"]
	if !ok {
		return map[string]limits.Usage{}, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode KoraTenant %s usage: %w", tenantID, err)
	}
	usage := map[string]limits.Usage{}
	if err := json.Unmarshal(data, &usage); err != nil {
		return nil, fmt.Errorf("decode KoraTenant %s usage: %w", tenantID, err)
	}
	return usage, nil
}

// PatchTenantUsage merge-patches status.usage on the tenant's KoraTenant: each
// entry of set replaces the entry of its name, and each name in remove is
// deleted. Names in neither stay as they are. The operator never writes the
// usage, so the patch does not contend with its status updates.
func (p *K8sProvisioner) PatchTenantUsage(ctx context.Context, tenantID string, set map[string]limits.Usage, remove []string) error {
	usage := make(map[string]any, len(set)+len(remove))
	for name, u := range set {
		usage[name] = u
	}
	for _, name := range remove {
		usage[name] = nil
	}
	patch, err := json.Marshal(map[string]any{"status": map[string]any{"usage": usage}})
	if err != nil {
		return fmt.Errorf("encode KoraTenant %s usage patch: %w", tenantID, err)
	}
	if _, err := p.dynamicClient.Resource(koraTenantGVR).Patch(ctx, tenantID, types.MergePatchType, patch, metav1.PatchOptions{}, "status"); err != nil {
		return fmt.Errorf("patch KoraTenant %s usage: %w", tenantID, err)
	}
	return nil
}

// CountLiveSandboxes counts the sandbox pods of the namespace that hold
// capacity, as the concurrent sandbox limit counts them.
func (p *K8sProvisioner) CountLiveSandboxes(ctx context.Context, namespace string) (int64, error) {
	live, _, err := p.liveSandboxPods(ctx, namespace, "")
	return live, err
}
