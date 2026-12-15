package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// listedKind is one list endpoint and the role feature that gates it.
type listedKind struct {
	path    string
	feature string
	entry   photoEntry
}

func listedKinds() []listedKind {
	features := map[string]string{
		"bmi": "bmi", "changes": "diaper", "feedings": "feeding", "head-circumference": "headcirc",
		"height": "height", "medications": "medication", "milestones": "milestone", "notes": "note",
		"pumping": "pumping", "sleep": "sleep", "temperature": "temp", "tummy-times": "tummy",
		"weight": "weight",
	}
	kinds := make([]listedKind, 0, len(photoEntries)+2)
	for _, entry := range photoEntries {
		kinds = append(kinds, listedKind{entry.path, features[entry.path], entry})
	}
	return append(kinds,
		listedKind{"timers", "feeding", photoEntry{"timers", "timers", "start_time", "NOW()"}},
		listedKind{"milk-waste", "pumping", photoEntry{"milk-waste", "milk_waste", "time, amount", "NOW(), 10"}},
	)
}

// listed asks a list endpoint and returns the status and how many rows came back.
func (e *photoEnv) listed(token, path string) (int, int) {
	e.t.Helper()
	code, out := e.send(token, http.MethodGet, path, "")
	results, _ := out["results"].([]any)
	return code, len(results)
}

// A role gives access feature by feature. A listing without ?child= used to
// be scoped by the children a user had any role for, so a role for notes
// alone could read every other kind of entry of that child.
func TestListingsFollowTheFeaturesOfARole(t *testing.T) {
	e := newPhotoEnv(t)
	kinds := listedKinds()
	for _, kind := range kinds {
		if kind.feature == "" {
			t.Fatalf("no feature known for %s", kind.path)
		}
		e.entry(kind.entry, e.childA)
		e.entry(kind.entry, e.childB)
	}

	parent := e.user("parent", map[int]string{e.childA: "parent"})
	for _, kind := range kinds {
		t.Run(kind.path, func(t *testing.T) {
			// One role per kind: it may read that feature of child A and
			// nothing else.
			role := "only-" + kind.path
			e.role(role, map[string]string{kind.feature: "read"})
			only := e.user("user-"+kind.path, map[int]string{e.childA: role})

			for _, other := range kinds {
				mayRead := other.feature == kind.feature
				wantRows, wantScoped := 0, http.StatusForbidden
				if mayRead {
					wantRows, wantScoped = 1, http.StatusOK
				}
				if code, rows := e.listed(only, "/api/"+other.path+"/"); code != http.StatusOK || rows != wantRows {
					t.Errorf("GET /api/%s/ = %d with %d rows, want 200 with %d", other.path, code, rows, wantRows)
				}
				path := fmt.Sprintf("/api/%s/?child=%d", other.path, e.childA)
				if code, rows := e.listed(only, path); code != wantScoped || rows != wantRows {
					t.Errorf("GET %s = %d with %d rows, want %d with %d", path, code, rows, wantScoped, wantRows)
				}
				// Child B is nobody's but the admin's.
				path = fmt.Sprintf("/api/%s/?child=%d", other.path, e.childB)
				if code, rows := e.listed(only, path); code != http.StatusForbidden || rows != 0 {
					t.Errorf("GET %s = %d with %d rows, want 403", path, code, rows)
				}
			}
		})
	}

	// A role with every feature still lists everything of its child, and
	// only of its child.
	for _, kind := range kinds {
		if code, rows := e.listed(parent, "/api/"+kind.path+"/"); code != http.StatusOK || rows != 1 {
			t.Errorf("parent: GET /api/%s/ = %d with %d rows, want 200 with 1", kind.path, code, rows)
		}
		if code, rows := e.listed(e.admin, "/api/"+kind.path+"/"); code != http.StatusOK || rows != 2 {
			t.Errorf("admin: GET /api/%s/ = %d with %d rows, want 200 with 2", kind.path, code, rows)
		}
	}
}

