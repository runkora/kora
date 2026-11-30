package integrations

// This file stands in for the contract package's types until this branch is
// rebased on the branch that defines them. Delete it at the rebase.

type Endpoints struct {
	API            string
	OAuthAuthorize string
	OAuthToken     string
	MCP            string
}

type OAuthConfig struct {
	AuthorizeURL      string
	TokenURL          string
	APIURL            string
	Scopes            []string
	OrganizationParam string
}
