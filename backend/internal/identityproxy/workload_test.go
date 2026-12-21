package identityproxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spiffe/go-spiffe/v2/workloadapi"
)

type leafCounter struct{ updates int }

func (w *leafCounter) OnX509ContextUpdate(*workloadapi.X509Context) { w.updates++ }
func (*leafCounter) OnX509ContextWatchError(error)                  {}

func TestWatchCertificate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "leaf")
		w := &leafCounter{}
		if err := WatchCertificate(t.Context(), path, w); err == nil {
			t.Fatal("accepted absent initial leaf")
		}
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		publish := func(n int64) {
			cert := &x509.Certificate{SerialNumber: big.NewInt(n), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Minute), URIs: []*url.URL{{Scheme: "spiffe", Host: "demo.test", Path: "/system/api"}}}
			der, e := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
				t.Fatal(e)
			}
		}
		tick := func() { time.Sleep(time.Second); synctest.Wait() }
		publish(1)
		done := make(chan error, 1)
		go func() { done <- WatchCertificate(t.Context(), path, w) }()
		synctest.Wait()
		tick()
		if w.updates != 1 {
			t.Fatalf("identical leaf updates = %d", w.updates)
		}
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
		tick()
		publish(2)
		tick()
		if w.updates != 2 {
			t.Fatalf("rotation updates = %d", w.updates)
		}
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
		tick()
		tick()
		select {
		case <-done:
			t.Fatal("stopped too early")
		default:
		}
		tick()
		if err = <-done; err == nil {
			t.Fatal("ignored persistent read failure")
		}
	})
}
