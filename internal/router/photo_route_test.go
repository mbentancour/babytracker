package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
)

// Enough of each format for its type to be recognised.
var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	htmlBytes = []byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>")
)

// photoEnv is a router over a fresh database with two children and a photos
// directory, plus what the photo tests keep doing to it.
type photoEnv struct {
	t      *testing.T
	db     *sqlx.DB
	cfg    *config.Config
	h      http.Handler
	dir    string
	admin  string
	childA int
	childB int
}

func newPhotoEnv(t *testing.T) *photoEnv {
	t.Helper()
	db := routerTestDB(t)
	cfg, admin := importTestAdmin(t, db)
	e := &photoEnv{t: t, db: db, cfg: cfg, h: New(db, cfg), dir: cfg.PhotosDir(), admin: admin}
	if err := os.MkdirAll(e.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	e.childA, e.childB = e.child("Aria"), e.child("Bo")
	return e
}

func (e *photoEnv) do(req *http.Request, token string) (int, []byte) {
	e.t.Helper()
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// send makes a JSON request and decodes a JSON object answer, if there is one.
func (e *photoEnv) send(token, method, path, body string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	code, raw := e.do(req, token)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return code, out
}

// upload posts one file the way a browser form does. declaredType is what the
// client claims the file is.
func (e *photoEnv) upload(token, path, field, filename, declaredType string, content []byte, fields map[string]string) (int, map[string]any) {
	e.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
	header.Set("Content-Type", declaredType)
	part, err := mw.CreatePart(header)
	if err != nil {
		e.t.Fatal(err)
	}
	part.Write(content)
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	code, raw := e.do(req, token)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return code, out
}

// fetch asks for a photo by name, escaped the way encodeURIComponent does it.
func (e *photoEnv) fetch(token, name string) int {
	e.t.Helper()
	code, _ := e.do(httptest.NewRequest(http.MethodGet, "/api/media/photos/"+encodeURIComponent(name), nil), token)
	return code
}

// encodeURIComponent escapes a path segment as the browser function of that
// name does: everything but A-Z a-z 0-9 - _ . ! ~ * ' ( ).
func encodeURIComponent(s string) string {
	escaped := url.QueryEscape(s)
	for _, r := range []struct{ from, to string }{
		{"+", "%20"}, {"%21", "!"}, {"%27", "'"}, {"%28", "("}, {"%29", ")"}, {"%2A", "*"}, {"%7E", "~"},
	} {
		escaped = strings.ReplaceAll(escaped, r.from, r.to)
	}
	return escaped
}

func (e *photoEnv) child(name string) int {
	e.t.Helper()
	code, out := e.send(e.admin, http.MethodPost, "/api/children/", `{"first_name":"`+name+`","birth_date":"2026-01-01"}`)
	id, _ := out["id"].(float64)
	if code != http.StatusCreated || id == 0 {
		e.t.Fatalf("POST /api/children/ for %s = %d %v", name, code, out)
	}
	return int(id)
}

// user adds a user and returns an access token for them. access maps a child
// to the name of the role the user has for it.
func (e *photoEnv) user(name string, access map[int]string) string {
	e.t.Helper()
	var id int
	if err := e.db.Get(&id, `INSERT INTO users (username, password_hash, is_admin) VALUES ($1, 'x', false) RETURNING id`, name); err != nil {
		e.t.Fatal(err)
	}
	for childID, role := range access {
		res, err := e.db.Exec(`INSERT INTO user_children (user_id, child_id, role_id) SELECT $1, $2, id FROM roles WHERE name = $3`, id, childID, role)
		if err != nil {
			e.t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			e.t.Fatalf("no role named %q", role)
		}
	}
	token, err := crypto.GenerateAccessToken(e.cfg.JWTSecret, id, name, false, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return token
}

// role adds a role with the given access levels by feature.
func (e *photoEnv) role(name string, levels map[string]string) {
	e.t.Helper()
	var id int
	if err := e.db.Get(&id, `INSERT INTO roles (name) VALUES ($1) RETURNING id`, name); err != nil {
		e.t.Fatal(err)
	}
	for feature, level := range levels {
		if _, err := e.db.Exec(`INSERT INTO role_permissions (role_id, feature, access_level) VALUES ($1, $2, $3)`, id, feature, level); err != nil {
			e.t.Fatal(err)
		}
	}
}

// photoEntry describes one kind of entry that can carry a photo: its URL
// name, its table, and the columns a row cannot do without.
type photoEntry struct{ path, table, columns, values string }

var photoEntries = []photoEntry{
	{"bmi", "bmi", "date, bmi", "CURRENT_DATE, 15"},
	{"changes", "changes", "time", "NOW()"},
	{"feedings", "feedings", "start_time, end_time", "NOW(), NOW()"},
	{"head-circumference", "head_circumference", "date, head_circumference", "CURRENT_DATE, 40"},
	{"height", "height", "date, height", "CURRENT_DATE, 60"},
	{"medications", "medications", "time, name", "NOW(), 'x'"},
	{"milestones", "milestones", "date, title", "CURRENT_DATE, 'x'"},
	{"notes", "notes", "time, note", "NOW(), 'x'"},
	{"pumping", "pumping", "start_time, end_time", "NOW(), NOW()"},
	{"sleep", "sleep", "start_time, end_time", "NOW(), NOW()"},
	{"temperature", "temperature", "time, temperature", "NOW(), 37"},
	{"tummy-times", "tummy_times", "start_time, end_time", "NOW(), NOW()"},
	{"weight", "weight", "date, weight", "CURRENT_DATE, 4"},
}

// entry inserts a row of the given kind for a child and returns its id.
func (e *photoEnv) entry(kind photoEntry, childID int) int {
	e.t.Helper()
	var id int
	query := fmt.Sprintf(`INSERT INTO %s (child_id, %s) VALUES ($1, %s) RETURNING id`, kind.table, kind.columns, kind.values)
	if err := e.db.Get(&id, query, childID); err != nil {
		e.t.Fatalf("insert into %s: %v", kind.table, err)
	}
	return id
}

func (e *photoEnv) feeding(childID int) int {
	return e.entry(photoEntries[2], childID)
}

// entryPhoto uploads a photo for an entry and returns the stored name.
func (e *photoEnv) entryPhoto(token string, kind photoEntry, id int) string {
	e.t.Helper()
	path := fmt.Sprintf("/api/%s/%d/photo", kind.path, id)
	code, out := e.upload(token, path, "photo", "p.png", "image/png", pngBytes, nil)
	name, _ := out["photo"].(string)
	if code != http.StatusOK || name == "" {
		e.t.Fatalf("POST %s = %d %v", path, code, out)
	}
	return name
}

// galleryPhoto uploads a photo to a child's gallery and returns its id and
// stored name.
func (e *photoEnv) galleryPhoto(token string, childID int) (int, string) {
	e.t.Helper()
	path := "/api/photos/?child=" + itoa(childID)
	code, out := e.upload(token, path, "photos", "p.png", "image/png", pngBytes, map[string]string{"child": itoa(childID)})
	photos, _ := out["photos"].([]any)
	if code != http.StatusCreated || len(photos) != 1 {
		e.t.Fatalf("POST %s = %d %v", path, code, out)
	}
	photo := photos[0].(map[string]any)
	return int(photo["id"].(float64)), photo["filename"].(string)
}

// tag sets a photo's tags as seen from one child's gallery.
func (e *photoEnv) tag(token string, fromChild int, name string, childIDs ...int) int {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"filename": name, "child_ids": childIDs})
	code, _ := e.send(token, http.MethodPost, "/api/gallery/tag?child="+itoa(fromChild), string(body))
	return code
}

// gallery returns the photos listed in a child's gallery: name to entity type.
func (e *photoEnv) gallery(token string, childID int) map[string]string {
	e.t.Helper()
	code, out := e.send(token, http.MethodGet, "/api/gallery/?child="+itoa(childID), "")
	if code != http.StatusOK {
		e.t.Fatalf("GET gallery of child %d = %d %v", childID, code, out)
	}
	listed := map[string]string{}
	results, _ := out["results"].([]any)
	for _, r := range results {
		item := r.(map[string]any)
		listed[item["photo"].(string)] = item["entity_type"].(string)
	}
	return listed
}

func (e *photoEnv) exists(name string) bool {
	e.t.Helper()
	_, err := os.Stat(filepath.Join(e.dir, name))
	return err == nil
}

// files lists what is in the photos directory, hidden files included.
func (e *photoEnv) files() []string {
	e.t.Helper()
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func (e *photoEnv) put(name string, content []byte) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), content, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *photoEnv) tags(name string) []int {
	e.t.Helper()
	ids := []int{}
	if err := e.db.Select(&ids, `SELECT child_id FROM photo_children WHERE photo_filename = $1 ORDER BY child_id`, name); err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *photoEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.Get(&n, query, args...); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// The photo of an entry and the picture of a child are set by uploading a
// file and by nothing else: a client that could name a file there could have
// the server serve or delete a file of its choosing.
func TestPhotoColumnsAreNotClientWritable(t *testing.T) {
	e := newPhotoEnv(t)
	parent := e.user("parent", map[int]string{e.childA: "parent"})

	if len(photoEntries) != len(models.PhotoTables()) {
		t.Fatalf("the test knows %d kinds of entry with a photo, the application %d", len(photoEntries), len(models.PhotoTables()))
	}
	for _, kind := range photoEntries {
		id := e.entry(kind, e.childA)
		if _, err := e.db.Exec(fmt.Sprintf(`UPDATE %s SET photo = 'kept.jpg' WHERE id = $1`, kind.table), id); err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("/api/%s/%d/", kind.path, id)
		for _, token := range []string{parent, e.admin} {
			for _, value := range []string{"other.jpg", "../other.jpg", ""} {
				body, _ := json.Marshal(map[string]string{"photo": value})
				if code, out := e.send(token, http.MethodPatch, path, string(body)); code != http.StatusBadRequest {
					t.Errorf("PATCH %s %s = %d %v, want 400", path, body, code, out)
				}
			}
		}
		var photo string
		if err := e.db.Get(&photo, fmt.Sprintf(`SELECT photo FROM %s WHERE id = $1`, kind.table), id); err != nil {
			t.Fatal(err)
		}
		if photo != "kept.jpg" {
			t.Errorf("%s: photo is now %q", kind.table, photo)
		}
	}

	// The same for a child's picture, when the child is changed and when it
	// is created.
	if _, err := e.db.Exec(`UPDATE children SET picture = 'kept.jpg' WHERE id = $1`, e.childA); err != nil {
		t.Fatal(err)
	}
	path := "/api/children/" + itoa(e.childA) + "/"
	if code, out := e.send(e.admin, http.MethodPatch, path, `{"picture":"other.jpg"}`); code != http.StatusBadRequest {
		t.Errorf("PATCH %s with a picture = %d %v, want 400", path, code, out)
	}
	if code, out := e.send(e.admin, http.MethodPatch, path, `{"picture":"other.jpg","first_name":"Ari"}`); code != http.StatusOK {
		t.Errorf("PATCH %s = %d %v, want 200", path, code, out)
	}
	code, out := e.send(e.admin, http.MethodPost, "/api/children/", `{"first_name":"Cy","birth_date":"2026-01-01","picture":"other.jpg"}`)
	if code != http.StatusCreated {
		t.Fatalf("POST /api/children/ = %d %v", code, out)
	}
	if n := e.count(`SELECT count(*) FROM children WHERE picture = 'other.jpg'`); n != 0 {
		t.Errorf("%d children got the picture named by the client", n)
	}
	if n := e.count(`SELECT count(*) FROM children WHERE picture = 'kept.jpg' AND first_name = 'Ari'`); n != 1 {
		t.Error("the child's own picture did not survive the update")
	}
}

// What the database says a photo is called is not trusted either: a restored
// or hand-edited database can say anything. Removing a photo never reaches
// outside the photos directory.
func TestStoredPhotoNamesCannotReachOtherFiles(t *testing.T) {
	e := newPhotoEnv(t)
	canary := filepath.Join(e.cfg.DataDir, "canary.txt")
	plant := func() {
		t.Helper()
		if err := os.WriteFile(canary, []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	alive := func(after string) {
		t.Helper()
		if _, err := os.Stat(canary); err != nil {
			t.Fatalf("%s removed a file outside the photos directory", after)
		}
	}
	plant()

	// The database itself refuses such a value for an entry, so it takes a
	// database from elsewhere for one to be there.
	if _, err := e.db.Exec(`UPDATE feedings SET photo = '../canary.txt' WHERE id = $1`, e.feeding(e.childA)); err == nil {
		t.Fatal("the database accepted a path as an entry's photo")
	}
	if _, err := e.db.Exec(`ALTER TABLE feedings DROP CONSTRAINT feedings_photo_file_name`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../canary.txt", filepath.Join(e.cfg.DataDir, "canary.txt"), `..\canary.txt`} {
		id := e.feeding(e.childA)
		set := func() {
			t.Helper()
			if _, err := e.db.Exec(`UPDATE feedings SET photo = $1 WHERE id = $2`, name, id); err != nil {
				t.Fatal(err)
			}
		}
		set()
		path := fmt.Sprintf("/api/feedings/%d/photo", id)
		if code, out := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
			t.Fatalf("DELETE %s = %d %v", path, code, out)
		}
		alive("removing the photo of an entry")

		set()
		e.entryPhoto(e.admin, photoEntries[2], id)
		alive("replacing the photo of an entry")

		set()
		path = fmt.Sprintf("/api/feedings/%d/", id)
		if code, out := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
			t.Fatalf("DELETE %s = %d %v", path, code, out)
		}
		alive("deleting an entry")

		child := e.child("Temp")
		setPicture := func() {
			t.Helper()
			if _, err := e.db.Exec(`UPDATE children SET picture = $1 WHERE id = $2`, name, child); err != nil {
				t.Fatal(err)
			}
		}
		setPicture()
		path = fmt.Sprintf("/api/children/%d/photo", child)
		if code, out := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
			t.Fatalf("DELETE %s = %d %v", path, code, out)
		}
		alive("removing a child's picture")

		setPicture()
		if code, out := e.upload(e.admin, path, "photo", "p.png", "image/png", pngBytes, nil); code != http.StatusOK {
			t.Fatalf("POST %s = %d %v", path, code, out)
		}
		alive("replacing a child's picture")

		setPicture()
		path = fmt.Sprintf("/api/children/%d/", child)
		if code, out := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
			t.Fatalf("DELETE %s = %d %v", path, code, out)
		}
		alive("deleting a child")
	}
}

