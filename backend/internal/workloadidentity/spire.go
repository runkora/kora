package workloadidentity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

// WatchSPIRE feeds the same file-based Envoy validation context as the issuer.
// Only the helper mounts the SPIFFE socket in tenant pods.
func WatchSPIRE(ctx context.Context, domain spiffeid.TrustDomain, socket string, log logging.Logger) error {
	w := &spireWatcher{ctx: ctx, log: log, h: helper{domain: domain, sds: sdsDir, leaf: publicLeaf}}
	if previous, err := workloadsvid.Read(publicLeaf); err == nil {
		w.h.previous = previous.ID
	}
	return workloadapi.WatchX509Context(ctx, w, workloadapi.WithAddr(socket))
}

type spireWatcher struct {
	ctx context.Context
	log logging.Logger
	h   helper
}

func (w *spireWatcher) OnX509ContextWatchError(err error) {
	w.log.Warn(w.ctx, "SPIRE workload stream unavailable", logging.Field{Key: "error", Value: err.Error()})
}

func (w *spireWatcher) OnX509ContextUpdate(x *workloadapi.X509Context) {
	if err := w.h.updateSPIRE(x); err != nil {
		w.log.Warn(w.ctx, "SPIRE workload update rejected", logging.Field{Key: "error", Value: err.Error()})
	}
}

// SPIRE may deliver another registration in the same trust domain before
// ours. Pin the first leaf to the admitted pod, then allow the pool bind.
func initialSPIREPath() string {
	tenant := "/tenant/" + os.Getenv("POD_NAMESPACE")
	switch {
	case os.Getenv("POD_COMPONENT") != "":
		return "/system/" + os.Getenv("POD_COMPONENT")
	case os.Getenv("POD_SERVICE") != "":
		return tenant + "/service/" + os.Getenv("POD_SERVICE")
	case os.Getenv("POD_AGENT") != "":
		return tenant + "/agent/" + os.Getenv("POD_AGENT")
	case os.Getenv("POD_POOL") == "true":
		return tenant + "/pool/" + os.Getenv("POD_NAME")
	case os.Getenv("POD_RUN") != "":
		return tenant + "/agent/" + os.Getenv("POD_SLUG") + "/sandbox/" + os.Getenv("POD_RUN")
	}
	return ""
}

func (h *helper) updateSPIRE(x *workloadapi.X509Context) error {
	if len(x.SVIDs) != 1 || x.SVIDs[0].ID.TrustDomain() != h.domain || !validChange(h.previous, x.SVIDs[0].ID) {
		return errors.New("expected one SPIRE identity matching the trust domain and workload assignment")
	}
	if h.previous.IsZero() && x.SVIDs[0].ID.Path() != initialSPIREPath() {
		return errors.New("SPIRE identity does not match the admitted pod")
	}
	bundle, err := x.Bundles.GetX509BundleForTrustDomain(h.domain)
	if err != nil {
		return fmt.Errorf("get workload bundle: %w", err)
	}
	roots, err := bundle.Marshal()
	if err != nil {
		return fmt.Errorf("marshal workload bundle: %w", err)
	}
	chain, key, err := x.SVIDs[0].Marshal()
	if err != nil {
		return fmt.Errorf("marshal workload certificate: %w", err)
	}
	svid, err := verify(h.domain, roots, chain, key)
	if err != nil {
		return err
	}
	if !bytes.Equal(roots, h.roots) {
		if err := publishRoots(h.sds, roots); err != nil {
			return fmt.Errorf("publish SPIRE roots: %w", err)
		}
		h.roots = roots
	}
	return h.publish(svid, chain, key)
}
