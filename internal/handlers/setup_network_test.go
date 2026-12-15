package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbentancour/babytracker/internal/config"
)

// ran is one program the setup handler started.
type ran struct {
	stdin string
	name  string
	args  []string
}

// setupHandler is a SetupHandler in setup mode whose programs are answered by
// respond instead of being started.
func setupHandler(t *testing.T, respond func(ran) ([]byte, error)) (*SetupHandler, *[]ran) {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.SetSetupMode(true)
	h := NewSetupHandler(cfg, nil)
	var calls []ran
	h.run = func(_ context.Context, stdin string, name string, args ...string) ([]byte, error) {
		call := ran{stdin: stdin, name: name, args: args}
		calls = append(calls, call)
		if respond == nil {
			return nil, nil
		}
		return respond(call)
	}
	return h, &calls
}

func postSetup(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// The arguments of a program are there for every account on the device to
// read, and sudo writes them to its log. The Wi-Fi password reaches the
// setup script on its standard input instead.
func TestWifiPasswordIsNotAnArgument(t *testing.T) {
	const password = "correct horse battery"
	const script = "/usr/local/bin/babytracker-setup-wifi.sh"

	cases := []struct {
		body  string
		args  []string
		stdin string
	}{
		{`{"ssid":"Home","password":"` + password + `"}`,
			[]string{script, "Home", "-"}, password + "\n"},
		{`{"ssid":"Home","password":"` + password + `","address":"192.168.1.50/24","gateway":"192.168.1.1","dns":"1.1.1.1,8.8.8.8"}`,
			[]string{script, "Home", "-", "192.168.1.50/24", "192.168.1.1", "1.1.1.1,8.8.8.8"}, password + "\n"},
		{`{"ssid":"Cafe"}`,
			[]string{script, "Cafe", ""}, ""},
	}
	for _, c := range cases {
		h, calls := setupHandler(t, nil)
		if rec := postSetup(h.WifiConnect, c.body); rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d (body: %s)", c.body, rec.Code, rec.Body.String())
		}
		// The script first; what follows only reports the new address.
		if len(*calls) == 0 {
			t.Fatalf("%s: no program was started", c.body)
		}
		got := (*calls)[0]
		if got.name != "sudo" || !reflect.DeepEqual(got.args, c.args) {
			t.Errorf("%s: started %s %q, want sudo %q", c.body, got.name, got.args, c.args)
		}
		if got.stdin != c.stdin {
			t.Errorf("%s: standard input %q, want %q", c.body, got.stdin, c.stdin)
		}
		for _, call := range *calls {
			if strings.Contains(strings.Join(call.args, " "), password) {
				t.Errorf("%s: the password is an argument of %s %q", c.body, call.name, call.args)
			}
		}
	}
}

// What a failed script printed stays on the device. Setup has no sign-in, and
// the output of a root script is not for whoever happens to be on the setup
// network.
func TestSetupScriptOutputStaysOnTheDevice(t *testing.T) {
	const output = "Error: 802-11-wireless-security.psk: property is invalid (secret detail)"
	fails := func(ran) ([]byte, error) { return []byte(output), errors.New("exit status 4") }

	h, _ := setupHandler(t, fails)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"wifi":     postSetup(h.WifiConnect, `{"ssid":"Home","password":"correct horse battery"}`),
		"ethernet": postSetup(h.EthernetSetup, `{"mode":"dhcp"}`),
	} {
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: got %d, want 500", name, rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(body, "secret detail") || strings.Contains(body, "psk") || strings.Contains(body, "exit status") {
			t.Errorf("%s: the reply carries the script's output: %s", name, body)
		}
	}
}