// An upload is stored under a name of the server's making, with the extension
// of what the file is rather than of what the client says it is.
func TestUploadsAreNamedAndTypedByTheServer(t *testing.T) {
	e := newPhotoEnv(t)
	id := e.feeding(e.childA)
	path := fmt.Sprintf("/api/feedings/%d/photo", id)

	// Not an image, whatever it is declared as.
	for _, declared := range []string{"image/png", "image/jpeg", "text/html", ""} {
		if code, out := e.upload(e.admin, path, "photo", "x.png", declared, htmlBytes, nil); code != http.StatusBadRequest {
			t.Errorf("an HTML file declared as %q: %d %v, want 400", declared, code, out)
		}
	}
	if code, out := e.upload(e.admin, "/api/children/"+itoa(e.childA)+"/photo", "photo", "x.png", "image/png", htmlBytes, nil); code != http.StatusBadRequest {
		t.Errorf("an HTML file as a child's picture: %d %v, want 400", code, out)
	}
	milestone := e.entry(photoEntries[6], e.childA)
	if code, out := e.upload(e.admin, fmt.Sprintf("/api/milestones/%d/photo", milestone), "photo", "x.png", "image/png", htmlBytes, nil); code != http.StatusBadRequest {
		t.Errorf("an HTML file as a milestone's photo: %d %v, want 400", code, out)
	}
	code, out := e.upload(e.admin, "/api/photos/?child="+itoa(e.childA), "photos", "x.png", "image/png", htmlBytes, map[string]string{"child": itoa(e.childA)})
	if code != http.StatusBadRequest {
		t.Errorf("an HTML file as a gallery photo: %d %v, want 400", code, out)
	}
	if files := e.files(); len(files) != 0 {
		t.Fatalf("rejected uploads left files behind: %v", files)
	}
	if n := e.count(`SELECT count(*) FROM photos`); n != 0 {
		t.Fatalf("rejected uploads left %d gallery rows behind", n)
	}

	// A JPEG stays a JPEG whatever the client calls it.
	code, out = e.upload(e.admin, path, "photo", "../../x.png", "image/png", jpegBytes, nil)
	name, _ := out["photo"].(string)
	if code != http.StatusOK {
		t.Fatalf("POST %s = %d %v", path, code, out)
	}
	if !regexp.MustCompile(fmt.Sprintf(`^feedings-%d-[0-9a-f]{16}\.jpg$`, id)).MatchString(name) {
		t.Errorf("stored as %q", name)
	}
	if files := e.files(); len(files) != 1 || files[0] != name {
		t.Errorf("photos directory holds %v, want just %q", files, name)
	}

	// A new upload replaces the file, and its cached thumbnails, for good.
	thumb := filepath.Join(e.dir, ".thumbs", "thumb", strings.TrimSuffix(name, ".jpg")+".jpg")
	if err := os.MkdirAll(filepath.Dir(thumb), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, []byte("thumb"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := e.entryPhoto(e.admin, photoEntries[2], id)
	if second == name {
		t.Fatal("the second upload got the name of the first")
	}
	if e.exists(name) {
		t.Error("the replaced photo is still there")
	}
	if _, err := os.Stat(thumb); err == nil {
		t.Error("the replaced photo's thumbnail is still there")
	}
	if !e.exists(second) {
		t.Error("the new photo is missing")
	}

	// The upload of a record that is not there leaves nothing behind.
	before := e.files()
	if code, _ := e.upload(e.admin, "/api/feedings/999999/photo", "photo", "p.png", "image/png", pngBytes, nil); code != http.StatusNotFound {
		t.Errorf("upload for a missing entry: %d, want 404", code)
	}
	if code, _ := e.upload(e.admin, "/api/children/999999/photo", "photo", "p.png", "image/png", pngBytes, nil); code != http.StatusNotFound {
		t.Errorf("upload for a missing child: %d, want 404", code)
	}
	if after := e.files(); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Errorf("uploads for missing records left files behind: %v", after)
	}
}

// Deleting an entry, or just its photo, removes the file. That holds for
// every kind of entry.
func TestDeletingAnEntryRemovesItsPhoto(t *testing.T) {
	e := newPhotoEnv(t)
	parent := e.user("parent", map[int]string{e.childA: "parent"})

	for _, kind := range photoEntries {
		id := e.entry(kind, e.childA)
		name := e.entryPhoto(parent, kind, id)
		if code, _ := e.send(parent, http.MethodDelete, fmt.Sprintf("/api/%s/%d/photo", kind.path, id), ""); code != http.StatusNoContent {
			t.Errorf("%s: removing the photo = %d", kind.path, code)
		}
		if e.exists(name) {
			t.Errorf("%s: the file outlived its removal", kind.path)
		}

		name = e.entryPhoto(parent, kind, id)
		if code, _ := e.send(parent, http.MethodDelete, fmt.Sprintf("/api/%s/%d/", kind.path, id), ""); code != http.StatusNoContent {
			t.Errorf("%s: deleting the entry = %d", kind.path, code)
		}
		if e.exists(name) {
			t.Errorf("%s: the file outlived its entry", kind.path)
		}
		if n := e.count(fmt.Sprintf(`SELECT count(*) FROM %s WHERE id = $1`, kind.table), id); n != 0 {
			t.Errorf("%s: the entry is still there", kind.path)
		}
	}
	if files := e.files(); len(files) != 0 {
		t.Errorf("files left behind: %v", files)
	}

	// Someone who may not write the entry removes nothing.
	viewer := e.user("viewer", map[int]string{e.childA: "viewer"})
	other := e.user("other", map[int]string{e.childB: "parent"})
	id := e.feeding(e.childA)
	name := e.entryPhoto(parent, photoEntries[2], id)
	for _, token := range []string{viewer, other} {
		for _, path := range []string{fmt.Sprintf("/api/feedings/%d/photo", id), fmt.Sprintf("/api/feedings/%d/", id)} {
			if code, _ := e.send(token, http.MethodDelete, path, ""); code != http.StatusForbidden {
				t.Errorf("DELETE %s without write access = %d, want 403", path, code)
			}
		}
		if code, _ := e.upload(token, fmt.Sprintf("/api/feedings/%d/photo", id), "photo", "p.png", "image/png", pngBytes, nil); code != http.StatusForbidden {
			t.Errorf("upload without write access = %d, want 403", code)
		}
	}
	if !e.exists(name) {
		t.Error("the photo is gone")
	}
}

// Who may see a photo follows from what it is attached to.
func TestPhotoVisibility(t *testing.T) {
	e := newPhotoEnv(t)
	e.role("sleep only", map[string]string{"sleep": "write"})
	e.role("gallery only", map[string]string{"photo": "read"})
	e.role("nothing", nil)

	parentA := e.user("parentA", map[int]string{e.childA: "parent"})
	caregiverA := e.user("caregiverA", map[int]string{e.childA: "caregiver"})
	sleepA := e.user("sleepA", map[int]string{e.childA: "sleep only"})
	galleryA := e.user("galleryA", map[int]string{e.childA: "gallery only"})
	nothingA := e.user("nothingA", map[int]string{e.childA: "nothing"})
	parentB := e.user("parentB", map[int]string{e.childB: "parent"})
	nobody := e.user("nobody", nil)

	feeding := e.entryPhoto(e.admin, photoEntries[2], e.feeding(e.childA))
	_, tagged := e.galleryPhoto(e.admin, e.childA)
	code, out := e.upload(e.admin, "/api/children/"+itoa(e.childA)+"/photo", "photo", "p.png", "image/png", pngBytes, nil)
	picture, _ := out["picture"].(string)
	if code != http.StatusOK || picture == "" {
		t.Fatalf("uploading a picture = %d %v", code, out)
	}
	e.put("IMG_0001.jpg", jpegBytes)     // put there by hand: shared
	e.put("feedings-999.jpg", jpegBytes) // the application's, and nobody's any more

	const yes, no = http.StatusOK, http.StatusForbidden
	for _, c := range []struct {
		who                                        string
		token                                      string
		feeding, tagged, picture, shared, leftover int
	}{
		{"an admin", e.admin, yes, yes, yes, yes, yes},
		{"a parent of the child", parentA, yes, yes, yes, yes, no},
		{"a caregiver of the child", caregiverA, yes, yes, yes, yes, no},
		{"someone who only sees the child's sleep", sleepA, no, no, yes, no, no},
		{"someone who only sees the child's gallery", galleryA, yes, yes, yes, yes, no},
		{"someone with a role that allows nothing", nothingA, no, no, yes, no, no},
		{"a parent of another child", parentB, no, no, no, yes, no},
		{"someone with no children", nobody, no, no, no, no, no},
	} {
		for _, p := range []struct {
			what string
			name string
			want int
		}{
			{"a feeding's photo", feeding, c.feeding},
			{"a gallery photo", tagged, c.tagged},
			{"the profile picture", picture, c.picture},
			{"a shared photo", "IMG_0001.jpg", c.shared},
			{"a photo that lost its owner", "feedings-999.jpg", c.leftover},
		} {
			if got := e.fetch(c.token, p.name); got != p.want {
				t.Errorf("%s asking for %s: %d, want %d", c.who, p.what, got, p.want)
			}
		}
	}

	// Without a session there is nothing to see.
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/media/photos/IMG_0001.jpg", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d, want 401", rec.Code)
	}

	// The galleries agree with that.
	if listed := e.gallery(parentB, e.childB); len(listed) != 1 || listed["IMG_0001.jpg"] != "shared" {
		t.Errorf("the other child's gallery lists %v, want just the shared photo", listed)
	}
	if listed := e.gallery(e.admin, e.childB); listed["feedings-999.jpg"] != "shared" {
		t.Errorf("an admin does not get to see the photo that lost its owner: %v", listed)
	}
	listed := e.gallery(parentA, e.childA)
	want := map[string]string{feeding: "feeding", tagged: "photo", picture: "profile", "IMG_0001.jpg": "shared"}
	if fmt.Sprint(listed) != fmt.Sprint(want) {
		t.Errorf("the child's gallery lists %v, want %v", listed, want)
	}
	for _, token := range []string{sleepA, nothingA, parentB, nobody} {
		if code, _ := e.send(token, http.MethodGet, "/api/gallery/?child="+itoa(e.childA), ""); code != http.StatusForbidden {
			t.Errorf("gallery without access to it: %d, want 403", code)
		}
	}
}

