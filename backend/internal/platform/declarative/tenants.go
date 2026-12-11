// Package declarative holds the contract between the operator and the services
// that own declarative resources: the items the operator applies, the
// endpoints a service serves for them, the refusals of API writes and the
// tenant registry services read for the authoring switch, the tenant budget,
// limits, placement and scheduling weight.
//
// See docs/adr/2026-10-24-declarative-resources.md.
package declarative

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// APIAuthoringDisabled is the registry value that locks a tenant's API writes.
const APIAuthoringDisabled = "Disabled"

// Budget is a tenant budget declared on KoraTenant.
type Budget struct {
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:ExclusiveMinimum=true
	LimitUSD float64 `json:"limitUSD"`
	// +kubebuilder:validation:Enum=weekly;monthly
	// +kubebuilder:default=monthly
	// +optional
	ResetCadence string `json:"resetCadence"`
}

// Events configures a tenant's events. It is declared on KoraTenant.
type Events struct {
	// RetentionDays is how long the tenant's events are kept. The chart value
	// koraEvents.retention.defaultDays applies when it is unset.
	// +kubebuilder:validation:Minimum=1
	// +optional
	RetentionDays int `json:"retentionDays,omitempty"`
}

// Limits holds the hard ceilings of one tenant. It is declared on KoraTenant.
// A field that is unset applies no limit, and a value of 0 refuses every
// create of a counted resource. A ConcurrentRuns of 0 refuses nothing: it
// queues every run and starts none. See
// docs/adr/2026-12-07-tenant-limits-placement-and-usage.md.
//
// +kubebuilder:object:generate=true
type Limits struct {
	// Agents is the most agents the tenant may have. Deleted agents do not count.
	// +kubebuilder:validation:Minimum=0
	// +optional
	Agents *int32 `json:"agents,omitempty"`

	// Triggers is the most triggers the tenant may have.
	// +kubebuilder:validation:Minimum=0
	// +optional
	Triggers *int32 `json:"triggers,omitempty"`

	// Roles is the most roles the tenant may define. Reserved roles do not count.
	// +kubebuilder:validation:Minimum=0
	// +optional
	Roles *int32 `json:"roles,omitempty"`

	// ConcurrentRuns is the most runs the tenant may have holding a pod at one time.
	// +kubebuilder:validation:Minimum=0
	// +optional
	ConcurrentRuns *int32 `json:"concurrentRuns,omitempty"`

	// ConcurrentSandboxes is the most sandbox pods the tenant may have running at one time.
	// +kubebuilder:validation:Minimum=0
	// +optional
	ConcurrentSandboxes *int32 `json:"concurrentSandboxes,omitempty"`

	// SandboxSize bounds the size of one sandbox. It applies together with the
	// install-wide maximum, and the smaller value wins.
	// +optional
	SandboxSize *SandboxSizeCap `json:"sandboxSize,omitempty"`

	// RequestsPerMinute is the most inference gateway requests the tenant may
	// make in one minute.
	// +kubebuilder:validation:Minimum=1
	// +optional
	RequestsPerMinute *int32 `json:"requestsPerMinute,omitempty"`
}

// SandboxSizeCap bounds one sandbox. Each value is a Kubernetes quantity, and
// an unset value leaves that dimension at the install-wide maximum. The
// pattern on each field is the one the Kubernetes API publishes for its
// quantity type without the leading sign, because a cap is never negative. A
// value such as 4GB or -4Gi is refused when the tenant is applied and not when
// a sandbox is first sized.
//
// +kubebuilder:object:generate=true
type SandboxSizeCap struct {
	// CPU is the most CPU one sandbox may use, for example 2 or 500m.
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	// +optional
	CPU string `json:"cpu,omitempty"`

	// Memory is the most memory one sandbox may use, for example 4Gi.
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	// +optional
	Memory string `json:"memory,omitempty"`

	// Disk is the most disk one sandbox may use, for example 20Gi.
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	// +optional
	Disk string `json:"disk,omitempty"`
}

