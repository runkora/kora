package egressgw

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Reporter bounds. A report that does not fit the queue, or fails every try, is dropped and logged.
const (
	objectReportQueue   = 1024
	objectReportTries   = 3
	objectReportTimeout = 5 * time.Second
	objectReportBackoff = time.Second
)

// runObjects records what a run created. *agents.Client satisfies it.
type runObjects interface {
	RecordRunObjects(ctx context.Context, bearer, runID string, req agentsclient.RecordRunObjectsRequest) error
}

// objectReport is the objects one request of a run created.
type objectReport struct {
	tenant, runID string
	objects       []agentsclient.RunSource
}

// ObjectReporter sends the objects runs create to kora-agents from a bounded
// queue (docs/adr/2026-12-07-run-linking.md, T5). The agent's request never
// waits on a report. A nil *ObjectReporter observes nothing.
type ObjectReporter struct {
	dst     runObjects
	token   func(context.Context) (string, error)
	logger  logging.Logger
	queue   chan objectReport
	backoff time.Duration
}

// NewObjectReporter reports to dst with the bearer from token. Run drains it.
func NewObjectReporter(dst runObjects, token func(context.Context) (string, error), logger logging.Logger) *ObjectReporter {
	return &ObjectReporter{dst: dst, token: token, logger: logger, queue: make(chan objectReport, objectReportQueue), backoff: objectReportBackoff}
}

// Run sends queued reports until ctx ends.
func (o *ObjectReporter) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-o.queue:
			o.send(ctx, r)
		}
	}
}

// enqueue queues a report and drops it when the queue is full.
func (o *ObjectReporter) enqueue(ctx context.Context, r objectReport) {
	select {
	case o.queue <- r:
	default:
		o.logger.Warn(ctx, "run object report dropped: queue full", logging.Field{Key: "run_id", Value: r.runID})
	}
}

// send tries a report up to objectReportTries times. A refusal is not retried.
func (o *ObjectReporter) send(ctx context.Context, r objectReport) {
	var err error
	for try := range objectReportTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(o.backoff << (try - 1)):
			}
		}
		err = o.sendOnce(ctx, r)
		if err == nil || errors.Is(err, agentsclient.ErrForbidden) || errors.Is(err, agentsclient.ErrRunNotFound) ||
			errors.Is(err, agentsclient.ErrUnexpectedStatus) {
			break
		}
	}
	if err != nil {
		o.logger.Warn(ctx, "run object report dropped", logging.Field{Key: "run_id", Value: r.runID}, logging.Field{Key: "error", Value: err.Error()})
	}
}

func (o *ObjectReporter) sendOnce(ctx context.Context, r objectReport) error {
	ctx, cancel := context.WithTimeout(ctx, objectReportTimeout)
	defer cancel()
	bearer, err := o.token(ctx)
	if err != nil {
		return err
	}
	return o.dst.RecordRunObjects(ctx, bearer, r.runID, agentsclient.RecordRunObjectsRequest{Tenant: r.tenant, Objects: r.objects})
}

// observation is one forwarded request whose result may name objects the run created.
type observation struct {
	reporter         *ObjectReporter
	ctx              context.Context
	kind             observedKind
	provider         string
	tenant, runID    string
	host, path       string
	request          *cappedBuffer
	reportedResponse sync.Once
}

// observe returns the observation of a request, nil when it creates nothing the
// gateway records or carries no per-run identity.
func (o *ObjectReporter) observe(ctx context.Context, r *http.Request, d Decision, host, tenant, runID string) *observation {
	if o == nil || runID == "" || tenant == "" {
		return nil
	}
	provider := connectionProvider(d.Connection)
	kind := observedKindOf(r, provider)
	if kind == 0 {
		return nil
	}
	return &observation{
		reporter: o, ctx: context.WithoutCancel(ctx), kind: kind, provider: provider, tenant: tenant, runID: runID,
		host: host, path: r.URL.Path, request: &cappedBuffer{limit: maxObservedRequest},
	}
}

// teeRequest copies the start of the request body. Only a push reads it.
func (ob *observation) teeRequest(body io.ReadCloser) io.ReadCloser {
	if ob == nil || ob.kind != observeGitPush || body == nil {
		return body
	}
	return readCloser{Reader: io.TeeReader(body, ob.request), Closer: body}
}

// watch copies the response body as the proxy relays it and parses the copy
// when the body is closed. The response reaches the agent unchanged.
func (ob *observation) watch(resp *http.Response) {
	if ob == nil || resp.Body == nil {
		return
	}
	buf := &cappedBuffer{limit: maxObservedResponse}
	status, encoding, body := resp.StatusCode, resp.Header.Get("Content-Encoding"), resp.Body
	resp.Body = readCloser{Reader: io.TeeReader(body, buf), Closer: closerFunc(func() error {
		err := body.Close()
		ob.reportedResponse.Do(func() { ob.report(status, encoding, buf) })
		return err
	})}
}

func (ob *observation) report(status int, encoding string, response *cappedBuffer) {
	if response.truncated || ob.request.truncated && ob.kind == observeGitPush {
		return
	}
	objects := observedObjects(ob.kind, ob.provider, ob.host, ob.path, status, encoding, ob.request.Bytes(), response.Bytes())
	if len(objects) > agentsclient.MaxRunSourcesPerRequest {
		objects = objects[:agentsclient.MaxRunSourcesPerRequest]
	}
	if len(objects) > 0 {
		ob.reporter.enqueue(ob.ctx, objectReport{tenant: ob.tenant, runID: ob.runID, objects: objects})
	}
}

// cappedBuffer keeps the first limit bytes written to it and notes whether more came.
type cappedBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room < len(p) {
		b.truncated = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

type readCloser struct {
	io.Reader
	io.Closer
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }
