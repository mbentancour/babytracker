package handlers

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type GenericDeleteHandler struct {
	db  *sqlx.DB
	cfg *config.Config
}

func NewGenericDeleteHandler(db *sqlx.DB, cfg *config.Config) *GenericDeleteHandler {
	return &GenericDeleteHandler{db: db, cfg: cfg}
}

func (h *GenericDeleteHandler) deleteEntity(table string) http.HandlerFunc {
	hasPhoto := models.HasPhotoColumn(table)
	isChild := table == "children"

	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(chi.URLParam(r, "id"))
		if err != nil {
			pagination.WriteError(w, http.StatusBadRequest, "invalid id")
			return
		}

		// Children are admin-managed — RBAC middleware already gates writes
		// to /api/children/ to admins only. Every other table is child-owned
		// and needs per-record ownership enforcement to close the IDOR where
		// a non-admin could target an arbitrary record id.
		if !isChild {
			if !ensureWritable(w, r, h.db, table, id) {
				return
			}
		}

		// The photo files the record leaves behind. They are removed once
		// the record is gone, and only if nothing else still uses them: a
		// file left behind without an owner would be nobody's to manage.
		var photos []string
		if isChild {
			photos, err = models.DeleteChild(h.db, id)
		} else {
			if hasPhoto {
				var photo string
				h.db.Get(&photo, fmt.Sprintf("SELECT COALESCE(photo, '') FROM %s WHERE id = $1", table), id)
				photos = []string{photo}
			}
			err = models.DeleteEntity(h.db, table, id)
		}
		if err != nil {
			pagination.WriteError(w, http.StatusInternalServerError, "failed to delete")
			return
		}
		for _, photo := range photos {
			discardPhoto(h.db, h.cfg.PhotosDir(), photo, false)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *GenericDeleteHandler) DeleteFeeding() http.HandlerFunc     { return h.deleteEntity("feedings") }
func (h *GenericDeleteHandler) DeleteSleep() http.HandlerFunc       { return h.deleteEntity("sleep") }
func (h *GenericDeleteHandler) DeleteChange() http.HandlerFunc      { return h.deleteEntity("changes") }
func (h *GenericDeleteHandler) DeleteTummyTime() http.HandlerFunc   { return h.deleteEntity("tummy_times") }
func (h *GenericDeleteHandler) DeleteTemperature() http.HandlerFunc { return h.deleteEntity("temperature") }
func (h *GenericDeleteHandler) DeleteWeight() http.HandlerFunc      { return h.deleteEntity("weight") }
func (h *GenericDeleteHandler) DeleteHeight() http.HandlerFunc      { return h.deleteEntity("height") }
func (h *GenericDeleteHandler) DeletePumping() http.HandlerFunc     { return h.deleteEntity("pumping") }
func (h *GenericDeleteHandler) DeleteMilkWaste() http.HandlerFunc   { return h.deleteEntity("milk_waste") }
func (h *GenericDeleteHandler) DeleteNote() http.HandlerFunc        { return h.deleteEntity("notes") }
func (h *GenericDeleteHandler) DeleteChild() http.HandlerFunc       { return h.deleteEntity("children") }

func (h *GenericDeleteHandler) DeleteBMI() http.HandlerFunc        { return h.deleteEntity("bmi") }
func (h *GenericDeleteHandler) DeleteMedication() http.HandlerFunc { return h.deleteEntity("medications") }
func (h *GenericDeleteHandler) DeleteMilestone() http.HandlerFunc  { return h.deleteEntity("milestones") }
func (h *GenericDeleteHandler) DeleteHeadCircumference() http.HandlerFunc {
	return h.deleteEntity("head_circumference")
}