// Placement steers the tenant's agent pool pods and sandbox pods. It is
// declared on KoraTenant. An unset field keeps the install-wide value.
//
// +kubebuilder:object:generate=true
type Placement struct {
	// NodeSelector selects the nodes the tenant's pods may run on. The CRD
	// bounds the size of each key and value; the operator checks that they
	// are valid label keys and values and reports a refusal in the tenant's
	// PlacementValid condition. A refusal covers the whole placement, and the
	// operator checks the tolerations the same way.
	// +kubebuilder:validation:MaxProperties=32
	// +kubebuilder:validation:XValidation:rule="self.all(k, size(k) > 0 && size(k) <= 317 && size(self[k]) <= 63)",message="nodeSelector keys must be 1 to 317 characters and values at most 63."
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// Tolerations let the tenant's pods run on tainted nodes. Each one names
	// a key: a toleration with no key would tolerate every taint, including
	// the taints that reserve nodes for other tenants. The key limits
	// a toleration to taints with that key, and the tenant chooses it.
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(t, has(t.key) && size(t.key) > 0)",message="every toleration must set a key."
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// PoolSize is the number of pool pods kept for the tenant's agents.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=1000
	// +optional
	PoolSize *int32 `json:"poolSize,omitempty"`

	// Warming configures the sandbox image warmers of the tenant.
	// +optional
	Warming *Warming `json:"warming,omitempty"`
}

// NodeSelectorOver returns base with the tenant's node selector laid over it.
// The tenant wins on a key both set, and a key only base sets stays. It
// returns base itself when the tenant sets none.
func (p Placement) NodeSelectorOver(base map[string]string) map[string]string {
	if len(p.NodeSelector) == 0 {
		return base
	}
	out := make(map[string]string, len(base)+len(p.NodeSelector))
	maps.Copy(out, base)
	maps.Copy(out, p.NodeSelector)
	return out
}

// TolerationsOver returns base followed by the tenant's tolerations. It
// returns base itself when the tenant sets none.
func (p Placement) TolerationsOver(base []corev1.Toleration) []corev1.Toleration {
	if len(p.Tolerations) == 0 {
		return base
	}
	return append(slices.Clone(base), p.Tolerations...)
}

// PoolSizeOr returns the tenant's pool size, or fallback when it sets none.
func (p Placement) PoolSizeOr(fallback int32) int32 {
	if p.PoolSize == nil {
		return fallback
	}
	return *p.PoolSize
}

// WarmingEnabled reports whether the tenant's sandbox image warmers run. They
// run unless the tenant turns them off.
func (p Placement) WarmingEnabled() bool {
	return p.Warming == nil || p.Warming.Enabled == nil || *p.Warming.Enabled
}

