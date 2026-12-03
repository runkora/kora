package httpclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxProviderBody bounds an answer from an endpoint an Integration declares.
const maxProviderBody = 1 << 20

// ProviderErrors are the sentinels a provider's typed client reports.
type ProviderErrors struct {
	// NotFound is returned for a 404.
	NotFound error
	// Unexpected is returned for any other status than 200.
	Unexpected error
	// Refused is returned when the token endpoint refuses a code exchange.
	Refused error
}

// BearerHeader is a request header that carries token as Authorization: Bearer.
func BearerHeader(token string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	return header
}

// CallJSON sends one request to a provider and decodes a 200 answer into
// dest, reading at most 1 MiB. It returns the status the provider answered
// with, or 0 when no answer came. The body of a refusal is left unread: an
// endpoint that echoes the request would put a secret in the span and the log.
func (b *Base) CallJSON(ctx context.Context, req Request, dest any, errs ProviderErrors) (int, error) {
	_, span, resp, err := b.Do(ctx, req)
	defer span.End()
	if err != nil {
		return 0, fmt.Errorf("%s call: %w", req.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return resp.StatusCode, b.RecordError(span, errs.NotFound)
	default:
		return resp.StatusCode, fmt.Errorf("%w: status %d", b.RecordError(span, errs.Unexpected), resp.StatusCode)
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, maxProviderBody)
	return resp.StatusCode, b.DecodeJSON(span, resp, dest)
}

// ExchangeAuthorizationCode redeems a sign-in code at tokenURL with the OAuth
// authorization_code grant and returns the access token.
func (b *Base) ExchangeAuthorizationCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string, errs ProviderErrors) (string, error) {
	u, err := url.Parse(tokenURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: %q is not an absolute URL", ErrBuildRequest, tokenURL)
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "client_secret": {clientSecret},
		"code": {code}, "redirect_uri": {redirectURI},
	}
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	status, err := b.CallJSON(ctx, Request{
		Method: http.MethodPost, BaseURL: u.Scheme + "://" + u.Host, Path: u.Path, Header: header, Body: strings.NewReader(form.Encode()),
	}, &out, errs)
	switch {
	case status == http.StatusBadRequest || status == http.StatusUnauthorized:
		return "", fmt.Errorf("%w: status %d", errs.Refused, status)
	case err != nil:
		return "", err
	case out.AccessToken == "":
		return "", fmt.Errorf("%w: %s", errs.Refused, ProviderErrorCode(out.Error))
	}
	return out.AccessToken, nil
}