// Only files directly inside the photos directory are served, under whatever
// name they have.
func TestServedPhotoNames(t *testing.T) {
	e := newPhotoEnv(t)
	for _, name := range []string{"plain.jpg", "My Photo (1).jpg", "a+b&c=d,e;f@g$h.jpg", "ünï cödé.png", "100%.jpg", "what?.jpg", "a#b.jpg", "it's~ok!.JPG", "a..b.jpg"} {
		e.put(name, jpegBytes)
		if code := e.fetch(e.admin, name); code != http.StatusOK {
			t.Errorf("%q: %d, want 200", name, code)
		}
	}
	// Unescaped where the browser would leave it so, too.
	if code, _ := e.do(httptest.NewRequest(http.MethodGet, "/api/media/photos/a+b&c=d,e;f@g$h.jpg", nil), e.admin); code != http.StatusOK {
		t.Errorf("unescaped reserved characters: %d, want 200", code)
	}
	if code, _ := e.do(httptest.NewRequest(http.MethodGet, "/api/media/plain.jpg", nil), e.admin); code != http.StatusOK {
		t.Errorf("without the photos/ prefix: %d, want 200", code)
	}

	// Everything else in or around the directory stays out of reach.
	if err := os.MkdirAll(filepath.Join(e.dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.dir, ".thumbs", "thumb"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sub/nested.jpg", ".thumbs/thumb/plain.jpg", ".hidden.jpg", "notes.txt", "page.html", "noextension"} {
		e.put(name, jpegBytes)
	}
	if err := os.WriteFile(filepath.Join(e.cfg.DataDir, "outside.jpg"), jpegBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		"/api/media/photos/sub/nested.jpg",
		"/api/media/photos/sub%2Fnested.jpg",
		"/api/media/photos/.thumbs/thumb/plain.jpg",
		"/api/media/photos/.thumbs%2Fthumb%2Fplain.jpg",
		"/api/media/photos/.hidden.jpg",
		"/api/media/photos/notes.txt",
		"/api/media/photos/page.html",
		"/api/media/photos/noextension",
		"/api/media/photos/sub",
		"/api/media/photos/",
		"/api/media/photos/..%2Foutside.jpg",
		"/api/media/photos/%2e%2e%2foutside.jpg",
		"/api/media/photos/..%5Coutside.jpg",
		"/api/media/photos/%2e%2e/outside.jpg",
		"/api/media/..%2Foutside.jpg",
		"/api/media/photos/plain.jpg%00.txt",
		"/api/media/photos/plain.jpg%2F",
		"/api/media/photos/photos/plain.jpg",
	} {
		code, body := e.do(httptest.NewRequest(http.MethodGet, target, nil), e.admin)
		if code == http.StatusOK && bytes.Contains(body, jpegBytes) {
			t.Errorf("GET %s served a file", target)
		}
		if code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, code)
		}
	}
}

