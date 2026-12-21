// Command workload-identity runs the issuer or a pod's enrollment helper.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"

	"github.com/runkora/kora/backend/internal/platform/config"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/probes"
	"github.com/runkora/kora/backend/internal/workloadidentity"
)

type settings struct {
	LifetimeSeconds int `yaml:"lifetimeSeconds"`
}

func main() {
	logger := logging.NewLogger()
	if err := run(logger); err != nil {
		logger.Error(context.Background(), "workload identity failed", logging.Field{Key: "error", Value: err.Error()})
		os.Exit(1)
	}
}

func run(logger logging.Logger) error {
	if len(os.Args) != 2 {
		return errors.New("expected serve, helper or ready")
	}
	domain, err := spiffeid.TrustDomainFromString(os.Getenv("TRUST_DOMAIN"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "serve":
		cfg := config.MustLoadService[settings]("cmd/workload-identity", config.Environment())
		return workloadidentity.Serve(ctx, domain, os.Getenv("SYSTEM_NAMESPACE"), os.Getenv("GATEWAY_NAME"), time.Duration(cfg.LifetimeSeconds)*time.Second, logger)
	case "helper":
		return probes.WithReadiness(ctx, 2*time.Second, func(context.Context) (time.Time, error) {
			return workloadidentity.Ready(domain)
		}, func(ctx context.Context) error {
			return workloadidentity.RunHelper(ctx, domain, os.Getenv("ISSUER_ADDR"), logger)
		})
	case "ready":
		_, err = workloadidentity.Ready(domain)
		return err
	default:
		return errors.New("unknown mode")
	}
}
