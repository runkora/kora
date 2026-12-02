package operator

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	ip "github.com/runkora/kora/backend/internal/platform/inferenceproviders/v1alpha1"
	si "github.com/runkora/kora/backend/internal/platform/sandboximages/v1alpha1"
)

// AddToScheme registers the kora CRD types into a runtime.Scheme.
// Call this on the controller-runtime manager's scheme before starting.
func AddToScheme(s *runtime.Scheme) error {
	// Register the concrete CRD types for runkora.io/v1alpha1.
	s.AddKnownTypes(GroupVersion,
		&KoraTenant{},
		&KoraTenantList{},
		&Connection{},
		&ConnectionList{},
		&MCPServer{},
		&MCPServerList{},
		&OAuthClient{},
		&OAuthClientList{},
		&SkillMarketplace{},
		&SkillMarketplaceList{},
		&Integration{},
		&IntegrationList{},
	)

	// Wire up metav1 types (ListOptions, WatchEvent, etc.) to our group version.
	// Without this, the reflector/informer machinery cannot list or watch our CRDs
	// and produces: "v1.ListOptions is not suitable for converting to runkora.io/v1alpha1".
	metav1.AddToGroupVersion(s, GroupVersion)

	return nil
}

// NewScheme returns a runtime.Scheme with the kora types and core Kubernetes
// types registered. Use this in the controller-runtime manager constructor.
func NewScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(s))
	utilruntime.Must(AddToScheme(s))
	utilruntime.Must(ip.AddToScheme(s))
	utilruntime.Must(si.AddToScheme(s))
	utilruntime.Must(dv1.AddToScheme(s))
	return s
}
