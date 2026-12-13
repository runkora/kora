package kora.authz_gateway

import rego.v1

default allow := false

# ══ JWT VALIDATION ════════════════════════════════════════════════════════════
#
# Identical to authz.rego's Layer 1 JWT validation. OPA fetches the JWKS once
# and caches it for 5 minutes. The RSA "cert" workaround (OPA 1.15.x bug) applies
# here too — see authz.rego for the full explanation.

_token := raw if {
	auth := input.attributes.request.http.headers.authorization
	bearer := trim_prefix(auth, "Bearer ")
	# Strip the PAT prefix ("kora_") to get the raw JWT.
	raw := trim_prefix(bearer, "kora_")
}

# The Anthropic SDK sends credentials as x-api-key rather than Authorization:
# Bearer. Support both so SDK clients work without reconfiguration.
_token := raw if {
	not input.attributes.request.http.headers.authorization
	api_key := input.attributes.request.http.headers["x-api-key"]
	raw := trim_prefix(api_key, "kora_")
}

# The identity service's signing key, as a serialised JWK. Factored out so the
# delegation token verifies against the same key without a second fetch:
# http.send with identical parameters resolves from OPA's inter-query cache.
_signing_jwk := json.marshal(jwks.keys[0]) if {
	resp := http.send({
		"url":                          data.config.jwks_url,
		"method":                       "GET",
		"force_cache":                  true,
		"force_cache_duration_seconds": 300,
	})
	jwks := json.unmarshal(resp.raw_body)
}

_claims := claims if {
	result := io.jwt.decode_verify(_token, {
		"cert": _signing_jwk,
		"iss":  data.config.issuer,
		"aud":  data.config.audience,
	})
	result[0] == true
	claims := result[2]
}

# ══ NORMALISED PRINCIPAL ══════════════════════════════════════════════════════

_tenant_id := _claims.kora.tenant_id

_principal_type := _claims.kora.principal_type

_principal_id := _claims.kora.pat_id if {
	_claims.kora.principal_type == "PAT"
	_claims.kora.pat_id != ""
}

_principal_id := _claims.sub if {
	_claims.kora.principal_type != "PAT"
}

_principal_roles := roles if {
	raw := _claims.kora.claims.roles
	raw != ""
	roles := split(raw, ",")
}

_principal_roles := [] if {
	not _claims.kora.claims.roles
}

_principal_roles := [] if {
	_claims.kora.claims.roles == ""
}

# ══ DELEGATION ════════════════════════════════════════════════════════════════
#
# Delegation at the gateway mirrors authz.rego Layer 1: the
# X-Kora-Delegation-Token header is verified against the same JWKS, issuer,
# and audience as the platform token (the identity service signs both with one
# key). The delegatee service verifies it again in-process; the policy no
# longer depends on that happening.

_is_delegated if {
	input.attributes.request.http.headers["x-kora-delegation-token"] != ""
}

_layer1_delegation_claims := claims if {
	_is_delegated
	raw := input.attributes.request.http.headers["x-kora-delegation-token"]
	result := io.jwt.decode_verify(raw, {
		"cert": _signing_jwk,
		"iss":  data.config.issuer,
		"aud":  data.config.audience,
	})
	result[0] == true
	claims := result[2]
}

# An empty scope claim means "no scopes" (v1 delegation tokens carry none —
# see the fail-closed marker section); leaving it undefined keeps the
# token-scope leg satisfied instead of producing the never-matching [""] split.
_delegation_scopes := scopes if {
	_is_delegated
	raw_scope := _layer1_delegation_claims.scope
	raw_scope != ""
	scopes := split(raw_scope, " ")
}

_delegator_id := _layer1_delegation_claims.sub if _is_delegated

# The delegator's principal type from the delegation token (always HUMAN for
# v1 tokens — PAT-minted delegations normalise to the person at issuance). A
# token without the claim leaves this undefined, and with it the
# delegator-grant leg: fail closed.
_delegator_principal_type := _layer1_delegation_claims.delegator_principal_type if _is_delegated

