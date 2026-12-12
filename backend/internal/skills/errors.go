package skills

import "errors"

// Sentinel errors. The handlers map them to HTTP statuses with errors.Is.
var (
	// ErrMarketplaceNotFound means the tenant declares no Marketplace with
	// this slug (404).
	ErrMarketplaceNotFound = errors.New("marketplace not found")

	// ErrRepositoryNotFound means GitHub has no such repository or ref, or the
	// App cannot see it (404).
	ErrRepositoryNotFound = errors.New("repository or ref not found")

	// ErrSkillNotFound means the Marketplace has no skill at this path (404).
	ErrSkillNotFound = errors.New("skill not found")

	// ErrFileNotFound means the skill lists no file at this path (404).
	ErrFileNotFound = errors.New("skill file not found")

	// ErrCredentialUnavailable means the Marketplace's App key is missing,
	// invalid, or rejected by GitHub (502).
	ErrCredentialUnavailable = errors.New("github app credential unavailable")

	// ErrGitHubFailure means GitHub could not serve the request (502).
	ErrGitHubFailure = errors.New("github failure")

	// ErrMarketplaceTooLarge means the Marketplace's commit would take the
	// tenant past its skill storage budget (507).
	ErrMarketplaceTooLarge = errors.New("marketplace exceeds the tenant's skill storage budget")

	// ErrInvalidPage means offset or limit is not a valid number (400).
	ErrInvalidPage = errors.New("invalid offset or limit")

	// ErrInvalidBundle means a bundle's fields fail validation (400).
	ErrInvalidBundle = errors.New("invalid bundle")

	// ErrUnknownMarketplace means a bundle names a Marketplace the tenant does
	// not have (400).
	ErrUnknownMarketplace = errors.New("the tenant has no marketplace")

	// ErrBundleNotFound means the tenant has no bundle with this slug (404).
	ErrBundleNotFound = errors.New("bundle not found")

	// ErrBundleExists means the tenant already has a bundle with this slug (409).
	ErrBundleExists = errors.New("bundle already exists")
)
