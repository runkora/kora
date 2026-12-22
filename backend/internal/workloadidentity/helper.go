package workloadidentity

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/runkora/kora/backend/internal/platform/atomicfile"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

const (
	// Each volume is mounted only by its intended reader, under a different UID.
	readerMode = 0444
	sdsDir     = "/var/run/kora/sds/"
	publicLeaf = "/var/run/kora/svid/leaf.pem"
	bundleFile = "bundle.pem"
	bundlePath = "/var/run/kora/bundle/" + bundleFile
	tokenPath  = "/var/run/kora/proof/token"
	secretType = "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret"
)

// Ready probes the helper's public certificate without opening a private key.
func Ready(domain spiffeid.TrustDomain, spire bool) (time.Time, error) {
	roots := bundlePath
	if spire {
		roots = filepath.Join(sdsDir, bundleFile)
	}
	return readyUntil(domain, publicLeaf, roots)
}

func readyUntil(domain spiffeid.TrustDomain, leafPath, rootsPath string) (time.Time, error) {
	leaf, err := workloadsvid.Read(leafPath)
	if err != nil {
		return time.Time{}, err
	}
	bundle, err := x509bundle.Load(domain, rootsPath)
	if err != nil {
		return time.Time{}, fmt.Errorf("workload trust unavailable: %w", err)
	}
	_, chains, err := x509svid.Verify(leaf.Certificates, bundle)
	if err != nil {
		return time.Time{}, fmt.Errorf("workload trust verification: %w", err)
	}
	expiry := leaf.Certificates[0].NotAfter
	for _, chain := range chains {
		for _, cert := range chain {
			if cert.NotAfter.Before(expiry) {
				expiry = cert.NotAfter
			}
		}
	}
	return expiry, nil
}

type helper struct {
	domain                   spiffeid.TrustDomain
	address                  string
	roots                    []byte
	previous                 spiffeid.ID
	renew                    time.Time
	bundle, proof, sds, leaf string
}

// RunHelper republishes roots independently of leaf rotation. A warm pool
// helper waits on the issuer for its one-time assignment.
func RunHelper(ctx context.Context, domain spiffeid.TrustDomain, address string, log logging.Logger) error {
	if address == "" {
		return errors.New("missing issuer address")
	}
	h := helper{domain: domain, address: address, bundle: bundlePath, proof: tokenPath, sds: sdsDir, leaf: publicLeaf}
	if previous, err := workloadsvid.Read(publicLeaf); err == nil {
		h.previous = previous.ID
	}
	delay := time.Second
	for {
		err := h.refresh(ctx)
		if err != nil {
			log.Warn(ctx, "workload certificate refresh failed", logging.Field{Key: "error", Value: err.Error()})
			delay = min(delay*2, 30*time.Second)
		} else {
			delay = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}

func (h *helper) refresh(ctx context.Context) error {
	roots, err := os.ReadFile(h.bundle)
	if err != nil {
		return fmt.Errorf("read public bundle: %w", err)
	}
	if !bytes.Equal(roots, h.roots) {
		if _, err = x509bundle.Parse(h.domain, roots); err != nil {
			return fmt.Errorf("parse public bundle: %w", err)
		}
		if err = publishRoots(h.sds, roots); err != nil {
			return fmt.Errorf("publish trust: %w", err)
		}
		h.roots = roots
	}
	_, pool := token.PoolNamespace(h.previous.String())
	wait := min(time.Until(h.renew), maxBindWait)
	if !pool && wait > 0 {
		return nil
	}
	proof, err := os.ReadFile(h.proof)
	if err != nil {
		return fmt.Errorf("read workload proof: %w", err)
	}
	csr, key, err := keyPair()
	if err != nil {
		return err
	}
	chain, err := enroll(ctx, h.address, h.roots, string(proof), csr, wait)
	if err != nil {
		return err
	}
	if wait > 0 && len(chain) == 0 {
		return nil
	}
	svid, err := verify(h.domain, h.roots, chain, key)
	if err != nil {
		return err
	}
	return h.publish(svid, chain, key)
}

func (h *helper) publish(svid *x509svid.SVID, chain, key []byte) error {
	if !validChange(h.previous, svid.ID) {
		return errors.New("workload changed after bind")
	}
	if err := publishLeaf(h.sds, h.leaf, chain, key); err != nil {
		return fmt.Errorf("publish leaf: %w", err)
	}
	h.previous = svid.ID
	h.renew = time.Now().Add(time.Until(svid.Certificates[0].NotAfter) / 2)
	return nil
}

func validChange(previous, next spiffeid.ID) bool {
	if previous.IsZero() || previous == next {
		return true
	}
	ns, pool := token.PoolNamespace(previous.String())
	suffix, ok := strings.CutPrefix(next.Path(), "/tenant/"+ns+"/agent/")
	return pool && previous.TrustDomain() == next.TrustDomain() && ok && suffix != "" && !strings.Contains(suffix, "/")
}

func enroll(ctx context.Context, address string, roots []byte, proof string, csr []byte, wait time.Duration) ([]byte, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(roots) {
		return nil, errors.New("missing issuer root")
	}
	tlsCfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}
	conn, err := grpc.NewClient("dns:///"+address, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)), grpc.WithNoProxy())
	if err != nil {
		return nil, fmt.Errorf("issuer connection: %w", err)
	}
	defer conn.Close()
	timeout := 10 * time.Second
	if wait > 0 {
		ctx = metadata.AppendToOutgoingContext(ctx, "wait-for-bind", wait.String())
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+proof)
	resp := &wrapperspb.BytesValue{}
	if err = conn.Invoke(ctx, method, wrapperspb.Bytes(csr), resp, grpc.MaxCallRecvMsgSize(65536)); err != nil {
		return nil, fmt.Errorf("request certificate: %w", err)
	}
	return resp.Value, nil
}

func keyPair() ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("workload key: %w", err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return nil, nil, fmt.Errorf("sign request: %w", err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal key: %w", err)
	}
	return csr, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), nil
}

func verify(domain spiffeid.TrustDomain, roots, chain, key []byte) (*x509svid.SVID, error) {
	svid, err := x509svid.Parse(chain, key)
	if err != nil {
		return nil, fmt.Errorf("parse SVID: %w", err)
	}
	bundle, err := x509bundle.Parse(domain, roots)
	if err != nil {
		return nil, fmt.Errorf("parse bundle: %w", err)
	}
	if _, _, err = x509svid.Verify(svid.Certificates, bundle); err != nil {
		return nil, fmt.Errorf("verify SVID: %w", err)
	}
	return svid, nil
}

func inline(data []byte) map[string]string { return map[string]string{"inline_string": string(data)} }

func publishRoots(dir string, roots []byte) error {
	if err := atomicfile.Replace(filepath.Join(dir, bundleFile), roots, readerMode); err != nil {
		return err
	}
	return secret(filepath.Join(dir, "validation.json"), "roots", "validation_context", map[string]any{"trusted_ca": inline(roots)})
}

func publishLeaf(dir, path string, chain, key []byte) error {
	if err := secret(filepath.Join(dir, "current.json"), "workload", "tls_certificate", map[string]any{"certificate_chain": inline(chain), "private_key": inline(key)}); err != nil {
		return err
	}
	return atomicfile.Replace(path, chain, readerMode)
}

func secret(path, name, kind string, data map[string]any) error {
	raw, err := json.Marshal(map[string]any{"resources": []map[string]any{{"@type": secretType, "name": name, kind: data}}})
	if err != nil {
		return fmt.Errorf("encode SDS: %w", err)
	}
	return atomicfile.Replace(path, raw, readerMode)
}