// Tagging a photo takes access to the photo, not just to the gallery it is
// being added to: otherwise knowing a file name is all it takes to see, and
// then delete, another child's photo.
func TestTaggingNeedsAccessToThePhoto(t *testing.T) {
	e := newPhotoEnv(t)
	parentA := e.user("parentA", map[int]string{e.childA: "parent"})
	parentB := e.user("parentB", map[int]string{e.childB: "parent"})
	parentAB := e.user("parentAB", map[int]string{e.childA: "parent", e.childB: "parent"})
	viewerA := e.user("viewerA", map[int]string{e.childA: "viewer"})

	feedingB := e.entryPhoto(parentB, photoEntries[2], e.feeding(e.childB))
	idB, galleryB := e.galleryPhoto(parentB, e.childB)
	code, out := e.upload(e.admin, "/api/children/"+itoa(e.childB)+"/photo", "photo", "p.png", "image/png", pngBytes, nil)
	pictureB, _ := out["picture"].(string)
	if code != http.StatusOK || pictureB == "" {
		t.Fatalf("uploading a picture = %d %v", code, out)
	}
	e.put("feedings-999.jpg", jpegBytes)

	// A parent of A cannot pull B's photos, or one nobody owns, into A's gallery.
	for _, name := range []string{feedingB, galleryB, pictureB, "feedings-999.jpg"} {
		if code := e.tag(parentA, e.childA, name, e.childA); code != http.StatusForbidden {
			t.Errorf("tagging %s without access to it: %d, want 403", name, code)
		}
		if tags := e.tags(name); len(tags) != 0 && !(name == galleryB && len(tags) == 1 && tags[0] == e.childB) {
			t.Errorf("%s is now tagged with %v", name, tags)
		}
		if code := e.fetch(parentA, name); code != http.StatusForbidden {
			t.Errorf("%s can now be seen by the parent of another child: %d", name, code)
		}
	}
	// Nor delete or change them.
	path := "/api/photos/" + itoa(idB) + "/"
	if code, _ := e.send(parentA, http.MethodDelete, path, ""); code != http.StatusForbidden {
		t.Errorf("deleting another child's gallery photo: %d, want 403", code)
	}
	if code, _ := e.send(parentA, http.MethodPatch, path, `{"caption":"mine now"}`); code != http.StatusForbidden {
		t.Errorf("changing another child's gallery photo: %d, want 403", code)
	}
	if !e.exists(galleryB) || e.count(`SELECT count(*) FROM photos WHERE id = $1`, idB) != 1 {
		t.Fatal("the other child's gallery photo is gone")
	}
	// Names that are not photos in the directory are refused outright.
	for _, name := range []string{"../canary.txt", ".thumbs", "sub/x.jpg", "missing.jpg", "notes.txt"} {
		if code := e.tag(e.admin, e.childA, name, e.childA); code != http.StatusBadRequest && code != http.StatusNotFound {
			t.Errorf("tagging %q: %d, want 400 or 404", name, code)
		}
	}
	// Read access to a gallery is not enough to tag in it.
	e.put("IMG_0001.jpg", jpegBytes)
	if code := e.tag(viewerA, e.childA, "IMG_0001.jpg", e.childA); code != http.StatusForbidden {
		t.Errorf("tagging with read-only access: %d, want 403", code)
	}

	// Someone who may write both galleries can share a photo between them.
	if code := e.tag(parentAB, e.childB, galleryB, e.childA, e.childB); code != http.StatusOK {
		t.Fatalf("tagging a photo of a child one may write: %d", code)
	}
	if tags := e.tags(galleryB); fmt.Sprint(tags) != fmt.Sprint([]int{e.childA, e.childB}) {
		t.Fatalf("tags are %v", tags)
	}
	if code := e.fetch(parentA, galleryB); code != http.StatusOK {
		t.Errorf("the photo was shared with the child's gallery, but its parent gets %d", code)
	}

	// From then on A's parent can take it out of A's gallery, by untagging or
	// by deleting, without taking it away from B.
	if code := e.tag(parentA, e.childA, galleryB); code != http.StatusOK {
		t.Errorf("untagging one's own child: %d", code)
	}
	if tags := e.tags(galleryB); fmt.Sprint(tags) != fmt.Sprint([]int{e.childB}) {
		t.Errorf("after untagging, tags are %v", tags)
	}
	e.tag(parentAB, e.childB, galleryB, e.childA, e.childB)
	if code, _ := e.send(parentA, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Errorf("deleting a photo shared with another gallery: %d, want 204", code)
	}
	if tags := e.tags(galleryB); fmt.Sprint(tags) != fmt.Sprint([]int{e.childB}) {
		t.Errorf("after deleting from one gallery, tags are %v", tags)
	}
	if !e.exists(galleryB) || e.count(`SELECT count(*) FROM photos WHERE id = $1`, idB) != 1 {
		t.Fatal("deleting from one gallery deleted the photo for everyone")
	}
	if code := e.fetch(parentB, galleryB); code != http.StatusOK {
		t.Errorf("the photo's other gallery lost it: %d", code)
	}
	if code := e.fetch(parentA, galleryB); code != http.StatusForbidden {
		t.Errorf("the photo is still visible from the gallery it was deleted from: %d", code)
	}

	// Whoever may write every gallery it is in deletes it for good.
	if code, _ := e.send(parentB, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Errorf("deleting one's own gallery photo: %d", code)
	}
	if e.exists(galleryB) || e.count(`SELECT count(*) FROM photos WHERE id = $1`, idB) != 0 || len(e.tags(galleryB)) != 0 {
		t.Error("the deleted photo left something behind")
	}
}

