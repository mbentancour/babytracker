package handlers

import (
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type ChildrenHandler struct {
	db *sqlx.DB
}

func NewChildrenHandler(db *sqlx.DB) *ChildrenHandler {
	return &ChildrenHandler{db: db}
}

func (h *ChildrenHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())

	// Get accessible child IDs for this user (admins get all)
	accessibleIDs, err := models.GetAccessibleChildIDs(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to check access")
		return
	}

	allChildren, err := models.ListChildren(h.db)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to list children")
		return
	}

	// Filter to only accessible children
	idSet := make(map[int]bool, len(accessibleIDs))
	for _, id := range accessibleIDs {
		idSet[id] = true
	}

	var children []models.Child
	for _, c := range allChildren {
		if idSet[c.ID] {
			children = append(children, c)
		}
	}
	if children == nil {
		children = []models.Child{}
	}

	pagination.WriteJSON(w, http.StatusOK, pagination.Response{
		Count:   len(children),
		Results: children,
	})
}

func (h *ChildrenHandler) Create(w http.ResponseWriter, r *http.Request) {
	var child models.Child
	if err := json.NewDecoder(r.Body).Decode(&child); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if child.FirstName == "" {
		pagination.WriteError(w, http.StatusBadRequest, "first_name is required")
		return
	}
	if child.BirthDate == "" {
		pagination.WriteError(w, http.StatusBadRequest, "birth_date is required")
		return
	}
	// The picture is set by uploading one, never by naming a file.
	child.Picture = ""

	if err := models.CreateChild(h.db, &child); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to create child")
		return
	}
	pagination.WriteJSON(w, http.StatusCreated, child)
}

func (h *ChildrenHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	allowed := map[string]string{
		"first_name": "first_name",
		"last_name":  "last_name",
		"birth_date": "birth_date",
		"sex":        "sex",
	}

	updates := filterAllowed(body, allowed)
	if len(updates) == 0 {
		pagination.WriteError(w, http.StatusBadRequest, "no valid fields to update")
		return
	}

	child, err := models.UpdateChild(h.db, id, updates)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update child")
		return
	}
	pagination.WriteJSON(w, http.StatusOK, child)
}

func filterAllowed(body map[string]any, allowed map[string]string) map[string]any {
	updates := make(map[string]any)
	for jsonField, dbField := range allowed {
		if v, ok := body[jsonField]; ok {
			updates[dbField] = v
		}
	}
	return updates
}

func validPausedSeconds(body map[string]any) bool {
	v, ok := body["paused_seconds"]
	if !ok {
		return true
	}
	seconds, ok := v.(float64)
	return ok && seconds >= 0 && seconds == math.Trunc(seconds)
}

// pausedUntil sums the pause time that falls before end. An open pause runs
// until end; pauses starting after end are ignored.
func pausedUntil(pauses []models.TimerPause, end time.Time) time.Duration {
	var paused time.Duration
	for _, pause := range pauses {
		if pause.Start == nil || pause.Start.After(end) {
			continue
		}
		pauseEnd := end
		if pause.End != nil && pause.End.Before(end) {
			pauseEnd = *pause.End
		}
		paused += pauseEnd.Sub(*pause.Start)
	}
	return paused
}

// resolveEntryTimes derives start/end for a duration-style entry (feeding,
// sleep, tummy time). When timerID is set the timer's start anchors the
// entry, endStr (or "now" when empty) closes it, the time the timer spent
// paused before that end is returned as pausedSeconds (the entry stores it so
// the generated duration excludes it while end_time stays the real end), and
// the timer is consumed; otherwise the caller's startStr/endStr are parsed as
// the API's tz-naive "2006-01-02T15:04:05" UTC layout. On any error it writes
// the response itself and returns ok=false; the caller should just `return`.
//
// childID is the child the entry is for. The timer has to be that child's:
// the caller has shown it may write to childID, which says nothing about a
// timer running for someone else.
func resolveEntryTimes(w http.ResponseWriter, db *sqlx.DB, childID int, timerID *int, startStr, endStr string) (start, end time.Time, pausedSeconds int, resolvedTimer *int, ok bool) {
	if timerID != nil {
		timer, err := models.GetTimer(db, *timerID)
		// Another child's timer is answered like one that does not exist,
		// so that ids cannot be probed.
		if err != nil || timer.ChildID != childID {
			pagination.WriteError(w, http.StatusBadRequest, "timer not found")
			return
		}

		end = time.Now()
		if endStr != "" {
			end, err = time.Parse("2006-01-02T15:04:05", endStr)
			if err != nil {
				pagination.WriteError(w, http.StatusBadRequest, "invalid end time")
				return
			}
			// Allow a minute of client clock skew before rejecting a future end.
			if end.After(time.Now().Add(time.Minute)) {
				pagination.WriteError(w, http.StatusBadRequest, "end time is in the future")
				return
			}
		}
		// The timer start is freely editable, so it can land in the future;
		// refuse rather than persist an inverted row.
		if end.Before(timer.Start) {
			pagination.WriteError(w, http.StatusBadRequest, "timer start is later than its end")
			return
		}
		pausedSeconds = int(pausedUntil(timer.Pauses, end) / time.Second)

		// Timer cleanup is best-effort — the entry has already been logically
		// derived from the timer, so we don't roll back on a stale timer row.
		// But we *do* log it: a silent failure leaves a zombie timer in the
		// UI with no signal to operators that anything went wrong.
		if err := models.DeleteTimer(db, *timerID); err != nil {
			slog.Warn("timer cleanup failed after entry creation", "timer_id", *timerID, "error", err)
		}
		return timer.Start, end, pausedSeconds, timerID, true
	}
	var err error
	start, err = time.Parse("2006-01-02T15:04:05", startStr)
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid start time")
		return
	}
	end, err = time.Parse("2006-01-02T15:04:05", endStr)
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid end time")
		return
	}
	ok = true
	return
}
