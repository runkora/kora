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
	"strconv"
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
	"github.com/runkora/kora/backend/internal/platform/ports"
	"github.com/runkora/kora/backend/internal/platform/probes"
)

const (
	maxBindWait = 45 * time.Second
	issuerPath  = "/var/run/kora/issuer/"
	service     = "workload.v1.Issuer"
	method      = "/" + service + "/Issue"
)

type issuer struct {
	attestor  attestor
	log       logging.Logger
	lifetime  time.Duration
	authority func() (*tls.Certificate, error)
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
	i := &issuer{attestor: attestor{api: api, domain: domain, system: system, gateway: gateway}, lifetime: lifetime, log: log, authority: loadAuthority}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: loadServerCertificate, SessionTicketsDisabled: true}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg)), grpc.MaxRecvMsgSize(8192), grpc.MaxConcurrentStreams(32))
	i.register(server)
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", ":"+strconv.Itoa(ports.WorkloadIssuer))
	if err != nil {
		return fmt.Errorf("issuer listen: %w", err)
	}
	defer listener.Close()
	return probes.WithReadiness(ctx, log, 5*time.Second, i.ready, func(ctx context.Context) error {
		stop := context.AfterFunc(ctx, server.GracefulStop)
		defer stop()
		return server.Serve(listener)
	})
}

// Reload projected credentials so readiness follows rotation without a restart.
func (i *issuer) ready(context.Context) (time.Time, error) {
	ca, err := i.authority()
	if err != nil {
		return time.Time{}, err
	}
	server, err := loadServerCertificate(nil)
	if err != nil {
		return time.Time{}, err
	}
	return issuerReadyUntil(ca.Leaf, server.Leaf, i.lifetime)
}

func issuerReadyUntil(ca, server *x509.Certificate, lifetime time.Duration) (time.Time, error) {
	now := time.Now()
	if server == nil || now.Before(server.NotBefore) || !now.Before(server.NotAfter) {
		return time.Time{}, errors.New("issuer TLS certificate outside its validity period")
	}
	// Every leaf must fit entirely within the authority's validity period.
	until := ca.NotAfter.Add(-lifetime)
	if !now.Before(until) {
		return time.Time{}, errors.New("workload CA due for rotation")
	}
	if server.NotAfter.Before(until) {
		return server.NotAfter, nil
	}
	return until, nil
}

func (i *issuer) register(server *grpc.Server) {
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: service,
		HandlerType: (*interface {
			issue(context.Context, *wrapperspb.BytesValue) (*wrapperspb.BytesValue, error)
		})(nil),
		Methods: []grpc.MethodDesc{{MethodName: "Issue", Handler: i.handle}},
	}, i)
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
	var wait time.Duration
	if values := metadata.ValueFromIncomingContext(ctx, "wait-for-bind"); len(values) > 0 {
		wait, err = time.ParseDuration(values[0])
		if err != nil || wait <= 0 || wait > maxBindWait {
			return deny()
		}
	}
	unavailable := func(operation string, cause error) (*wrapperspb.BytesValue, error) {
		i.log.Error(ctx, operation, logging.Field{Key: "error", Value: cause.Error()})
		return nil, status.Error(codes.Unavailable, "workload issuer unavailable")
	}
	id, err := i.attestor.attest(ctx, proof, wait)
	if errors.Is(err, context.Canceled) {
		return nil, status.FromContextError(err).Err()
	}
	if errors.Is(err, errDenied) {
		return deny()
	}
	if err != nil {
		return unavailable("attestation API failed", err)
	}
	// No assignment change before the watch deadline. Retain the existing leaf.
	if id.IsZero() {
		return wrapperspb.Bytes(nil), nil
	}
	ca, err := i.authority()
	if err != nil {
		return unavailable("load workload authority", err)
	}
	chain, err := issueLeaf(ca, id, key, time.Now(), i.lifetime)
	if err != nil {
		return unavailable("sign workload certificate", err)
	}
	i.log.Info(ctx, "workload certificate issued", logging.Field{Key: "spiffe_id", Value: id.String()})
	return wrapperspb.Bytes(chain), nil
}

func parseCSR(der []byte) (*ecdsa.PublicKey, error) {
	req, err := x509.ParseCertificateRequest(der)
	// An empty DER subject is exactly the two-byte sequence 30 00.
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