// Photos nobody owns are shared: listed in every gallery until someone tags
// them, and shared again once the last tag is removed.
func TestSharedPhotosCanBeClaimed(t *testing.T) {
	e := newPhotoEnv(t)
	parentA := e.user("parentA", map[int]string{e.childA: "parent"})
	parentB := e.user("parentB", map[int]string{e.childB: "parent"})
	e.put("IMG_0001.jpg", jpegBytes)

	for _, token := range []string{parentA, parentB} {
		if code := e.fetch(token, "IMG_0001.jpg"); code != http.StatusOK {
			t.Fatalf("a shared photo: %d, want 200", code)
		}
	}
	if code := e.tag(parentA, e.childA, "IMG_0001.jpg", e.childA); code != http.StatusOK {
		t.Fatalf("claiming a shared photo: %d", code)
	}
	if code := e.fetch(parentB, "IMG_0001.jpg"); code != http.StatusForbidden {
		t.Errorf("a claimed photo, asked for by the parent of another child: %d, want 403", code)
	}
	if listed := e.gallery(parentB, e.childB); len(listed) != 0 {
		t.Errorf("the other gallery still lists %v", listed)
	}
	if listed := e.gallery(parentA, e.childA); listed["IMG_0001.jpg"] != "photo" {
		t.Errorf("the gallery it was claimed for lists %v", listed)
	}
	// Tagging it for a child one may not write is refused, and changes nothing.
	if code := e.tag(parentA, e.childA, "IMG_0001.jpg", e.childA, e.childB); code != http.StatusForbidden {
		t.Errorf("tagging for someone else's child: %d, want 403", code)
	}
	if code := e.tag(parentB, e.childB, "IMG_0001.jpg", e.childB); code != http.StatusForbidden {
		t.Errorf("claiming a photo that has been claimed: %d, want 403", code)
	}
	if tags := e.tags("IMG_0001.jpg"); fmt.Sprint(tags) != fmt.Sprint([]int{e.childA}) {
		t.Errorf("tags are %v", tags)
	}

	if code := e.tag(parentA, e.childA, "IMG_0001.jpg"); code != http.StatusOK {
		t.Fatalf("untagging: %d", code)
	}
	if code := e.fetch(parentB, "IMG_0001.jpg"); code != http.StatusOK {
		t.Errorf("an untagged photo is shared again, but: %d", code)
	}
}

