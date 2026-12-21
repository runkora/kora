package workloadidentity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	issuerPath = "/var/run/kora/issuer/"
	service    = "workload.v1.Issuer"
	method     = "/" + service + "/Issue"
)

type issuer struct {
	attestor attestor
	log      logging.Logger
	lifetime time.Duration
}

// Serve runs a TLS-only gRPC service. Each request carries a DER CSR and
// returns a PEM chain. The bearer proof stays out of the message body.
func Serve(ctx context.Context, domain spiffeid.TrustDomain, system, gateway string, lifetime time.Duration, log logging.Logger) error {
	if system == "" || lifetime < time.Minute || lifetime > time.Hour {
		return errors.New("invalid issuer configuration")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("load cluster config: %w", err)
	}

	cfg.QPS, cfg.Burst = 100, 200
	api, err := client.NewWithWatch(cfg, client.Options{})
	if err != nil {
		return fmt.Errorf("create attestation client: %w", err)
	}
	i := &issuer{attestor: attestor{api: api, domain: domain, system: system, gateway: gateway}, lifetime: lifetime, log: log}
	if _, err = loadAuthority(); err != nil {
		return err
	}
	if _, err = loadServerCertificate(nil); err != nil {
		return err
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: loadServerCertificate, SessionTicketsDisabled: true}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg)), grpc.MaxRecvMsgSize(8192), grpc.MaxConcurrentStreams(32))
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: service,
		HandlerType: (*interface {
			issue(context.Context, *wrapperspb.BytesValue) (*wrapperspb.BytesValue, error)
		})(nil),
		Methods: []grpc.MethodDesc{{MethodName: "Issue", Handler: i.handle}},
	}, i)
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", ":8443")
	if err != nil {
		return fmt.Errorf("issuer listen: %w", err)
	}
	stop := context.AfterFunc(ctx, server.GracefulStop)
	defer stop()
	return server.Serve(listener)
}

func loadServerCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(issuerPath+"tls.crt", issuerPath+"tls.key")
	if err != nil {
		return nil, fmt.Errorf("issuer TLS: %w", err)
	}
	return &pair, nil
}

func loadAuthority() (*tls.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(issuerPath+"ca.crt", issuerPath+"ca.key")
	if err != nil {
		return nil, fmt.Errorf("issuer authority: %w", err)
	}
	if pair.Leaf == nil || !pair.Leaf.IsCA || pair.Leaf.KeyUsage&x509.KeyUsageCertSign == 0 || time.Now().Before(pair.Leaf.NotBefore) {
		return nil, errors.New("invalid workload CA")
	}
	return &pair, nil
}

func (i *issuer) handle(_ any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	req := &wrapperspb.BytesValue{}
	if err := decode(req); err != nil {
		return nil, err
	}
	if interceptor != nil {
		return interceptor(ctx, req, &grpc.UnaryServerInfo{Server: i, FullMethod: method}, func(c context.Context, r any) (any, error) {
			return i.issue(c, r.(*wrapperspb.BytesValue))
		})
	}
	return i.issue(ctx, req)
}

func (i *issuer) issue(ctx context.Context, req *wrapperspb.BytesValue) (*wrapperspb.BytesValue, error) {
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	deny := func() (*wrapperspb.BytesValue, error) {
		i.log.Warn(ctx, "workload enrollment denied")
		return nil, status.Error(codes.PermissionDenied, "workload enrollment denied")
	}
	auth := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(auth) != 1 {
		return deny()
	}
	proof, ok := strings.CutPrefix(auth[0], "Bearer ")
	if !ok || proof == "" {
		return deny()
	}
	key, err := parseCSR(req.Value)
	if err != nil {
		return deny()
	}
	id, err := i.attestor.attest(ctx, proof, len(metadata.ValueFromIncomingContext(ctx, "wait-for-bind")) != 0)
	if err != nil {
		if !errors.Is(err, errDenied) {
			i.log.Warn(ctx, "attestation API failed", logging.Field{Key: "error_type", Value: fmt.Sprintf("%T", err)})
		}
		return deny()
	}
	ca, err := loadAuthority()
	if err != nil {
		return nil, status.Error(codes.Unavailable, "issuer unavailable")
	}
	chain, err := issueLeaf(ca, id, key, time.Now(), i.lifetime)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "signing unavailable")
	}
	i.log.Info(ctx, "workload certificate issued", logging.Field{Key: "spiffe_id", Value: id.String()})
	return wrapperspb.Bytes(chain), nil
}

func parseCSR(der []byte) (*ecdsa.PublicKey, error) {
	req, err := x509.ParseCertificateRequest(der)
	if err != nil || len(req.RawSubject) != 2 || len(req.Extensions) != 0 {
		return nil, errDenied
	}
	pub, ok := req.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() || req.CheckSignature() != nil {
		return nil, errDenied
	}
	return pub, nil
}

func issueLeaf(ca *tls.Certificate, id spiffeid.ID, pub *ecdsa.PublicKey, now time.Time, lifetime time.Duration) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("serial: %w", err)
	}
	expiry := now.Add(lifetime)
	if expiry.After(ca.Leaf.NotAfter) {
		return nil, errors.New("workload CA due for rotation")
	}
	leaf := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-15 * time.Second), NotAfter: expiry,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, URIs: []*url.URL{id.URL()}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca.Leaf, pub, ca.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("issue workload certificate: %w", err)
	}
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for _, cert := range ca.Certificate {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})...)
	}
	return chain, nil
}