# ══ DELEGATION RUN BINDING ════════════════════════════════════════════════════
#
# Mirrors authz.rego (docs/adr/2026-07-23-delegated-agent-identity.md,
# Decision 4): a delegation token is bound to one run via its run_id claim.
# Where the request independently carries run identity — the /run/{run_id}
# path prefix or the platform token's run_id claim (per-run sandbox SVIDs) —
# a delegation bound to a different run is refused.

_path_run_id := m[0][1] if {
	m := regex.find_all_string_submatch_n(`^/run/([^/]+)/`, input.attributes.request.http.path, 1)
	count(m) == 1
}

# The `default` is load-bearing — see authz.rego for the full rationale: an
# absent run_id claim would otherwise leave every comparison below undefined,
# and with it every `not _delegation_binding_failed` guard passing.
default _delegation_run_id := ""

_delegation_run_id := _layer1_delegation_claims.run_id

# NO run binding on the token at all: malformed, since every minted delegation
# carries run_id. Distinct from "run identity is not independently knowable
# here", which stays allowed.
_delegation_run_unbound if {
	_is_delegated
	# The token verified and simply carries no run_id; a token that did not
	# verify is _delegation_unverified instead.
	_layer1_delegation_claims
	_delegation_run_id == ""
}

_delegation_run_mismatch if {
	_is_delegated
	_delegation_run_id != ""
	_path_run_id != _delegation_run_id
}

_delegation_run_mismatch if {
	_is_delegated
	_delegation_run_id != ""
	_claims.kora.claims.run_id != _delegation_run_id
}

# The delegation header is present but the token did not verify: bad signature,
# expired, wrong issuer, wrong audience, or not a JWT at all.
_delegation_unverified if {
	_is_delegated
	not _layer1_delegation_claims
}

# Aggregate: the delegation could not be established or failed a binding check
# and must not be honoured.
_delegation_binding_failed if _delegation_run_mismatch

_delegation_binding_failed if _delegation_run_unbound

_delegation_binding_failed if _delegation_unverified

# ══ PRINCIPAL GRANTS ══════════════════════════════════════════════════════════
#
# Mirrors authz.rego: the tenant's grants for the principal and the delegator,
# read through the tenant's by_principal index. An undefined principal holds no grants.

_principal_grants contains data.tenants[_tenant_id].grants.grants[i] if {
	some i in data.tenants[_tenant_id].grants.by_principal[_principal_type][_principal_id]
}

_delegator_grants contains data.tenants[_tenant_id].grants.grants[i] if {
	some i in data.tenants[_tenant_id].grants.by_principal[_delegator_principal_type][_delegator_id]
}

# ══ DELEGATION FAIL-CLOSED MARKER ═════════════════════════════════════════════
#
# Mirrors authz.rego (docs/adr/2026-07-23-delegated-agent-identity.md,
# Decision 2): a grant carrying delegation_required marks its principal as a
# delegated agent whose grant is a ceiling, never a standing entitlement. Every
# autonomous allow path refuses such a principal, so a missing delegation token
# means NO access rather than the agent's standing access.

_principal_requires_delegation if {
	some grant in _principal_grants
	grant.delegation_required == true
}

# A tenant that has failed closed holds no grants, and its authenticated-only
# routes refuse every token, delegation-required agents included.
_tenant_denied if data.tenants[_tenant_id].grants.denied == true

# The token-scope leg applies only when the delegation context carries scopes —
# v1 delegation tokens carry no scope claim (Decision 3); authority is
# evaluated live from the agent-grant and delegator legs.
_delegation_has_scopes if {
	is_array(_delegation_scopes)
	count(_delegation_scopes) > 0
}

_delegation_scope_satisfied if not _delegation_has_scopes

_delegation_scope_satisfied if delegation_covers_required_scope