// The web app names the child of a gallery upload in a form field and the
// children of a tagging request in a list, so neither request has a child
// where the access middleware looks for one. Whoever may write to a gallery
// gets through to the handlers, which check each child that is named.
func TestGalleryWritesAsTheWebAppSendsThem(t *testing.T) {
	e := newPhotoEnv(t)
	e.role("feeder", map[string]string{"feeding": "write"})
	parentA := e.user("parentA", map[int]string{e.childA: "parent", e.childB: "viewer"})
	others := map[string]string{
		"read-only access to the gallery": e.user("viewerA", map[int]string{e.childA: "viewer"}),
		"a role without photos":           e.user("feederA", map[int]string{e.childA: "feeder"}),
		"no children":                     e.user("stranger", nil),
	}

	upload := func(token string, childID int) (int, map[string]any) {
		return e.upload(token, "/api/photos/", "photos", "p.png", "image/png", pngBytes, map[string]string{"child": itoa(childID)})
	}
	tag := func(token, name string, childIDs ...int) int {
		body, _ := json.Marshal(map[string]any{"filename": name, "child_ids": childIDs})
		code, _ := e.send(token, http.MethodPost, "/api/gallery/tag", string(body))
		return code
	}

	code, out := upload(parentA, e.childA)
	photos, _ := out["photos"].([]any)
	if code != http.StatusCreated || len(photos) != 1 {
		t.Fatalf("uploading to a gallery one may write = %d %v", code, out)
	}
	uploaded := photos[0].(map[string]any)["filename"].(string)
	if listed := e.gallery(parentA, e.childA); listed[uploaded] != "photo" {
		t.Errorf("the gallery lists %v after the upload of %s", listed, uploaded)
	}

	stored := fmt.Sprint(e.files())
	for who, token := range others {
		if code, out := upload(token, e.childA); code != http.StatusForbidden {
			t.Errorf("uploading with %s = %d %v, want 403", who, code, out)
		}
	}
	if code, out := upload(parentA, e.childB); code != http.StatusForbidden {
		t.Errorf("uploading to a gallery one may only read = %d %v, want 403", code, out)
	}
	if now := fmt.Sprint(e.files()); now != stored {
		t.Errorf("refused uploads changed the photos directory: %s, was %s", now, stored)
	}
	if n := e.count(`SELECT count(*) FROM photo_children WHERE child_id = $1`, e.childB); n != 0 {
		t.Errorf("%d photos were added to the gallery that is read-only", n)
	}

	e.put("IMG_0001.jpg", jpegBytes)
	for who, token := range others {
		if code := tag(token, "IMG_0001.jpg", e.childA); code != http.StatusForbidden {
			t.Errorf("tagging with %s: %d, want 403", who, code)
		}
	}
	if code := tag(parentA, "IMG_0001.jpg", e.childB); code != http.StatusForbidden {
		t.Errorf("tagging for a gallery one may only read: %d, want 403", code)
	}
	if tags := e.tags("IMG_0001.jpg"); len(tags) != 0 {
		t.Errorf("refused requests tagged the photo with %v", tags)
	}
	if code := tag(parentA, "IMG_0001.jpg", e.childA); code != http.StatusOK {
		t.Fatalf("tagging for a gallery one may write: %d", code)
	}
	if tags := e.tags("IMG_0001.jpg"); fmt.Sprint(tags) != fmt.Sprint([]int{e.childA}) {
		t.Errorf("tags are %v", tags)
	}
	if code := tag(parentA, "IMG_0001.jpg"); code != http.StatusOK {
		t.Errorf("untagging: %d", code)
	}
	if tags := e.tags("IMG_0001.jpg"); len(tags) != 0 {
		t.Errorf("after untagging, tags are %v", tags)
	}

	// Every other creation still has to say which child it is for.
	if code, out := e.send(parentA, http.MethodPost, "/api/notes/", `{"note":"x"}`); code != http.StatusBadRequest {
		t.Errorf("a note without a child = %d %v, want 400", code, out)
	}
}

