package handlers

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbentancour/babytracker/internal/middleware"
)

func TestFileNamePart(t *testing.T) {
	for name, want := range map[string]string{
		"Ada":                    "Ada",
		"Mary Ann":               "Mary_Ann",
		"O'Brien-Smith_2":        "O_Brien-Smith_2",
		"Zoë":                    "Zoë",
		"Zoë":                   "Zoë", // the same name, with the dots as a separate mark
		"太郎":                     "太郎",
		`Ada"; filename="x.html`: "Ada___filename__x_html",
		"../../etc/passwd":       "______etc_passwd",
		"a\r\nSet-Cookie: x=1":   "a__Set-Cookie__x_1",
		"a\x00b\x7fc":            "a_b_c",
		"":                       "child",
		"   ":                    "child",
		`"/\`:                    "child",
		"___":                    "child",
	} {
		if got := fileNamePart(name); got != want {
			t.Errorf("fileNamePart(%q) = %q, want %q", name, got, want)
		}
	}
}

// The export's file name has the child's name in it, and the name is
// whatever somebody typed. Whatever that was, the header says one thing: a
// download with one file name.
func TestExportNamesItsFileSafely(t *testing.T) {
	db := setupDB(t)
	h := NewExportHandler(db)
	admin := mkUser(t, db, "admin", true)
	today := time.Now().Format("2006-01-02")

	// The settings screen takes the file name from the header this way.
	inQuotes := regexp.MustCompile(`filename="(.+)"`)

	for name, want := range map[string]string{
		"Ada":                       "babytracker_Ada_" + today + ".csv",
		`Ada"; filename="evil.html`: "babytracker_Ada___filename__evil_html_" + today + ".csv",
		`x.csv"; size=1; y="`:       "babytracker_x_csv___size_1__y___" + today + ".csv",
		"Zoë":                       "babytracker_Zoë_" + today + ".csv",
	} {
		child := mkChild(t, db, name)
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/export/csv?child=%d&type=feedings", child), nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, admin))
		rec := httptest.NewRecorder()
		h.ExportCSV(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: got %d (body: %s)", name, rec.Code, rec.Body.String())
		}

		header := rec.Header().Get("Content-Disposition")
		if header != `attachment; filename="`+want+`"` {
			t.Errorf("%q: header is %s, want the file name %s", name, header, want)
		}
		if strings.Count(header, `"`) != 2 {
			t.Errorf("%q: the header has more than its two quotes: %s", name, header)
		}
		disposition, params, err := mime.ParseMediaType(header)
		if err != nil || disposition != "attachment" || len(params) != 1 || params["filename"] != want {
			t.Errorf("%q: the header reads as %q %v (%v), want an attachment named %s", name, disposition, params, err, want)
		}
		if m := inQuotes.FindStringSubmatch(header); m == nil || m[1] != want {
			t.Errorf("%q: the settings screen would save the file as %q, want %s", name, m, want)
		}
	}
}