# ══ FRONTEND HOST BYPASS ══════════════════════════════════════════════════════
#
# The frontend (Next.js BFF) is accessed by browsers using iron-session cookies.
# OPA cannot evaluate session cookies, so all traffic to the frontend host is
# bypassed here. The BFF calls backend services east-west (internal cluster DNS)
# and those paths are enforced by per-service OPA sidecars or this gateway rule.
#
# The :authority header may include a port (e.g. "local.runkora.io:8443"
# in local dev). We strip the port before comparing against data.config.frontend_host
# so the same config value works for both standard (443) and non-standard ports.

_is_frontend_request if {
	authority := input.attributes.request.http.headers[":authority"]
	host := split(authority, ":")[0]
	host == data.config.frontend_host
}

# ══ INFRASTRUCTURE BYPASS ═════════════════════════════════════════════════════
#
# Health checks, OIDC discovery, bundle polling, and inbound webhook delivery
# endpoints carry no JWT. The gateway must allow them through without JWT
# validation; bundle polling is authorized by policy-service from the mesh identity.
#
# /api/v1/webhooks/ is the Triggers feature's inbound delivery endpoint
# (docs/adr/2026-06-17-agent-triggers-and-webhook-ingestion.md). External
# providers (e.g. GitHub) POST here with no platform token; the request is
# authenticated by the source adapter's HMAC signature check in-process, so it
# must bypass JWT validation at the gateway.

_is_platform_internal_path if {
	some prefix in [
		"/health",
		# /api/v1/identity/exchange and /api/v1/identity/delegation/run/ are
		# deliberately absent: this bundle runs only on the ingress gateway, and
		# both are mesh-only (in-mesh callers are
		# authorized by the sidecar authz.rego). At the edge it needs a token.
		"/api/v1/identity/.well-known/",
		"/api/v1/policy/bundles/",
		"/api/v1/webhooks/",
		# Root OAuth discovery metadata (RFC 8414/9728) served at the host root
		# (ADR 2026-07-04) and the public token/registration endpoints.
		"/.well-known/",
		"/api/v1/identity/oauth/token",
		"/api/v1/identity/oauth/register",
	]
	startswith(input.attributes.request.http.path, prefix)
}

# ══ SELF-ENFORCED SERVICES ════════════════════════════════════════════════════
#
# A self-enforced service runs its own authentication and PEP and must own the
# full request/response — the MCP tool-gateway validates the token, issues the
# RFC 9728 401 challenge for an unauthenticated client (bootstrapping OAuth), and
# enforces per-tool scopes in-process. The edge must not pre-empt it: enforcing
# the coarse mcp:invoke route-scope here would deny an unauthenticated discovery
# request before the gateway can challenge it. So the gateway's own paths bypass
# edge scope enforcement (north-south only — the east-west sidecar OPA in
# authz.rego still enforces mcp:invoke on agent traffic).
# Ref ADR 2026-07-04 (edge-enforced vs self-enforced services).
# Exact "/v1/mcp" (the aggregate metadata path) or a per-server subpath
# "/v1/mcp/<server>". A bare prefix would also match "/v1/mcpx" and any future
# sibling route mounted under /v1/mcp*, bypassing edge scope enforcement for it.
_is_self_enforced_path if {
	startswith(input.attributes.request.http.path, "/v1/mcp/")
}

_is_self_enforced_path if {
	input.attributes.request.http.path == "/v1/mcp"
}

# ══ REQUIRED SCOPE ════════════════════════════════════════════════════════════
#
# Route matching mirrors middleware.ResolveRequiredScope, so the edge and the
# in-process check resolve a request to the same route. Within a table an
# exact-method route beats a "*" route, and the longest matching prefix wins.
#
# Global routes (SYSTEM registrations) take precedence over the tenant's
# routes (SERVICE registrations). A tenant service cannot shadow a platform
# route by registering a longer prefix under it.
#
# A route registered with authenticated_only needs a valid token and no scope.
# The service behind it holds the real check. Two equally specific routes that
# disagree leave _route undefined and the request is denied.

