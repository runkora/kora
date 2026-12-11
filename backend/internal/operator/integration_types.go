package operator

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

// Integration connects the tenant whose namespace holds it to one GitHub
// organization, one Slack workspace, one Plane workspace, one GitLab group or
// one Atlassian Cloud site. The operator projects it into a
// TriggerSource, a Connection and an MCPServer of the same name.
//
// See docs/adr/2026-12-01-integrations-contract-and-projection.md.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=kint
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=`.spec.provider`
// +kubebuilder:printcolumn:name="Accepted",type=string,JSONPath=`.status.conditions[?(@.type=="Accepted")].status`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Fault",type=string,JSONPath=`.status.fault.kind`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 52",message="metadata.name must be a DNS label of at most 52 characters."
// +kubebuilder:object:generate=true
type Integration struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +required
	Spec   IntegrationSpec   `json:"spec,omitempty"`
	Status IntegrationStatus `json:"status,omitempty"`
}

// IntegrationSpec declares the outside account and the Secrets that hold its
// credentials. Every Secret reference names a Secret in this namespace that
// carries the label runkora.io/trigger-source=true.
//
// +kubebuilder:validation:XValidation:rule="self.provider == oldSelf.provider",message="provider is immutable."
// +kubebuilder:validation:XValidation:rule="has(self.github) == (self.provider == 'github')",message="set spec.github for the github provider and for no other."
// +kubebuilder:validation:XValidation:rule="has(self.slack) == (self.provider == 'slack')",message="set spec.slack for the slack provider and for no other."
// +kubebuilder:validation:XValidation:rule="has(self.plane) == (self.provider == 'plane')",message="set spec.plane for the plane provider and for no other."
// +kubebuilder:validation:XValidation:rule="has(self.gitlab) == (self.provider == 'gitlab')",message="set spec.gitlab for the gitlab provider and for no other."
// +kubebuilder:validation:XValidation:rule="has(self.atlassian) == (self.provider == 'atlassian')",message="set spec.atlassian for the atlassian provider and for no other."
// +kubebuilder:object:generate=true
type IntegrationSpec struct {
	// +kubebuilder:validation:Enum=github;slack;plane;gitlab;atlassian
	Provider string `json:"provider"`
	// DisplayName is the account label the console shows. It defaults to
	// github.owner, plane.workspaceSlug, gitlab.group or atlassian.site, and a
	// Slack integration requires it.
	// +kubebuilder:validation:MaxLength=128
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +optional
	GitHub *IntegrationGitHub `json:"github,omitempty"`
	// +optional
	Slack *IntegrationSlack `json:"slack,omitempty"`
	// +optional
	Plane *IntegrationPlane `json:"plane,omitempty"`
	// +optional
	GitLab *IntegrationGitLab `json:"gitlab,omitempty"`
	// +optional
	Atlassian *IntegrationAtlassian `json:"atlassian,omitempty"`
	// +optional
	Tools *IntegrationTools `json:"tools,omitempty"`
	// AccountLinking is the sign-in client people link their account with.
	// Omitting it turns account linking off.
	// +optional
	AccountLinking *IntegrationAccountLinking `json:"accountLinking,omitempty"`
	// +optional
	Endpoints IntegrationEndpoints `json:"endpoints,omitempty"`
	// Feedback writes the state of the runs a delivery started back to the
	// item the event came from.
	// +optional
	Feedback *IntegrationFeedback `json:"feedback,omitempty"`
}