// A profile picture that is replaced stays the child's: it moves to the
// child's gallery instead of becoming a file that belongs to nobody.
func TestReplacedPictureStaysWithTheChild(t *testing.T) {
	e := newPhotoEnv(t)
	parentA := e.user("parentA", map[int]string{e.childA: "parent"})
	parentB := e.user("parentB", map[int]string{e.childB: "parent"})
	path := "/api/children/" + itoa(e.childB) + "/photo"

	picture := func() string {
		t.Helper()
		code, out := e.upload(e.admin, path, "photo", "p.png", "image/png", pngBytes, nil)
		name, _ := out["picture"].(string)
		if code != http.StatusOK || name == "" {
			t.Fatalf("POST %s = %d %v", path, code, out)
		}
		return name
	}
	first := picture()
	second := picture()
	if first == second {
		t.Fatal("both uploads got the same name")
	}

	if tags := e.tags(first); fmt.Sprint(tags) != fmt.Sprint([]int{e.childB}) {
		t.Errorf("the replaced picture is tagged with %v, want the child", tags)
	}
	if n := e.count(`SELECT count(*) FROM photos WHERE filename = $1`, first); n != 1 {
		t.Errorf("the replaced picture has %d gallery rows, want 1", n)
	}
	if code := e.fetch(parentB, first); code != http.StatusOK {
		t.Errorf("the child's parent asking for the replaced picture: %d", code)
	}
	if code := e.fetch(parentA, first); code != http.StatusForbidden {
		t.Errorf("another child's parent asking for the replaced picture: %d, want 403", code)
	}
	if listed := e.gallery(parentA, e.childA); len(listed) != 0 {
		t.Errorf("another child's gallery lists %v", listed)
	}
	if listed := e.gallery(parentB, e.childB); listed[first] != "photo" || listed[second] != "profile" {
		t.Errorf("the child's gallery lists %v", listed)
	}

	// Picking a gallery photo as the picture, and then another, keeps both
	// where they were.
	_, chosen := e.galleryPhoto(parentB, e.childB)
	if code, out := e.send(e.admin, http.MethodPut, path, `{"filename":"`+chosen+`"}`); code != http.StatusOK {
		t.Fatalf("PUT %s = %d %v", path, code, out)
	}
	if n := e.count(`SELECT count(*) FROM photos WHERE filename = $1`, second); n != 1 {
		t.Errorf("the picture replaced by a gallery photo has %d gallery rows, want 1", n)
	}
	third := picture()
	if n := e.count(`SELECT count(*) FROM photos WHERE filename = $1`, chosen); n != 1 {
		t.Errorf("the gallery photo that was the picture has %d gallery rows, want 1", n)
	}
	for _, name := range []string{"../canary.txt", ".thumbs", "missing.jpg", "sub/x.jpg", ""} {
		body, _ := json.Marshal(map[string]string{"filename": name})
		if code, _ := e.send(e.admin, http.MethodPut, path, string(body)); code != http.StatusBadRequest && code != http.StatusNotFound {
			t.Errorf("picking %q as the picture: %d, want 400 or 404", name, code)
		}
	}

	// Removing the picture removes its file; the gallery photos stay.
	if code, _ := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Fatalf("DELETE %s = %d", path, code)
	}
	if e.exists(third) {
		t.Error("the removed picture's file is still there")
	}
	for _, name := range []string{first, second, chosen} {
		if !e.exists(name) {
			t.Errorf("gallery photo %s went with the picture", name)
		}
	}

	// A file that was put into the directory by hand is not deleted for
	// having been the picture: it goes back to where it was found.
	e.put("IMG_0001.jpg", jpegBytes)
	if code, out := e.send(e.admin, http.MethodPut, path, `{"filename":"IMG_0001.jpg"}`); code != http.StatusOK {
		t.Fatalf("PUT %s = %d %v", path, code, out)
	}
	if code := e.fetch(parentA, "IMG_0001.jpg"); code != http.StatusForbidden {
		t.Errorf("a child's picture, asked for by another child's parent: %d, want 403", code)
	}
	if code, _ := e.send(e.admin, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Fatalf("DELETE %s = %d", path, code)
	}
	if !e.exists("IMG_0001.jpg") {
		t.Fatal("a file put there by hand was deleted with the picture")
	}

	// Replaced as the picture, it moves to the child's gallery like any
	// other, and deleting it there does delete it.
	if code, out := e.send(e.admin, http.MethodPut, path, `{"filename":"IMG_0001.jpg"}`); code != http.StatusOK {
		t.Fatalf("PUT %s = %d %v", path, code, out)
	}
	picture()
	var id int
	if err := e.db.Get(&id, `SELECT id FROM photos WHERE filename = 'IMG_0001.jpg'`); err != nil {
		t.Fatalf("the replaced picture has no gallery row: %v", err)
	}
	if code := e.fetch(parentA, "IMG_0001.jpg"); code != http.StatusForbidden {
		t.Errorf("the replaced picture, asked for by another child's parent: %d, want 403", code)
	}
	if code, _ := e.send(parentB, http.MethodDelete, "/api/photos/"+itoa(id)+"/", ""); code != http.StatusNoContent {
		t.Errorf("deleting it from the gallery: %d", code)
	}
	if e.exists("IMG_0001.jpg") {
		t.Error("the photo deleted from the gallery is still there")
	}
}