_request_path := split(input.attributes.request.http.path, "?")[0]

_global_route := _route_match(data.routes.route_scopes, input.attributes.request.http.method, _request_path)

_tenant_route := _route_match(data.tenants[_tenant_id].routes.route_scopes, input.attributes.request.http.method, _request_path)

_route := _global_route

_route := _tenant_route if not _global_covers

_global_covers if {
	some route in data.routes.route_scopes
	route.method in {input.attributes.request.http.method, "*"}
	_path_covered(_request_path, route.path_prefix)
}

_authenticated_route if {
	_route.authenticated_only == true
	_route.required_scope == ""
}

_required_scope := _route.required_scope if not _authenticated_route

# ══ GRANT EVALUATION ══════════════════════════════════════════════════════════
#
# Grants and roles are keyed by tenant so data from tenant A never leaks to
# tenant B even though both live in the same cross-tenant bundle.

principal_has_required_scope if {
	some grant in _principal_grants
	some granted_scope in grant.scopes
	scope_covers(granted_scope, _required_scope)
}

matched_grant_scopes contains granted_scope if {
	some grant in _principal_grants
	some granted_scope in grant.scopes
	scope_covers(granted_scope, _required_scope)
}

# min() provides a deterministic reason string; the choice is lexicographic, not semantic.
matched_grant_scope := min(matched_grant_scopes) if count(matched_grant_scopes) > 0

delegation_covers_required_scope if {
	some ds in _delegation_scopes
	scope_covers(ds, _required_scope)
}

# ══ DELEGATOR LEG (delegated-agent-identity ADR, Decision 5) ═════════════════
#
# Mirrors authz.rego: the delegator's side of the intersection is the person's
# FULL held access — direct grants plus role-derived scopes, resolved offline
# from the tenant's bundle data — plus the vocabulary `requires` projection for
# scopes a person is never granted (MCP tool scopes).

# Direct grants. Principal type must match the delegation token's
# delegator_principal_type so two principal types sharing an id string can
# never satisfy this leg (closes the former TODO(M2)).
_delegator_holds(scope) if {
	some grant in _delegator_grants
	some gs in grant.scopes
	scope_covers(gs, scope)
}

# Role-derived access: membership from the bundled user_profiles snapshot (the
# same source PAT role attribution uses), through the tenant's role→scope map.
_delegator_holds(scope) if {
	_delegator_principal_type == "HUMAN"
	some role in data.tenants[_tenant_id].principal_roles.principal_roles[_delegator_id]
	some role_scope in data.tenants[_tenant_id].roles.role_scope_index[role][scope_index_key(scope)]
	scope_covers(role_scope, scope)
}

# Vocabulary requires-adjacency (the vocabulary is shared, bundled top-level).
# graph.reachable only reports vertices that exist as graph KEYS, so every
# requires TARGET gets a leaf entry too — otherwise the expansion would
# silently drop targets and weaken the every-check below.
_requires_graph[scope] := entry.requires if {
	some scope, entry in data.vocabulary.scope_vocabulary
	entry.requires
}

_requires_graph[scope] := [] if {
	some _, entry in data.vocabulary.scope_vocabulary
	some scope in entry.requires
	not data.vocabulary.scope_vocabulary[scope].requires
}

_required_scope_expansion := graph.reachable(_requires_graph, {_required_scope}) - {_required_scope}

# The delegator covers the required scope directly (grant or role)...
delegator_covers_required_scope if _delegator_holds(_required_scope)

# ...or through its vocabulary requires expansion, every scope of which the
# delegator must cover — e.g. mcp:{server}:{tool}:use delegates through to the
# person's connection:* authority. Only MCP tool scopes project: other scopes'
# requires are what they confer, not their cost.
delegator_covers_required_scope if {
	startswith(_required_scope, "mcp:")
	count(_required_scope_expansion) > 0
	every required in _required_scope_expansion {
		_delegator_holds(required)
	}
}

