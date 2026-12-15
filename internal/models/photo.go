package models

import (
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

type Photo struct {
	ID        int       `db:"id" json:"id"`
	Filename  string    `db:"filename" json:"filename"`
	Caption   string    `db:"caption" json:"caption"`
	Date      string    `db:"date" json:"date"`
	CreatedAt time.Time `db:"created_at" json:"-"`
}

// AddGalleryPhoto records a file as a gallery photo tagged with one child.
// Row and tag are written together: a gallery photo without a tag would be
// shared with everyone.
func AddGalleryPhoto(db *sqlx.DB, p *Photo, childID int) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	err = tx.QueryRowx(
		`INSERT INTO photos (filename, caption, date)
		 VALUES ($1, $2, $3) RETURNING *`,
		p.Filename, p.Caption, p.Date,
	).StructScan(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		`INSERT INTO photo_children (photo_filename, child_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		p.Filename, childID,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func UpdatePhoto(db *sqlx.DB, id int, updates map[string]any) (*Photo, error) {
	query, args := buildUpdateQuery("photos", id, updates)
	var p Photo
	err := db.QueryRowx(query, args...).StructScan(&p)
	return &p, err
}

// DeletePhoto deletes a gallery photo's row together with its tags.
func DeletePhoto(db *sqlx.DB, id int) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var filename string
	err = tx.Get(&filename, `DELETE FROM photos WHERE id = $1 RETURNING filename`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// The other gallery rows of the same file, if any, keep its tags.
	_, err = tx.Exec(`
		DELETE FROM photo_children
		WHERE photo_filename = $1
		  AND NOT EXISTS (SELECT 1 FROM photos WHERE filename = $1)`, filename)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// RetagPhoto adds and removes child tags of a photo in one step.
func RetagPhoto(db *sqlx.DB, filename string, add, remove []int) error {
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if len(remove) > 0 {
		query, args, err := sqlx.In(
			`DELETE FROM photo_children WHERE photo_filename = ? AND child_id IN (?)`, filename, remove)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(tx.Rebind(query), args...); err != nil {
			return err
		}
	}
	for _, childID := range add {
		_, err := tx.Exec(
			`INSERT INTO photo_children (photo_filename, child_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			filename, childID)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func GetPhoto(db *sqlx.DB, id int) (*Photo, error) {
	var p Photo
	err := db.Get(&p, `SELECT * FROM photos WHERE id = $1`, id)
	return &p, err
}
