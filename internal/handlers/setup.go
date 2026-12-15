package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

// setupScriptTimeout bounds how long a wifi/ethernet handover script may run
// before we abandon it. NetworkManager can block for a long time on a
// misconfigured static IP or unreachable gateway; without this the HTTP
// handler would hang indefinitely and the captive portal would appear dead.
const setupScriptTimeout = 2 * time.Minute

// statusMaxAge is how long a look at the network interfaces is reused. The
// status endpoint takes no sign-in and each look starts up to three nmcli
// processes.
const statusMaxAge = 2 * time.Second

type SetupHandler struct {
	cfg *config.Config
	db  *sqlx.DB

	// run starts a program with stdin as its standard input and returns its
	// combined output. Tests put their own in its place.
	run func(ctx context.Context, stdin string, name string, args ...string) ([]byte, error)

	statusMu sync.Mutex
	statusAt time.Time
	status   map[string]any
}

func NewSetupHandler(cfg *config.Config, db *sqlx.DB) *SetupHandler {
	return &SetupHandler{cfg: cfg, db: db, run: runProgram}
}

func runProgram(ctx context.Context, stdin string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd.CombinedOutput()
}

// output runs a program for what it prints.
func (h *SetupHandler) output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return h.run(ctx, "", name, args...)
}

// RequireSetupMode is middleware that blocks requests unless setup mode is active.
func (h *SetupHandler) RequireSetupMode(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.cfg.IsSetupMode() {
			pagination.WriteError(w, http.StatusNotFound, "not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Status returns the current setup state, including which network interfaces
// are present and their connectivity status.
func (h *SetupHandler) Status(w http.ResponseWriter, r *http.Request) {
	// One look at a time, reused for a moment: however often the portal or
	// anyone else on the setup network asks, nmcli is not started more often
	// than that.
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	if h.status == nil || time.Since(h.statusAt) > statusMaxAge {
		h.status = h.networkStatus()
		h.statusAt = time.Now()
	}
	pagination.WriteJSON(w, http.StatusOK, h.status)
}

// networkStatus asks NetworkManager which interfaces there are and whether
// they are connected.
func (h *SetupHandler) networkStatus() map[string]any {
	// A hung nmcli must not hold up everyone waiting for the answer. The
	// answer is shared, so it does not end with one caller's request either.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	connected := false
	out, err := h.output(ctx, "nmcli", "-t", "-f", "STATE", "general")
	if err == nil {
		connected = strings.Contains(string(out), "connected")
	}

	// Detect interfaces and their state
	hasEthernet := false
	ethernetUp := false
	ethernetIP := ""
	hasWifi := false

	devOut, err := h.output(ctx, "nmcli", "-t", "-f", "DEVICE,TYPE,STATE", "device", "status")
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(devOut)), "\n") {
			parts := strings.SplitN(line, ":", 3)
			if len(parts) < 3 {
				continue
			}
			device, typ, state := parts[0], parts[1], parts[2]
			switch typ {
			case "ethernet":
				hasEthernet = true
				if state == "connected" {
					ethernetUp = true
					ipOut, _ := h.output(ctx, "nmcli", "-t", "-f", "IP4.ADDRESS", "device", "show", device)
					for _, l := range strings.Split(string(ipOut), "\n") {
						if strings.HasPrefix(l, "IP4.ADDRESS") {
							ethernetIP = strings.TrimPrefix(strings.SplitN(l, ":", 2)[1], "")
							ethernetIP = strings.SplitN(ethernetIP, "/", 2)[0]
							break
						}
					}
				}
			case "wifi":
				hasWifi = true
			}
		}
	}

	return map[string]any{
		"setup_mode":     h.cfg.IsSetupMode(),
		"connected":      connected,
		"wifi_connected": connected, // backward compat
		"has_ethernet":   hasEthernet,
		"ethernet_up":    ethernetUp,
		"ethernet_ip":    ethernetIP,
		"has_wifi":       hasWifi,
	}
}

type wifiNetwork struct {
	SSID     string `json:"ssid"`
	Signal   string `json:"signal"`
	Security string `json:"security"`
}