// The scripts run as root on values from a request anyone on the setup
// network can send. They get names and addresses, or they are not started.
func TestSetupInputIsCheckedBeforeAScriptRuns(t *testing.T) {
	h, calls := setupHandler(t, nil)
	long := strings.Repeat("a", 65)
	for _, body := range []string{
		`{"ssid":"` + strings.Repeat("a", 33) + `","password":"correct horse battery"}`,
		`{"ssid":"Home\nNetwork","password":"correct horse battery"}`,
		`{"ssid":"Home","password":"correct horse\nbattery"}`,
		`{"ssid":"Home","password":"correct\u0000horse"}`,
		`{"ssid":"Home","password":"` + long + `"}`,
		`{"ssid":"Home","password":"correct horse battery","address":"192.168.1.50","gateway":"192.168.1.1"}`,
		`{"ssid":"Home","password":"correct horse battery","address":"192.168.1.50/24","gateway":"the router"}`,
		`{"ssid":"Home","password":"correct horse battery","address":"192.168.1.50/24"}`,
		`{"ssid":"Home","password":"correct horse battery","address":"192.168.1.50/24","gateway":"192.168.1.1","dns":"1.1.1.1;reboot"}`,
		`{"ssid":"Home","password":"correct horse battery","address":"$(reboot)/24","gateway":"192.168.1.1"}`,
	} {
		if rec := postSetup(h.WifiConnect, body); rec.Code != http.StatusBadRequest {
			t.Errorf("wifi %s: got %d, want 400", body, rec.Code)
		}
	}
	for _, body := range []string{
		`{"mode":"static","address":"192.168.1.50","gateway":"192.168.1.1"}`,
		`{"mode":"static","address":"192.168.1.50/24","gateway":"192.168.1.1 --help"}`,
		`{"mode":"static","address":"192.168.1.50/24","gateway":"192.168.1.1","dns":"dns.example"}`,
		`{"mode":"static","address":"192.168.1.50/24"}`,
		`{"mode":"something else"}`,
		`{}`,
	} {
		if rec := postSetup(h.EthernetSetup, body); rec.Code != http.StatusBadRequest {
			t.Errorf("ethernet %s: got %d, want 400", body, rec.Code)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("programs were started for requests that were refused: %+v", *calls)
	}

	// What the setup screens send goes through.
	for _, body := range []string{
		`{"mode":"dhcp"}`,
		`{"mode":"static","address":"192.168.1.50/24","gateway":"192.168.1.1","dns":"1.1.1.1, 8.8.8.8"}`,
		`{"mode":"static","address":"fd12:3456::50/64","gateway":"fd12:3456::1","dns":""}`,
	} {
		if rec := postSetup(h.EthernetSetup, body); rec.Code != http.StatusOK {
			t.Errorf("ethernet %s: got %d, want 200 (body: %s)", body, rec.Code, rec.Body.String())
		}
	}
	if rec := postSetup(h.WifiConnect, `{"ssid":"Café Ñandú 5G","password":"pässword with spaces"}`); rec.Code != http.StatusOK {
		t.Errorf("wifi with a name and password outside ASCII: got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

// The status endpoint takes no sign-in and looks at the network by starting
// nmcli. However often it is asked, it looks once in a while and answers the
// rest from that.
func TestSetupStatusLooksAtTheNetworkOnceInAWhile(t *testing.T) {
	nmcli := func(call ran) ([]byte, error) {
		switch args := strings.Join(call.args, " "); {
		case strings.Contains(args, "general"):
			return []byte("connected\n"), nil
		case strings.Contains(args, "device status"):
			return []byte("eth0:ethernet:connected\nwlan0:wifi:disconnected\nlo:loopback:unmanaged\n"), nil
		case strings.Contains(args, "device show eth0"):
			return []byte("IP4.ADDRESS[1]:192.168.1.50/24\n"), nil
		}
		return nil, errors.New("unexpected: " + call.name + " " + strings.Join(call.args, " "))
	}
	h, calls := setupHandler(t, nmcli)

	status := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		h.Status(rec, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status: got %d (body: %s)", rec.Code, rec.Body.String())
		}
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	want := map[string]any{
		"setup_mode": true, "connected": true, "wifi_connected": true,
		"has_ethernet": true, "ethernet_up": true, "ethernet_ip": "192.168.1.50", "has_wifi": true,
	}
	for i := 0; i < 20; i++ {
		if got := status(); !reflect.DeepEqual(got, want) {
			t.Fatalf("status = %v, want %v", got, want)
		}
	}
	if n := len(*calls); n != 3 {
		t.Fatalf("20 requests started nmcli %d times, want the 3 of one look", n)
	}

	// Later, it looks again.
	h.statusAt = time.Now().Add(-2 * statusMaxAge)
	status()
	if n := len(*calls); n != 6 {
		t.Errorf("a request after a while: nmcli started %d times in all, want 6", n)
	}
}

// The real thing behind run: what is given as standard input is what the
// program reads, and its output comes back.
func TestRunProgramFeedsStandardInput(t *testing.T) {
	out, err := runProgram(context.Background(), "correct horse battery\n", "sh", "-c", `IFS= read -r line; echo "read: $line"; echo "args: $*"`, "sh", "Home")
	if err != nil {
		t.Fatalf("%v (output: %s)", err, out)
	}
	if got := string(out); got != "read: correct horse battery\nargs: Home\n" {
		t.Errorf("output %q", got)
	}
}