// Deleting a child deletes the photos that were stored for it. None of them
// turns into a shared one.
func TestDeletingAChildRemovesItsPhotos(t *testing.T) {
	e := newPhotoEnv(t)
	parentA := e.user("parentA", map[int]string{e.childA: "parent"})
	parentAB := e.user("parentAB", map[int]string{e.childA: "parent", e.childB: "parent"})

	for _, kind := range photoEntries {
		e.entryPhoto(e.admin, kind, e.entry(kind, e.childB))
	}
	path := "/api/children/" + itoa(e.childB) + "/photo"
	e.upload(e.admin, path, "photo", "p.png", "image/png", pngBytes, nil)
	code, out := e.upload(e.admin, path, "photo", "p.png", "image/png", pngBytes, nil)
	picture, _ := out["picture"].(string)
	if code != http.StatusOK || picture == "" {
		t.Fatalf("POST %s = %d %v", path, code, out)
	}
	e.galleryPhoto(e.admin, e.childB)
	_, both := e.galleryPhoto(e.admin, e.childB)
	if code := e.tag(parentAB, e.childB, both, e.childA, e.childB); code != http.StatusOK {
		t.Fatalf("tagging: %d", code)
	}
	e.put("IMG_0001.jpg", jpegBytes)
	if code := e.tag(parentAB, e.childB, "IMG_0001.jpg", e.childB); code != http.StatusOK {
		t.Fatalf("tagging: %d", code)
	}
	keptA := e.entryPhoto(e.admin, photoEntries[2], e.feeding(e.childA))

	if code, out := e.send(e.admin, http.MethodDelete, "/api/children/"+itoa(e.childB)+"/", ""); code != http.StatusNoContent {
		t.Fatalf("deleting the child = %d %v", code, out)
	}

	// What is left: the photo that is also in the other child's gallery, that
	// child's own, and the file that was put there by hand, shared as it was
	// before it was tagged.
	want := []string{both, keptA, "IMG_0001.jpg"}
	sort.Strings(want)
	if files := e.files(); strings.Join(files, ",") != strings.Join(want, ",") {
		t.Errorf("photos directory holds %v, want %v", files, want)
	}
	if n := e.count(`SELECT count(*) FROM photos`); n != 1 {
		t.Errorf("%d gallery rows left, want the one photo that is also the other child's", n)
	}
	listing := map[string]string{both: "photo", keptA: "feeding", "IMG_0001.jpg": "shared"}
	if listed := e.gallery(parentA, e.childA); fmt.Sprint(listed) != fmt.Sprint(listing) {
		t.Errorf("the other child's gallery lists %v, want %v", listed, listing)
	}
}
