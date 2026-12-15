package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Settings says why an installation cannot update itself in the user's
// language, which it picks by the reason's code; the English sentence is what
// it falls back on. So the two have to come together: a reason without a code
// would be shown in English, and a code without a reason would tell other API
// clients nothing.
//
// Which reason this machine gives depends on the machine (none where systemd
// is present and the test binary's directory is writable, as in CI), so this
// checks what holds for all of them.
func TestVersionInfoGivesACodeWithItsReason(t *testing.T) {
	rec := httptest.NewRecorder()
	NewSystemHandler().VersionInfo(rec, httptest.NewRequest(http.MethodGet, "/api/system/version", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var got struct {
		SelfUpdate *bool   `json:"self_update"`
		Reason     *string `json:"self_update_reason"`
		Code       *string `json:"self_update_code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer is not JSON: %v\n%s", err, rec.Body.String())
	}
	if got.SelfUpdate == nil || got.Reason == nil || got.Code == nil {
		t.Fatalf("answer lacks self_update, self_update_reason or self_update_code: %s", rec.Body.String())
	}

	if *got.SelfUpdate != (*got.Code == "") {
		t.Errorf("self_update = %v with code %q: it can update itself exactly when nothing blocks it", *got.SelfUpdate, *got.Code)
	}
	if (*got.Code == "") != (*got.Reason == "") {
		t.Errorf("code %q with reason %q: one is empty and the other is not", *got.Code, *got.Reason)
	}

	// The codes Settings has a translation for.
	switch *got.Code {
	case "", "no_systemd", "binary_not_found", "binary_dir_not_writable":
	default:
		t.Errorf("code %q is not one Settings translates", *got.Code)
	}

	// The update itself is refused for the same reason, by the same test.
	if reason := selfUpdateReason(); reason != *got.Reason {
		t.Errorf("selfUpdateReason() = %q, but the version answer says %q", reason, *got.Reason)
	}
}