// IntegrationFeedback switches feedback for every trigger on the integration.
//
// +kubebuilder:object:generate=true
type IntegrationFeedback struct {
	// Enabled false writes nothing back to the outside system.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// IntegrationGitHub is a GitHub App installation on one organization or user.
//
// +kubebuilder:object:generate=true
type IntegrationGitHub struct {
	// +kubebuilder:validation:MinLength=1
	AppID string `json:"appId"`
	// +kubebuilder:validation:Minimum=1
	InstallationID int64 `json:"installationId"`
	// +kubebuilder:validation:MinLength=1
	Owner            string           `json:"owner"`
	PrivateKeyRef    dv1.SecretKeyRef `json:"privateKeyRef"`
	WebhookSecretRef dv1.SecretKeyRef `json:"webhookSecretRef"`
	// Permissions is the ceiling on the installation tokens the connection mints.
	// +optional
	Permissions map[string]string `json:"permissions,omitempty"`
}

// IntegrationSlack is a Slack app installed in one workspace.
//
// +kubebuilder:object:generate=true
type IntegrationSlack struct {
	// +kubebuilder:validation:MinLength=1
	TeamID           string           `json:"teamId"`
	SigningSecretRef dv1.SecretKeyRef `json:"signingSecretRef"`
	// BotTokenRef is required when accountLinking.emailMatching is true.
	// +optional
	BotTokenRef *dv1.SecretKeyRef `json:"botTokenRef,omitempty"`
}

// IntegrationPlane is one Plane workspace, reached with a workspace API token.
//
// +kubebuilder:object:generate=true
type IntegrationPlane struct {
	// WorkspaceSlug is the workspace's slug in its Plane URLs.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=48
	WorkspaceSlug string `json:"workspaceSlug"`
	// APITokenRef is the workspace API token. Agents, the tool gateway and
	// identity call Plane with it.
	APITokenRef dv1.SecretKeyRef `json:"apiTokenRef"`
	// WebhookSecretRef is the secret Plane shows for the workspace webhook.
	WebhookSecretRef dv1.SecretKeyRef `json:"webhookSecretRef"`
}

// IntegrationGitLab is one GitLab group, reached with a group service
// account's personal access token: fine-grained, or legacy with the mcp scope.
//
// +kubebuilder:object:generate=true
type IntegrationGitLab struct {
	// Group is the group's full path, such as example-org/platform.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	Group string `json:"group"`
	// TokenRef is the service account's token. Agents, git, the tool gateway
	// and identity call GitLab with it.
	TokenRef dv1.SecretKeyRef `json:"tokenRef"`
	// WebhookSecretRef is the webhooks' Standard Webhooks signing token (whsec_).
	WebhookSecretRef dv1.SecretKeyRef `json:"webhookSecretRef"`
	// MCPToolsets replaces the MCP server's default toolsets
	// (core, merge_requests, work_items, repository, ci).
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=64
	// +optional
	MCPToolsets []string `json:"mcpToolsets,omitempty"`
}

// IntegrationAtlassian is one Atlassian Cloud site, reached with a service
// account's API key.
//
// +kubebuilder:object:generate=true
type IntegrationAtlassian struct {
	// Site is the site's host, such as example-org.atlassian.net.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Site string `json:"site"`
	// CloudID is the site's cloud id, a lower-case UUID.
	// +kubebuilder:validation:MinLength=36
	// +kubebuilder:validation:MaxLength=36
	CloudID string `json:"cloudId"`
	// APIKeyRef is the service account's API key. Agents, the tool gateway
	// and identity call Atlassian with it.
	APIKeyRef dv1.SecretKeyRef `json:"apiKeyRef"`
	// WebhookSecretRef is the secret set on the site's Jira admin webhooks.
	WebhookSecretRef dv1.SecretKeyRef `json:"webhookSecretRef"`
}

// IntegrationTools configures the projected MCPServer.
//
// +kubebuilder:object:generate=true
type IntegrationTools struct {
	// Enabled false projects no MCPServer.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
	// Auth is the static credential the tool gateway sends to the MCP server.
	// It takes headers. The operator sets auth.connection itself.
	// +kubebuilder:validation:XValidation:rule="!has(self.connection) && has(self.headers)",message="spec.tools.auth takes headers and no connection."
	// +optional
	Auth *MCPServerAuth `json:"auth,omitempty"`
}

// IntegrationAccountLinking is the OAuth client of the outside system's sign-in.
//
// +kubebuilder:object:generate=true
type IntegrationAccountLinking struct {
	// +kubebuilder:validation:MinLength=1
	ClientID        string           `json:"clientId"`
	ClientSecretRef dv1.SecretKeyRef `json:"clientSecretRef"`
	// EmailMatching matches an unlinked sender by verified email.
	// +optional
	EmailMatching bool `json:"emailMatching,omitempty"`
}

// IntegrationEndpoints overrides the outside system's endpoints for
// self-hosted, enterprise and data-residency installs. Each is an https URL
// to a public host name, or a URL to a Service in this namespace.
//
// +kubebuilder:object:generate=true
type IntegrationEndpoints struct {
	// +optional
	API string `json:"api,omitempty"`
	// +optional
	OAuthAuthorize string `json:"oauthAuthorize,omitempty"`
	// +optional
	OAuthToken string `json:"oauthToken,omitempty"`
	// +optional
	MCP string `json:"mcp,omitempty"`
}

// IntegrationStatus is what the operator reports after projecting the children.
//
// +kubebuilder:object:generate=true
type IntegrationStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// WebhookPath is the ingest path to configure in the outside system.
	// +optional
	WebhookPath string `json:"webhookPath,omitempty"`
	// +optional
	Children IntegrationChildren `json:"children,omitempty"`
	// EndpointPins maps each Service host in spec.endpoints to the ClusterIP
	// the operator verified. A caller reaches that host at this address only.
	// +optional
	EndpointPins map[string]string `json:"endpointPins,omitempty"`
	// Fault is the one problem the console shows. It is unset on a working integration.
	// +optional
	Fault *IntegrationFault `json:"fault,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// IntegrationChildren names the projected resources. An empty name means the
// integration projects no resource of that kind.
//
// +kubebuilder:object:generate=true
type IntegrationChildren struct {
	// +optional
	TriggerSource string `json:"triggerSource,omitempty"`
	// +optional
	Connection string `json:"connection,omitempty"`
	// +optional
	MCPServer string `json:"mcpServer,omitempty"`
}

// IntegrationFault is a problem an admin must act on.
//
// +kubebuilder:object:generate=true
type IntegrationFault struct {
	// Kind is needs_setup, invalid_manifest or out_of_sync.
	Kind string `json:"kind"`
	// Reason is a few words for a table cell.
	Reason string `json:"reason"`
	// Message is one sentence that states the resource and the cause.
	Message string `json:"message"`
}

// IntegrationList is a list of Integration resources.
// +kubebuilder:object:root=true
// +kubebuilder:object:generate=true
type IntegrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Integration `json:"items"`
}
