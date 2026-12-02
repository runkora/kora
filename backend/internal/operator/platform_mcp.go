package operator

import (
	"context"
	"errors"
	"fmt"
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// platformMCPFieldOwner owns the replicas of the platform MCP servers. The
// chart leaves the field out of their Deployments.
const platformMCPFieldOwner = "kora-operator-platform-mcp"

// scalePlatformServers runs each platform MCP server with its configured
// replicas while an Integration projects an MCPServer at its endpoint, and
// with none otherwise. A Deployment the chart did not render is skipped.
func (a *MCPServerAggregator) scalePlatformServers(ctx context.Context, entries []mcpServerRegistryEntry) error {
	var errs []error
	for _, p := range platformMCPServers {
		used := slices.ContainsFunc(entries, func(e mcpServerRegistryEntry) bool {
			return e.Integration != "" && e.Endpoint == p.Endpoint
		})
		var replicas int32
		if used {
			replicas = p.Replicas
		}
		deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: systemNamespace, Name: p.Deployment}}
		patch := client.RawPatch(types.MergePatchType, fmt.Appendf(nil, `{"spec":{"replicas":%d}}`, replicas))
		err := a.client.Patch(ctx, deploy, patch, client.FieldOwner(platformMCPFieldOwner))
		if err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("scale Deployment %s/%s: %w", systemNamespace, p.Deployment, err))
		}
	}
	return errors.Join(errs...)
}
