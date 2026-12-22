// Package workloadsvid reads the public leaf published by the enrollment helper.
package workloadsvid

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	certutil "k8s.io/client-go/util/cert"
)

// Read returns the public portion of an admitted pod's current SVID. The file
// is an atomic publication from the helper, never a network trust source.
func Read(path string) (*x509svid.SVID, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read public workload certificate: %w", err)
	}
	chain, err := certutil.ParseCertsPEM(data)
	if err != nil {
		return nil, fmt.Errorf("parse workload certificate: %w", err)
	}
	cert := chain[0]
	if cert.IsCA || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
		return nil, errors.New("invalid or expired workload certificate")
	}
	id, err := x509svid.IDFromCert(cert)
	if err != nil {
		return nil, fmt.Errorf("workload URI: %w", err)
	}
	return &x509svid.SVID{ID: id, Certificates: chain}, nil
}
