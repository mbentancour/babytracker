package handlers

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

// csvSafe prevents CSV injection by prefixing formula-starting characters.
func csvSafe(s string) string {
	if len(s) > 0 {
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r', '\n':
			return "'" + s
		}
	}
	return s
}

type ExportHandler struct {
	db *sqlx.DB
}

func NewExportHandler(db *sqlx.DB) *ExportHandler {
	return &ExportHandler{db: db}
}

// exportSection is one kind of entry an export can hold.
type exportSection struct {
	kind  string // the ?type= value that selects it
	title string // its heading in an export of everything
	table string // decides the feature that gates it
	write func(*ExportHandler, *csv.Writer, int) error
}

// exportSections lists the kinds in the order an export of everything has them.
var exportSections = []exportSection{
	{"feedings", "FEEDINGS", "feedings", (*ExportHandler).exportFeedings},
	{"sleep", "SLEEP", "sleep", (*ExportHandler).exportSleep},
	{"changes", "DIAPER CHANGES", "changes", (*ExportHandler).exportChanges},
	{"tummy_times", "TUMMY TIME", "tummy_times", (*ExportHandler).exportTummyTimes},
	{"temperature", "TEMPERATURE", "temperature", (*ExportHandler).exportTemperature},
	{"weight", "WEIGHT", "weight", (*ExportHandler).exportWeight},
	{"height", "HEIGHT", "height", (*ExportHandler).exportHeight},
	{"head_circumference", "HEAD CIRCUMFERENCE", "head_circumference", (*ExportHandler).exportHeadCircumference},
	{"pumping", "PUMPING", "pumping", (*ExportHandler).exportPumping},
	{"milk_waste", "UNEATEN MILK", "milk_waste", (*ExportHandler).exportMilkWaste},
	{"medications", "MEDICATIONS", "medications", (*ExportHandler).exportMedications},
	{"milestones", "MILESTONES", "milestones", (*ExportHandler).exportMilestones},
}

func (h *ExportHandler) ExportCSV(w http.ResponseWriter, r *http.Request) {
	childIDStr := r.URL.Query().Get("child")
	if childIDStr == "" {
		pagination.WriteError(w, http.StatusBadRequest, "child parameter is required")
		return
	}
	childID, err := strconv.Atoi(childIDStr)
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid child id")
		return
	}

	entityType := r.URL.Query().Get("type")
	if entityType == "" {
		entityType = "all"
	}

	var sections []exportSection
	for _, section := range exportSections {
		if entityType == "all" || entityType == section.kind {
			sections = append(sections, section)
		}
	}
	if len(sections) == 0 {
		pagination.WriteError(w, http.StatusBadRequest, "unknown export type")
		return
	}

	// An export holds what the list endpoints return, so it answers to the
	// same permissions: each kind of entry needs read access to its feature
	// for this child. An export of everything leaves out the kinds the caller
	// may not read.
	userID := middleware.GetUserID(r.Context())
	perms, err := models.LoadPermissions(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		return
	}
	readable := sections[:0]
	for _, section := range sections {
		if feature, ok := models.TableFeature(section.table); ok && perms.Level(childID, feature) != "none" {
			readable = append(readable, section)
		}
	}
	if len(readable) == 0 {
		pagination.WriteError(w, http.StatusForbidden, "access denied")
		return
	}

	child, err := models.GetChild(h.db, childID)
	if err != nil {
		pagination.WriteError(w, http.StatusNotFound, "child not found")
		return
	}

	filename := fmt.Sprintf("babytracker_%s_%s.csv", fileNamePart(child.FirstName), time.Now().Format("2006-01-02"))

	// Build the whole file in memory before touching the response: once a
	// header or a flushed row has gone out, a later query error can no longer
	// be reported as a clean error status.
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	var exportErr error
	for i, section := range readable {
		if entityType == "all" {
			if i > 0 {
				writer.Write([]string{""})
			}
			writer.Write([]string{"--- " + section.title + " ---"})
		}
		if exportErr = section.write(h, writer, childID); exportErr != nil {
			break
		}
	}
	if exportErr == nil {
		writer.Flush()
		exportErr = writer.Error()
	}
	if exportErr != nil {
		slog.Error("export failed", "type", entityType, "child_id", childID, "error", exportErr)
		pagination.WriteError(w, http.StatusInternalServerError, "export failed")
		return
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Write(buf.Bytes())
}