# ══ ALLOW RULES ═══════════════════════════════════════════════════════════════

# Frontend traffic: browser UI with session cookies — bypass JWT enforcement.
allow if _is_frontend_request

# Infrastructure paths: health, OIDC discovery, bundle polling.
allow if _is_platform_internal_path

# Self-enforced services (e.g. the MCP tool-gateway) own authn + PEP in-process.
allow if _is_self_enforced_path

# Authenticated principal — autonomous (no delegation).
allow if {
	not _is_delegated
	not _principal_requires_delegation
	principal_has_required_scope
}

# Authenticated principal — delegated.
allow if {
	_is_delegated
	not _delegation_binding_failed
	principal_has_required_scope
	_delegation_scope_satisfied
	delegator_covers_required_scope
}

# Authenticated-only route: a valid token is enough here. A delegated request
# must still pass its binding checks, and a delegation-required principal must
# present a delegation.
_authenticated_allowed if {
	not _tenant_denied
	_authenticated_route
	_claims
	not _is_delegated
	not _principal_requires_delegation
}

_authenticated_allowed if {
	not _tenant_denied
	_authenticated_route
	_claims
	_is_delegated
	not _delegation_binding_failed
}

allow if _authenticated_allowed

# HUMAN principals with an OIDC admin role (grants:read/write, bootstrapping).
# Not available for delegated requests — delegation constrains effective permissions.
allow if {
	not _is_delegated
	not _principal_requires_delegation
	_principal_type == "HUMAN"
	some role in _principal_roles
	some role_scope in data.tenants[_tenant_id].roles.role_scope_index[role][_required_scope_key]
	scope_covers(role_scope, _required_scope)
}

# ══ REASON RULES ══════════════════════════════════════════════════════════════

default reason := "deny:no_matching_grant"

reason := "allow:frontend_bypass" if _is_frontend_request

reason := "allow:platform_internal_bypass" if _is_platform_internal_path

reason := "allow:self_enforced" if _is_self_enforced_path

reason := concat("", ["grant:", matched_grant_scope]) if {
	not _is_delegated
	not _is_self_enforced_path
	not _principal_requires_delegation
	principal_has_required_scope
}

reason := concat("", ["delegation:", matched_grant_scope]) if {
	_is_delegated
	not _delegation_binding_failed
	principal_has_required_scope
	_delegation_scope_satisfied
	delegator_covers_required_scope
}

# Fail-closed marker fired: the principal's grant would have covered the
# request, but the grant requires delegation and none is present. Gated on
# principal_has_required_scope (and the bypass guards) so it can never
# conflict with the other reason rules.
reason := "deny:delegation_required" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	not _is_delegated
	_principal_requires_delegation
	principal_has_required_scope
}

reason := "allow:authenticated" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	_authenticated_allowed
}

reason := "deny:delegation_required" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	_authenticated_route
	_claims
	not _is_delegated
	_principal_requires_delegation
}

matched_roles contains role_match if {
	_principal_type == "HUMAN"
	some role_match in _principal_roles
	some role_scope in data.tenants[_tenant_id].roles.role_scope_index[role_match][_required_scope_key]
	scope_covers(role_scope, _required_scope)
}

reason := concat("", ["role:", min(matched_roles)]) if {
	not _is_delegated
	not _is_self_enforced_path
	not principal_has_required_scope
	count(matched_roles) > 0
}

reason := "deny:no_delegation_scope" if {
	_is_delegated
	not _delegation_binding_failed
	principal_has_required_scope
	not _delegation_scope_satisfied
}

reason := "deny:no_delegator_grant" if {
	_is_delegated
	not _delegation_binding_failed
	principal_has_required_scope
	_delegation_scope_satisfied
	not delegator_covers_required_scope
}

reason := "deny:no_agent_grant" if {
	_is_delegated
	not _delegation_binding_failed
	_delegation_scope_satisfied
	delegator_covers_required_scope
	not principal_has_required_scope
}

