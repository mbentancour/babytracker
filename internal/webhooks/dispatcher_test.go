package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/outbound"
)

// signBody is the function subscribers have to replicate, so it's worth
// pinning its exact output. Any change to the prefix or encoding breaks every
// deployed subscriber; the test here is the contract.
func TestSignBodyFormat(t *testing.T) {
	sig := signBody("super-secret-0123456789abcdef", []byte(`{"event":"x"}`))

	mac := hmac.New(sha256.New, []byte("super-secret-0123456789abcdef"))
	mac.Write([]byte(`{"event":"x"}`))
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if sig != want {
		t.Fatalf("signature mismatch\n got: %s\nwant: %s", sig, want)
	}
	if !strings.HasPrefix(sig, "sha256=") {
		t.Fatalf("missing sha256= prefix: %s", sig)
	}
}

func TestEventMatches(t *testing.T) {
	cases := []struct {
		sub, event string
		want       bool
	}{
		{"*", "feeding.created", true},
		{"", "feeding.created", true}, // empty defaults to match-all
		{"feeding.created", "feeding.created", true},
		{"feeding.created,sleep.created", "sleep.created", true},
		{"feeding.created, sleep.created", "sleep.created", true}, // whitespace tolerant
		{"feeding.created", "sleep.created", false},
		// Important: the DB query uses LIKE '%...%', which would match
		// "fed" inside "feeding.created". The code path must reject that.
		{"fed", "feeding.created", false},
	}
	for _, c := range cases {
		got := eventMatches(c.sub, c.event)
		if got != c.want {
			t.Errorf("eventMatches(%q, %q) = %v, want %v", c.sub, c.event, got, c.want)
		}
	}
}

// A webhook restored from another installation's backup carries a secret
// encrypted under that installation's key. What is stored is not the secret,
// and a delivery signed with it would look forged to the receiver: nothing is
// sent.
func TestDeliverySkipsASecretThatCannotBeDecrypted(t *testing.T) {
	if err := crypto.InitSecrets("the key of the installation the backup came from"); err != nil {
		t.Fatal(err)
	}
	stored := crypto.EncryptSecret("super-secret-0123456789abcdef")
	if err := crypto.InitSecrets("the key of this installation"); err != nil {
		t.Fatal(err)
	}

	requests := 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer receiver.Close()

	d := &Dispatcher{client: receiver.Client()}
	d.deliver(models.Webhook{ID: 1, URL: receiver.URL, Events: "*", Secret: crypto.DecryptSecret(stored)},
		[]byte(`{"event":"feeding.created"}`), "feeding.created")
	if requests != 0 {
		t.Fatalf("%d deliveries signed with a secret that could not be decrypted", requests)
	}
}

var thisMachine = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}

// pauses sets how long a failed delivery waits before each further attempt.
func pauses(t *testing.T, between ...time.Duration) {
	t.Helper()
	saved := deliveryRetries
	deliveryRetries = between
	t.Cleanup(func() { deliveryRetries = saved })
}

// A webhook's URL is something a user typed. The delivery goes where it leads
// only if that is somewhere webhooks are sent: the network, not this machine.
func TestDeliveryStaysWithinReach(t *testing.T) {
	pauses(t, 3*time.Second)
	const secret = "super-secret-0123456789abcdef"
	body := []byte(`{"event":"feeding.created"}`)

	var requests atomic.Int32
	var signature, received atomic.Value
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		got, _ := io.ReadAll(r.Body)
		received.Store(string(got))
		signature.Store(r.Header.Get("X-Webhook-Signature"))
	}))
	defer receiver.Close()
	hook := models.Webhook{ID: 1, URL: receiver.URL, Events: "*", Secret: secret}

	d := &Dispatcher{client: deliveryClient(outbound.Policy{Private: true})}
	start := time.Now()
	if status := d.send(hook, body, "feeding.created"); status != 0 {
		t.Errorf("status %d for a delivery to this machine, want none", status)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d requests were made to this machine", n)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("a delivery that cannot be made was tried again (%s)", waited)
	}

	// Listed, the same address gets the delivery, signed as ever.
	d = &Dispatcher{client: deliveryClient(outbound.Policy{Private: true, Also: thisMachine})}
	if status := d.send(hook, body, "feeding.created"); status != http.StatusOK {
		t.Fatalf("status %d with the address listed, want 200", status)
	}
	if requests.Load() != 1 || received.Load() != string(body) || signature.Load() != signBody(secret, body) {
		t.Errorf("delivery: %d requests, body %q, signature %q", requests.Load(), received.Load(), signature.Load())
	}
}

// A receiver that answers with a redirect has answered. The event, with its
// signature, is not sent on to wherever the redirect points.
func TestDeliveryDoesNotFollowRedirects(t *testing.T) {
	pauses(t)
	var elsewhereRequests atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhereRequests.Add(1)
	}))
	defer elsewhere.Close()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	defer receiver.Close()

	d := &Dispatcher{client: deliveryClient(outbound.Policy{Private: true, Also: thisMachine})}
	status := d.send(models.Webhook{ID: 1, URL: receiver.URL, Events: "*", Secret: "super-secret-0123456789abcdef"},
		[]byte(`{"event":"feeding.created"}`), "feeding.created")
	if status != http.StatusTemporaryRedirect {
		t.Errorf("status %d, want the redirect itself (307)", status)
	}
	if n := elsewhereRequests.Load(); n != 0 {
		t.Errorf("%d requests followed the redirect", n)
	}
}