// fileNamePart turns a name somebody typed into part of a download's file
// name: letters, digits, "-" and "_" stay, anything else becomes "_": a
// quote would otherwise end the header's file name early, and a slash or a
// control character has no place in one.
func fileNamePart(name string) string {
	part := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
	if strings.Trim(part, "_") == "" {
		return "child"
	}
	return part
}

func (h *ExportHandler) exportFeedings(w *csv.Writer, childID int) error {
	// The two sides of a feed on both breasts come last, so the columns that
	// were already there keep their places.
	w.Write([]string{"Type", "Start", "End", "Method", "Amount", "Duration", "Notes", "Left Duration", "Right Duration"})
	var rows []models.Feeding
	if err := h.db.Select(&rows, `SELECT * FROM feedings WHERE child_id = $1 ORDER BY start_time DESC`, childID); err != nil {
		return fmt.Errorf("query feedings: %w", err)
	}
	for _, r := range rows {
		amount := ""
		if r.Amount != nil {
			amount = fmt.Sprintf("%.1f", *r.Amount)
		}
		dur := ""
		if r.Duration != nil {
			dur = *r.Duration
		}
		w.Write([]string{
			r.Type, r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339), r.Method, amount, dur, csvSafe(r.Notes),
			csvSeconds(r.LeftSeconds), csvSeconds(r.RightSeconds),
		})
	}
	return nil
}