# A delegation bound to a different run than the one the request asserts (or
# the platform token attests). Guarded out of every other delegated reason
# rule so complete-rule conflicts are impossible.
reason := "deny:delegation_run_mismatch" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	_claims
	_is_delegated
	_delegation_run_mismatch
}

# A delegation carrying no run_id claim at all — malformed, since every minted
# delegation is bound to a run. Mutually exclusive with the mismatch reason
# above (which requires a non-empty run_id).
reason := "deny:delegation_run_unbound" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	_claims
	_is_delegated
	_delegation_run_unbound
}

# The delegation token failed verification (signature, expiry, issuer, or
# audience). Mutually exclusive with the two reasons above, which both require
# a verified token.
reason := "deny:invalid_delegation_token" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	_claims
	_is_delegated
	_delegation_unverified
}

# An invalid platform token is reported ahead of any delegation-binding
# failure; the binding reasons above require _claims, so the two are mutually
# exclusive.
reason := "deny:invalid_token" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	not _claims
}

reason := "deny:no_route_match" if {
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	not _delegation_binding_failed
	_claims
	not _route
}

# A failed-closed tenant is named as the reason unless a bypass, the delegation
# or the route match decided first. A denied tenant holds no grants and no
# roles, so no other reason rule can fire alongside this one.
reason := "deny:tenant_denied" if {
	_tenant_denied
	not _is_frontend_request
	not _is_platform_internal_path
	not _is_self_enforced_path
	not _delegation_binding_failed
	_route
}

# ══ ROUTE MATCHING ════════════════════════════════════════════════════════════
#
# Identical to authz.rego. An exact-method route beats a "*" route, then the
# longest prefix wins. A prefix matches on a path segment boundary only.

_route_match(routes, method, path) := _longest_route(exact) if {
	exact := [r | some r in routes; r.method == method; _path_covered(path, r.path_prefix)]
	count(exact) > 0
}

_route_match(routes, method, path) := _longest_route(wild) if {
	count([r | some r in routes; r.method == method; _path_covered(path, r.path_prefix)]) == 0
	wild := [r | some r in routes; r.method == "*"; _path_covered(path, r.path_prefix)]
	count(wild) > 0
}

# Equally long prefixes must resolve to the same route, or none is matched.
_longest_route(rs) := route if {
	longest := max({count(r.path_prefix) | some r in rs})
	best := {{"required_scope": r.required_scope, "authenticated_only": object.get(r, "authenticated_only", false)} |
		some r in rs
		count(r.path_prefix) == longest
	}
	count(best) == 1
	some route in best
}

_path_covered(path, prefix) if path == prefix

_path_covered(path, prefix) if {
	endswith(prefix, "/")
	startswith(path, prefix)
}

_path_covered(path, prefix) if startswith(path, concat("", [prefix, "/"]))

# ══ SCOPE HIERARCHY ═══════════════════════════════════════════════════════════
#
# Identical to authz.rego — a covers b if same resource_type and action, and
# a's path is a prefix of b's path.

scope_covers(a, b) if {
	a == b
}

scope_covers(a, b) if {
	parts_a := split(a, ":")
	parts_b := split(b, ":")
	count(parts_a) >= 2
	count(parts_b) >= 2
	parts_a[0] == parts_b[0]
	parts_a[count(parts_a) - 1] == parts_b[count(parts_b) - 1]
	path_a := array.slice(parts_a, 1, count(parts_a) - 1)
	path_b := array.slice(parts_b, 1, count(parts_b) - 1)
	count(path_a) <= count(path_b)
	array.slice(path_b, 0, count(path_a)) == path_a
}

# The role_scope_index group a scope falls in: its first and last segments, which
# scope_covers requires to match. Mirrors scopeIndexKey in compiler.go.
scope_index_key(s) := concat("|", [parts[0], parts[count(parts) - 1]]) if {
	parts := split(s, ":")
}

_required_scope_key := scope_index_key(_required_scope)