// WifiScan returns available Wi-Fi networks.
func (h *SetupHandler) WifiScan(w http.ResponseWriter, r *http.Request) {
	// Cap scan + list at 20s combined: nmcli can hang waiting on a driver
	// that's in the middle of a scan cycle.
	scanCtx, scanCancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer scanCancel()

	// Trigger a fresh scan first (ignore errors, scan may already be in progress)
	h.output(scanCtx, "nmcli", "dev", "wifi", "rescan")

	out, err := h.output(scanCtx, "nmcli", "-t", "-f", "SSID,SIGNAL,SECURITY", "dev", "wifi", "list")
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to scan Wi-Fi networks")
		return
	}

	seen := make(map[string]bool)
	var networks []wifiNetwork
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) < 3 || parts[0] == "" {
			continue
		}
		ssid := parts[0]
		if seen[ssid] {
			continue
		}
		seen[ssid] = true
		networks = append(networks, wifiNetwork{
			SSID:     ssid,
			Signal:   parts[1],
			Security: parts[2],
		})
	}

	pagination.WriteJSON(w, http.StatusOK, networks)
}

type wifiConnectRequest struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	// Optional static IP config; empty means DHCP
	Address string `json:"address,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// WifiConnect connects to a Wi-Fi network and completes setup.
func (h *SetupHandler) WifiConnect(w http.ResponseWriter, r *http.Request) {
	var req wifiConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.SSID == "" {
		pagination.WriteError(w, http.StatusBadRequest, "ssid is required")
		return
	}

	if problem := checkNetworkInput(req.SSID, req.Password, req.Address, req.Gateway, req.DNS); problem != "" {
		pagination.WriteError(w, http.StatusBadRequest, problem)
		return
	}

	// Call the setup-wifi script with sudo. Trailing args are optional static
	// config. The password goes to the script's standard input: arguments
	// are in the process list and in sudo's log for everyone on the device
	// to read. "-" in its place tells the script to read it from there.
	passwordArg, stdin := "", ""
	if req.Password != "" {
		passwordArg, stdin = "-", req.Password+"\n"
	}
	args := []string{"/usr/local/bin/babytracker-setup-wifi.sh", req.SSID, passwordArg}
	if req.Address != "" && req.Gateway != "" {
		args = append(args, req.Address, req.Gateway, req.DNS)
	}
	ctx, cancel := context.WithTimeout(r.Context(), setupScriptTimeout)
	defer cancel()
	output, err := h.run(ctx, stdin, "sudo", args...)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			pagination.WriteError(w, http.StatusGatewayTimeout, "wifi setup timed out")
			return
		}
		slog.Error("wifi setup failed", "error", err, "output", string(output))
		pagination.WriteError(w, http.StatusInternalServerError, "failed to connect: check the network name and password")
		return
	}

	pagination.WriteJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Wi-Fi connected. BabyTracker is now available on your network.",
		"ip":      detectLANIP(),
		"hostname": detectHostname(),
	})
}

type ethernetRequest struct {
	Mode    string `json:"mode"`              // "dhcp" or "static"
	Address string `json:"address,omitempty"` // e.g. "192.168.1.50/24"
	Gateway string `json:"gateway,omitempty"` // e.g. "192.168.1.1"
	DNS     string `json:"dns,omitempty"`     // e.g. "1.1.1.1,8.8.8.8"
}

// EthernetSetup finishes setup using the ethernet connection. With mode=dhcp,
// nothing changes (NetworkManager already auto-acquired an address). With
// mode=static, the wired connection is reconfigured before the AP is torn down.
func (h *SetupHandler) EthernetSetup(w http.ResponseWriter, r *http.Request) {
	var req ethernetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}

	if req.Mode != "dhcp" && req.Mode != "static" {
		pagination.WriteError(w, http.StatusBadRequest, "mode must be dhcp or static")
		return
	}
	args := []string{"/usr/local/bin/babytracker-setup-ethernet.sh", req.Mode}
	if req.Mode == "static" {
		if req.Address == "" || req.Gateway == "" {
			pagination.WriteError(w, http.StatusBadRequest, "address and gateway required for static")
			return
		}
		if problem := checkNetworkInput("", "", req.Address, req.Gateway, req.DNS); problem != "" {
			pagination.WriteError(w, http.StatusBadRequest, problem)
			return
		}
		args = append(args, req.Address, req.Gateway, req.DNS)
	}

	ctx, cancel := context.WithTimeout(r.Context(), setupScriptTimeout)
	defer cancel()
	output, err := h.run(ctx, "", "sudo", args...)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			pagination.WriteError(w, http.StatusGatewayTimeout, "ethernet setup timed out")
			return
		}
		slog.Error("ethernet setup failed", "error", err, "output", string(output))
		pagination.WriteError(w, http.StatusInternalServerError, "ethernet setup failed")
		return
	}

	pagination.WriteJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"message":  "Ethernet configured. BabyTracker is now available on your network.",
		"ip":       detectLANIP(),
		"hostname": detectHostname(),
	})
}

// checkNetworkInput returns what is wrong with the values a setup request
// hands to the scripts that run as root, or "". Anyone on the setup network
// can send them, so they are what they claim to be before they get there:
// names without control characters, addresses that parse.
func checkNetworkInput(ssid, password, address, gateway, dns string) string {
	if len(ssid) > 32 || hasControl(ssid) {
		return "ssid must be at most 32 bytes of printable characters"
	}
	if len(password) > 64 || hasControl(password) {
		return "password must be at most 64 printable characters"
	}
	if address == "" && gateway == "" {
		return "" // DHCP: the DNS servers are not used either
	}
	if _, err := netip.ParsePrefix(address); err != nil {
		return "address must be an IP address with a prefix length, like 192.168.1.50/24"
	}
	if _, err := netip.ParseAddr(gateway); err != nil {
		return "gateway must be an IP address"
	}
	for _, server := range strings.Split(dns, ",") {
		if server = strings.TrimSpace(server); server == "" {
			continue
		}
		if _, err := netip.ParseAddr(server); err != nil {
			return "dns must be IP addresses separated by commas"
		}
	}
	return ""
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

// detectLANIP returns the first non-loopback, non-wireless IPv4 address.
// Used to tell the user where to reach the device after setup completes.
func detectLANIP() string {
	out, err := exec.Command("ip", "-4", "-o", "addr", "show", "scope", "global").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		dev := fields[1]
		if dev == "lo" || strings.HasPrefix(dev, "wl") {
			// Prefer ethernet over wifi, but fall back to wifi if that's all there is
			continue
		}
		addr := strings.SplitN(fields[3], "/", 2)[0]
		return addr
	}
	// Second pass: accept wifi if no ethernet was found
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[1] == "lo" {
			continue
		}
		return strings.SplitN(fields[3], "/", 2)[0]
	}
	return ""
}

func detectHostname() string {
	out, err := exec.Command("hostname").Output()
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(out))
	if h == "" {
		return ""
	}
	return h + ".local"
}

// Complete marks setup as done by removing the flag file. The Pi's
// setup-wifi.sh / setup-ethernet.sh scripts remove this flag themselves at
// the end of a successful network handover, so this endpoint is primarily
// a safety net.
//
// Gated on "at least one user already exists" because during first-boot the
// captive portal is unauthenticated — without this gate an attacker on the
// setup AP could disable setup mode before the owner creates their admin
// account, potentially racing to create their own admin first.
func (h *SetupHandler) Complete(w http.ResponseWriter, r *http.Request) {
	count, err := models.CountUsers(h.db)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to check users")
		return
	}
	if count == 0 {
		pagination.WriteError(w, http.StatusForbidden, "cannot complete setup before creating the first user account")
		return
	}

	// Flip the in-memory flag first so a concurrent request can't slip
	// through setup-only routes between the file removal and the flag update.
	h.cfg.SetSetupMode(false)
	flagFile := filepath.Join(h.cfg.DataDir, ".needs-setup")
	if err := os.Remove(flagFile); err != nil && !os.IsNotExist(err) {
		h.cfg.SetSetupMode(true) // restore
		pagination.WriteError(w, http.StatusInternalServerError, "failed to complete setup")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}