func (h *ExportHandler) exportSleep(w *csv.Writer, childID int) error {
	w.Write([]string{"Start", "End", "Duration", "Nap", "Notes"})
	var rows []models.Sleep
	if err := h.db.Select(&rows, `SELECT * FROM sleep WHERE child_id = $1 ORDER BY start_time DESC`, childID); err != nil {
		return fmt.Errorf("query sleep: %w", err)
	}
	for _, r := range rows {
		dur := ""
		if r.Duration != nil {
			dur = *r.Duration
		}
		w.Write([]string{r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339), dur, fmt.Sprintf("%t", r.Nap), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportChanges(w *csv.Writer, childID int) error {
	w.Write([]string{"Time", "Wet", "Solid", "Color", "Notes"})
	var rows []models.Change
	if err := h.db.Select(&rows, `SELECT * FROM changes WHERE child_id = $1 ORDER BY time DESC`, childID); err != nil {
		return fmt.Errorf("query changes: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Time.Format(time.RFC3339), fmt.Sprintf("%t", r.Wet), fmt.Sprintf("%t", r.Solid), r.Color, csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportTummyTimes(w *csv.Writer, childID int) error {
	w.Write([]string{"Start", "End", "Duration", "Milestone", "Notes"})
	var rows []models.TummyTime
	if err := h.db.Select(&rows, `SELECT * FROM tummy_times WHERE child_id = $1 ORDER BY start_time DESC`, childID); err != nil {
		return fmt.Errorf("query tummy times: %w", err)
	}
	for _, r := range rows {
		dur := ""
		if r.Duration != nil {
			dur = *r.Duration
		}
		w.Write([]string{r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339), dur, csvSafe(r.Milestone), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportTemperature(w *csv.Writer, childID int) error {
	w.Write([]string{"Time", "Temperature", "Notes"})
	var rows []models.Temperature
	if err := h.db.Select(&rows, `SELECT * FROM temperature WHERE child_id = $1 ORDER BY time DESC`, childID); err != nil {
		return fmt.Errorf("query temperature: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Time.Format(time.RFC3339), fmt.Sprintf("%.1f", r.Temperature), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportWeight(w *csv.Writer, childID int) error {
	w.Write([]string{"Date", "Weight", "Notes"})
	var rows []models.Weight
	if err := h.db.Select(&rows, `SELECT * FROM weight WHERE child_id = $1 ORDER BY date DESC`, childID); err != nil {
		return fmt.Errorf("query weight: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Date, fmt.Sprintf("%.2f", r.Weight), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportHeight(w *csv.Writer, childID int) error {
	w.Write([]string{"Date", "Height", "Notes"})
	var rows []models.Height
	if err := h.db.Select(&rows, `SELECT * FROM height WHERE child_id = $1 ORDER BY date DESC`, childID); err != nil {
		return fmt.Errorf("query height: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Date, fmt.Sprintf("%.1f", r.Height), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportHeadCircumference(w *csv.Writer, childID int) error {
	w.Write([]string{"Date", "Head Circumference", "Notes"})
	var rows []models.HeadCircumference
	if err := h.db.Select(&rows, `SELECT * FROM head_circumference WHERE child_id = $1 ORDER BY date DESC`, childID); err != nil {
		return fmt.Errorf("query head circumference: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Date, fmt.Sprintf("%.1f", r.HeadCircumference), csvSafe(r.Notes)})
	}
	return nil
}

// Pumping and uneaten milk are exported together with the bottle feeds above
// because those three are what the milk-stock balance is computed from —
// exporting one without the others leaves the figure unreconstructable.
func (h *ExportHandler) exportPumping(w *csv.Writer, childID int) error {
	w.Write([]string{"Start", "End", "Amount", "Duration", "Left Amount", "Right Amount"})
	var rows []models.Pumping
	if err := h.db.Select(&rows, `SELECT * FROM pumping WHERE child_id = $1 ORDER BY start_time DESC`, childID); err != nil {
		return fmt.Errorf("query pumping: %w", err)
	}
	for _, r := range rows {
		dur := ""
		if r.Duration != nil {
			dur = *r.Duration
		}
		w.Write([]string{
			r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339), csvAmount(r.Amount), dur,
			csvAmount(r.AmountLeft), csvAmount(r.AmountRight),
		})
	}
	return nil
}

// csvAmount writes an optional volume the way the Amount columns do, and
// nothing at all for one that was not recorded.
func csvAmount(v *float64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%.1f", *v)
}

// csvSeconds writes an optional length as HH:MM:SS, the way the Duration
// column reads.
func csvSeconds(v *int) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%02d:%02d:%02d", *v/3600, *v%3600/60, *v%60)
}

func (h *ExportHandler) exportMilkWaste(w *csv.Writer, childID int) error {
	w.Write([]string{"Time", "Amount", "Notes"})
	var rows []models.MilkWaste
	if err := h.db.Select(&rows, `SELECT * FROM milk_waste WHERE child_id = $1 ORDER BY time DESC`, childID); err != nil {
		return fmt.Errorf("query milk waste: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Time.Format(time.RFC3339), fmt.Sprintf("%.1f", r.Amount), csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportMedications(w *csv.Writer, childID int) error {
	w.Write([]string{"Time", "Name", "Dosage", "Unit", "Notes"})
	var rows []models.Medication
	if err := h.db.Select(&rows, `SELECT * FROM medications WHERE child_id = $1 ORDER BY time DESC`, childID); err != nil {
		return fmt.Errorf("query medications: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Time.Format(time.RFC3339), csvSafe(r.Name), csvSafe(r.Dosage), r.DosageUnit, csvSafe(r.Notes)})
	}
	return nil
}

func (h *ExportHandler) exportMilestones(w *csv.Writer, childID int) error {
	w.Write([]string{"Date", "Title", "Category", "Description"})
	var rows []models.Milestone
	if err := h.db.Select(&rows, `SELECT * FROM milestones WHERE child_id = $1 ORDER BY date DESC`, childID); err != nil {
		return fmt.Errorf("query milestones: %w", err)
	}
	for _, r := range rows {
		w.Write([]string{r.Date, csvSafe(r.Title), r.Category, csvSafe(r.Description)})
	}
	return nil
}