// Warming configures the per-tenant sandbox image warmers.
//
// +kubebuilder:object:generate=true
type Warming struct {
	// Enabled turns the tenant's image warmers on or off. Warmers run when it is unset.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// Scheduling holds the tenant's share of run claims. It is declared on
// KoraTenant. See docs/adr/2026-12-07-weighted-fair-run-claiming.md.
//
// +kubebuilder:object:generate=true
type Scheduling struct {
	// Weight is the tenant's share of run claims relative to other tenants.
	// A tenant with weight 2 claims twice as often as one with weight 1 when
	// both have runs waiting. The default is 1.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=1000
	// +optional
	Weight *int32 `json:"weight,omitempty"`
}

// tenant is one entry of the registry file the operator writes. Only the
// fields services read are decoded.
type tenant struct {
	ID           string  `json:"id"`
	Namespace    string  `json:"namespace"`
	State        string  `json:"state"`
	APIAuthoring string  `json:"apiAuthoring"`
	Budget       *Budget `json:"budget"`
	// NamespaceRefused is set for a tenant the operator refused for a namespace
	// conflict. It does not own the namespace it names.
	NamespaceRefused bool        `json:"namespaceRefused"`
	Events           *Events     `json:"events"`
	Limits           *Limits     `json:"limits"`
	Placement        *Placement  `json:"placement"`
	Scheduling       *Scheduling `json:"scheduling"`
}

// Registry reads the kora-tenants registry the operator writes. It re-reads
// the file when its modification time or size changes. A file that fails to
// parse, or disappears, keeps the last good contents and reports the error. An
// unset path, or a file that was never there, lists no tenants and leaves API
// authoring enabled.
type Registry struct {
	path string

	mu      sync.Mutex
	modTime time.Time
	size    int64
	tenants map[string]tenant
	err     error
}

// NewRegistry returns the registry at path.
func NewRegistry(path string) *Registry {
	return &Registry{path: path}
}

// TenantIDs returns the ids of the active tenants, in no particular order.
func (r *Registry) TenantIDs() []string {
	tenants := r.load()
	ids := make([]string, 0, len(tenants))
	for id := range tenants {
		ids = append(ids, id)
	}
	return ids
}

// defaultNamespacePrefix is the operator's namespace for a tenant whose
// KoraTenant sets no spec.namespace: kora-tenant-<id>.
const defaultNamespacePrefix = "kora-tenant-"

// TenantForNamespace returns the id of the active tenant that runs in the
// Kubernetes namespace ns. An entry with no namespace counts as
// kora-tenant-<id>, so a registry written before the field existed keeps
// working. It reports false for an unknown namespace, for an unloaded
// registry, and when more than one tenant names the namespace. A tenant refused
// for a namespace conflict is skipped, so it cannot lock out the owner.
func (r *Registry) TenantForNamespace(ns string) (string, bool) {
	if ns == "" {
		return "", false
	}
	owner, n := "", 0
	for id, t := range r.load() {
		if t.NamespaceRefused {
			continue
		}
		tenantNS := t.Namespace
		if tenantNS == "" {
			tenantNS = defaultNamespacePrefix + id
		}
		if tenantNS == ns {
			owner = id
			n++
		}
	}
	if n != 1 {
		return "", false
	}
	return owner, true
}

// APIAuthoringEnabled reports whether the API may write the tenant's
// declarable items. A tenant missing from the registry keeps the default. An
// unreadable registry with no last good contents refuses writes.
func (r *Registry) APIAuthoringEnabled(tenantID string) bool {
	tenants, err := r.read()
	if err != nil && tenants == nil {
		return false
	}
	return tenants[tenantID].APIAuthoring != APIAuthoringDisabled
}

// TenantBudget returns the budget declared on the tenant's KoraTenant.
func (r *Registry) TenantBudget(tenantID string) (Budget, bool) {
	b := r.load()[tenantID].Budget
	if b == nil {
		return Budget{}, false
	}
	return *b, true
}

// TenantLimits returns the limits declared on the tenant's KoraTenant. It
// reports false for an unknown tenant, a tenant that sets none, and a registry
// that has never been read, so a registry fault never blocks a create. A
// registry that fails to parse after a good read keeps serving the last good
// limits. The result is a deep copy, so a caller may change it freely.
func (r *Registry) TenantLimits(tenantID string) (Limits, bool) {
	l := r.load()[tenantID].Limits
	if l == nil {
		return Limits{}, false
	}
	return *l.DeepCopy(), true
}

// LimitSource reports the limits a tenant's KoraTenant sets.
type LimitSource interface {
	TenantLimits(tenantID string) (Limits, bool)
}

// LimitOf returns the limit that pick selects from the tenant's limits, or nil
// when src is nil or the tenant sets none. A create path takes nil as no limit.
func LimitOf(src LimitSource, tenantID string, pick func(Limits) *int32) *int64 {
	if src == nil {
		return nil
	}
	l, _ := src.TenantLimits(tenantID)
	v := pick(l)
	if v == nil {
		return nil
	}
	return new(int64(*v))
}

// TenantPlacement returns the placement declared on the tenant's KoraTenant,
// with the same reporting as TenantLimits.
func (r *Registry) TenantPlacement(tenantID string) (Placement, bool) {
	p := r.load()[tenantID].Placement
	if p == nil {
		return Placement{}, false
	}
	return *p.DeepCopy(), true
}

// DefaultTenantWeight is the scheduling weight of a tenant that sets none.
const DefaultTenantWeight int32 = 1

// TenantWeight returns the tenant's scheduling weight, or
// DefaultTenantWeight when the tenant, the registry or the field is missing.
func (r *Registry) TenantWeight(tenantID string) int32 {
	return weightOf(r.load()[tenantID])
}

func weightOf(t tenant) int32 {
	if t.Scheduling == nil || t.Scheduling.Weight == nil || *t.Scheduling.Weight < 1 {
		return DefaultTenantWeight
	}
	return *t.Scheduling.Weight
}

// TenantScheduling is what the run claim reads about one active tenant: its weight and its limits.
type TenantScheduling struct {
	ID     string
	Weight int32
	Limits Limits
}

// TenantScheduling returns the weight and limits of every active tenant from one read of the registry, in
// no particular order. Reading each tenant through TenantWeight and TenantLimits would stat the file once
// per call, and a reload between the calls could pair a weight with another version's limits. The limits
// are deep copies.
func (r *Registry) TenantScheduling() []TenantScheduling {
	tenants := r.load()
	out := make([]TenantScheduling, 0, len(tenants))
	for id, t := range tenants {
		e := TenantScheduling{ID: id, Weight: weightOf(t)}
		if t.Limits != nil {
			e.Limits = *t.Limits.DeepCopy()
		}
		out = append(out, e)
	}
	return out
}

// EventRetentionDays returns the retention of every active tenant that sets one.
func (r *Registry) EventRetentionDays() map[string]int {
	out := map[string]int{}
	for id, t := range r.load() {
		if t.Events != nil && t.Events.RetentionDays > 0 {
			out[id] = t.Events.RetentionDays
		}
	}
	return out
}

// Loaded reports whether the registry holds contents from a good read.
func (r *Registry) Loaded() bool {
	tenants, _ := r.read()
	return tenants != nil
}

// Err reports why the registry file cannot be read or parsed, or nil.
func (r *Registry) Err() error {
	_, err := r.read()
	return err
}

// load returns the active tenants by id.
func (r *Registry) load() map[string]tenant {
	tenants, _ := r.read()
	return tenants
}

func (r *Registry) read() (map[string]tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.path == "" {
		return nil, nil
	}
	info, err := os.Stat(r.path)
	// A registry that was never there leaves every tenant at its defaults. One
	// that disappears keeps its last good contents.
	if errors.Is(err, fs.ErrNotExist) && r.tenants == nil {
		return nil, nil
	}
	if err != nil {
		return r.tenants, fmt.Errorf("stat tenant registry: %w", err)
	}
	if !r.modTime.IsZero() && info.ModTime().Equal(r.modTime) && info.Size() == r.size {
		return r.tenants, r.err
	}
	// A file that fails to parse is not read again until it changes.
	r.modTime, r.size = info.ModTime(), info.Size()
	tenants, err := parseRegistry(r.path)
	if err != nil {
		r.err = err
		return r.tenants, err
	}
	r.tenants, r.err = tenants, nil
	return tenants, nil
}

// parseRegistry returns the active tenants in the file at path, by id.
func parseRegistry(path string) (map[string]tenant, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read tenant registry: %w", err)
	}
	var file struct {
		Tenants []tenant `json:"tenants"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse tenant registry %s: %w", path, err)
	}
	tenants := make(map[string]tenant, len(file.Tenants))
	for _, t := range file.Tenants {
		if t.ID != "" && t.State == "active" {
			tenants[t.ID] = t
		}
	}
	return tenants, nil
}