// The tags of entries, the milk stock and the gallery photos are read through
// endpoints of their own, with the same rule.
func TestOtherReadsFollowTheFeaturesOfARole(t *testing.T) {
	e := newPhotoEnv(t)
	e.role("notes-only", map[string]string{"note": "read"})
	notesOnly := e.user("notes", map[int]string{e.childA: "notes-only"})
	parent := e.user("parent", map[int]string{e.childA: "parent"})

	feeding := e.feeding(e.childA)
	var note, tag int
	if err := e.db.Get(&note, `INSERT INTO notes (child_id, time, note) VALUES ($1, NOW(), 'x') RETURNING id`, e.childA); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Get(&tag, `INSERT INTO tags (name) VALUES ('fussy') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for entityType, id := range map[string]int{"feeding": feeding, "note": note} {
		if _, err := e.db.Exec(`INSERT INTO entry_tags (tag_id, entity_type, entity_id) VALUES ($1, $2, $3)`, tag, entityType, id); err != nil {
			t.Fatal(err)
		}
	}
	tagged := func(token, entityType string) int {
		t.Helper()
		code, out := e.send(token, http.MethodGet, "/api/tags/bulk?entity_type="+entityType, "")
		if code != http.StatusOK {
			t.Fatalf("GET /api/tags/bulk?entity_type=%s = %d", entityType, code)
		}
		return len(out)
	}
	if n := tagged(notesOnly, "note"); n != 1 {
		t.Errorf("notes-only role sees the tags of %d notes, want 1", n)
	}
	if n := tagged(notesOnly, "feeding"); n != 0 {
		t.Errorf("notes-only role sees the tags of %d feedings, want 0", n)
	}
	if n := tagged(parent, "feeding"); n != 1 {
		t.Errorf("parent sees the tags of %d feedings, want 1", n)
	}
	if n := tagged(parent, "no-such-type"); n != 0 {
		t.Errorf("unknown entity type lists %d entries, want 0", n)
	}

	stock := fmt.Sprintf("/api/milk-stock?child=%d", e.childA)
	if code, _ := e.send(notesOnly, http.MethodGet, stock, ""); code != http.StatusForbidden {
		t.Errorf("notes-only role: GET %s = %d, want 403", stock, code)
	}
	if code, _ := e.send(parent, http.MethodGet, stock, ""); code != http.StatusOK {
		t.Errorf("parent: GET %s = %d, want 200", stock, code)
	}

	e.galleryPhoto(e.admin, e.childA)
	if code, rows := e.listed(notesOnly, "/api/photos/"); code != http.StatusOK || rows != 0 {
		t.Errorf("notes-only role: GET /api/photos/ = %d with %d rows, want 200 with 0", code, rows)
	}
	if code, rows := e.listed(parent, "/api/photos/"); code != http.StatusOK || rows != 1 {
		t.Errorf("parent: GET /api/photos/ = %d with %d rows, want 200 with 1", code, rows)
	}
	gallery := fmt.Sprintf("/api/gallery/?child=%d", e.childA)
	if code, _ := e.send(notesOnly, http.MethodGet, gallery, ""); code != http.StatusForbidden {
		t.Errorf("notes-only role: GET %s = %d, want 403", gallery, code)
	}
}

// An export holds what the lists hold, kind by kind.
func TestExportFollowsTheFeaturesOfARole(t *testing.T) {
	e := newPhotoEnv(t)
	if _, err := e.db.Exec(`INSERT INTO feedings (child_id, start_time, end_time, type, method, notes)
		VALUES ($1, NOW(), NOW(), 'formula', 'bottle', 'fed-marker')`, e.childA); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO medications (child_id, time, name) VALUES ($1, NOW(), 'med-marker')`, e.childA); err != nil {
		t.Fatal(err)
	}
	e.role("notes-only", map[string]string{"note": "read"})
	e.role("feeding-only", map[string]string{"feeding": "read"})
	notesOnly := e.user("notes", map[int]string{e.childA: "notes-only"})
	feedingOnly := e.user("feeder", map[int]string{e.childA: "feeding-only"})
	parent := e.user("parent", map[int]string{e.childA: "parent"})

	export := func(token, kind string, childID int) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/export/csv?child=%d&type=%s", childID, kind), nil)
		code, body := e.do(req, token)
		return code, string(body)
	}

	// Notes are not part of the export, so a notes-only role has nothing to
	// export at all.
	for _, kind := range []string{"all", "feedings", "medications"} {
		if code, body := export(notesOnly, kind, e.childA); code != http.StatusForbidden || strings.Contains(body, "marker") {
			t.Errorf("notes-only role: export of %s = %d, want 403", kind, code)
		}
	}

	if code, body := export(feedingOnly, "feedings", e.childA); code != http.StatusOK || !strings.Contains(body, "fed-marker") {
		t.Errorf("feeding-only role: export of feedings = %d %q, want its feedings", code, body)
	}
	if code, body := export(feedingOnly, "medications", e.childA); code != http.StatusForbidden || strings.Contains(body, "marker") {
		t.Errorf("feeding-only role: export of medications = %d, want 403", code)
	}
	code, body := export(feedingOnly, "all", e.childA)
	if code != http.StatusOK || !strings.Contains(body, "fed-marker") || strings.Contains(body, "med-marker") {
		t.Errorf("feeding-only role: export of everything = %d %q, want the feedings alone", code, body)
	}
	if strings.Contains(body, "--- MEDICATIONS ---") || !strings.HasPrefix(body, "--- FEEDINGS ---\n") {
		t.Errorf("feeding-only role: export of everything has sections it should not have:\n%s", body)
	}
	if code, _ := export(feedingOnly, "feedings", e.childB); code != http.StatusForbidden {
		t.Errorf("feeding-only role: export of another child = %d, want 403", code)
	}
	if code, _ := export(feedingOnly, "no-such-kind", e.childA); code != http.StatusBadRequest {
		t.Errorf("export of an unknown kind = %d, want 400", code)
	}

	// With every feature the export is what it always was: every section,
	// in order, a blank row between them.
	want := []string{
		"FEEDINGS", "SLEEP", "DIAPER CHANGES", "TUMMY TIME", "TEMPERATURE", "WEIGHT", "HEIGHT",
		"HEAD CIRCUMFERENCE", "PUMPING", "UNEATEN MILK", "MEDICATIONS", "MILESTONES",
	}
	for name, token := range map[string]string{"parent": parent, "admin": e.admin} {
		code, body := export(token, "all", e.childA)
		if code != http.StatusOK || !strings.Contains(body, "fed-marker") || !strings.Contains(body, "med-marker") {
			t.Fatalf("%s: export of everything = %d %q", name, code, body)
		}
		var got []string
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "--- ") {
				got = append(got, strings.Trim(line, "- "))
				if i > 0 && lines[i-1] != `""` && lines[i-1] != "" {
					t.Errorf("%s: no blank row in front of %q", name, line)
				}
			}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: sections = %v, want %v", name, got, want)
		}
	}
}

// The gallery is gated by the photo feature; what an entry says is gated by
// the entry's own.
func TestGalleryKeepsEntryDetailsToTheirFeature(t *testing.T) {
	e := newPhotoEnv(t)
	medications := photoEntries[5]
	var id int
	if err := e.db.Get(&id, `INSERT INTO medications (child_id, time, name, dosage, dosage_unit)
		VALUES ($1, NOW(), 'secret-syrup', 5, 'ml') RETURNING id`, e.childA); err != nil {
		t.Fatal(err)
	}
	name := e.entryPhoto(e.admin, medications, id)

	e.role("photos-only", map[string]string{"photo": "read"})
	photosOnly := e.user("album", map[int]string{e.childA: "photos-only"})
	parent := e.user("parent", map[int]string{e.childA: "parent"})

	item := func(token string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/gallery/?child=%d", e.childA), nil)
		code, body := e.do(req, token)
		if code != http.StatusOK {
			t.Fatalf("GET gallery = %d %s", code, body)
		}
		var out struct {
			Results []map[string]any `json:"results"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		for _, r := range out.Results {
			if r["photo"] == name {
				if strings.Contains(string(body), "secret-syrup") != (r["label"] == "secret-syrup") {
					t.Errorf("the entry's name shows up outside its label: %s", body)
				}
				return r
			}
		}
		t.Fatalf("photo %s is not in the gallery: %s", name, body)
		return nil
	}

	if got := item(photosOnly); got["label"] != "Photo" || got["detail"] != nil {
		t.Errorf("photos-only role sees label %v and detail %v of a medication", got["label"], got["detail"])
	}
	if got := item(parent); got["label"] != "secret-syrup" || got["detail"] == nil {
		t.Errorf("parent sees label %v and detail %v, want the medication's", got["label"], got["detail"])
	}
	if e.fetch(photosOnly, name) != http.StatusOK {
		t.Error("photos-only role cannot fetch a photo that is in its gallery")
	}
}
