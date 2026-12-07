package reports

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/store"
)

// MaxSaved is the most reports an instance saves.
const MaxSaved = 500

var (
	// ErrNoReport means no report the user may see has the id.
	ErrNoReport = errors.New("reports: no such report")
	// ErrNotEditable means only the author, or an admin when the report
	// is shared, may change it.
	ErrNotEditable = errors.New("reports: only the author or an admin may change a shared report")
	// ErrFull means the instance holds MaxSaved reports.
	ErrFull = fmt.Errorf("reports: this instance holds %d saved reports, the most it keeps; delete one first", MaxSaved)
)

// InvalidSaved says why a report cannot be saved.
type InvalidSaved string

func (e InvalidSaved) Error() string { return string(e) }

// Saved is a saved report: its definition is the JSON the API takes.
type Saved = store.GetSavedReportRow

// checkSaved validates the name and the description of a saved report,
// then its definition with check.
func checkSaved(name, description string, definition []byte, check func([]byte) error) error {
	if strings.TrimSpace(name) == "" || len(name) > 100 {
		return InvalidSaved("name must hold 1 to 100 characters")
	}
	if len(description) > 500 {
		return InvalidSaved("description holds at most 500 characters")
	}
	return check(definition)
}

// Editable says whether user may change and delete r: its author, or an
// admin when it is shared.
func Editable(user store.User, r Saved) bool {
	return user.ID.Valid && (r.CreatedBy == user.ID || (r.Shared && auth.Admin(user)))
}

// ListSaved answers the shared reports and user's own, by name.
func ListSaved(ctx context.Context, db store.DBTX, user store.User) ([]Saved, error) {
	rows, err := store.New(db).ListSavedReports(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("reports: list saved: %w", err)
	}
	out := make([]Saved, 0, len(rows))
	for _, r := range rows {
		out = append(out, Saved(r))
	}
	return out, nil
}

// GetSaved reads the report id that user may see: their own, or a shared
// one.
func GetSaved(ctx context.Context, db store.DBTX, id string, user store.User) (Saved, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Saved{}, ErrNoReport
	}
	r, err := store.New(db).GetSavedReport(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !r.Shared && (!user.ID.Valid || r.CreatedBy != user.ID) {
		return Saved{}, ErrNoReport
	}
	if err != nil {
		return Saved{}, fmt.Errorf("reports: saved: %w", err)
	}
	return r, nil
}

// Save saves a report of user's, shared with everyone when shared; check
// validates its definition.
func Save(ctx context.Context, db store.DBTX, user store.User, name, description string, definition []byte, shared bool, check func([]byte) error, now time.Time) (Saved, error) {
	if err := checkSaved(name, description, definition, check); err != nil {
		return Saved{}, err
	}
	q := store.New(db)
	n, err := q.CountSavedReports(ctx)
	if err != nil {
		return Saved{}, fmt.Errorf("reports: save: %w", err)
	}
	if n >= MaxSaved {
		return Saved{}, ErrFull
	}
	id, err := q.InsertSavedReport(ctx, store.InsertSavedReportParams{
		Name: name, Description: description, Definition: definition, CreatedBy: user.ID, Shared: shared, At: store.Time(now),
	})
	if err != nil {
		return Saved{}, fmt.Errorf("reports: save: %w", err)
	}
	return GetSaved(ctx, db, id.String(), user)
}

// editable reads the report id that user may change.
func editable(ctx context.Context, db store.DBTX, id string, user store.User) (Saved, error) {
	r, err := GetSaved(ctx, db, id, user)
	if err != nil {
		return r, err
	}
	if !Editable(user, r) {
		return r, ErrNotEditable
	}
	return r, nil
}

// Change is what an update of a saved report sets; nil keeps a field.
type Change struct {
	Name, Description *string
	Definition        []byte
	Shared            *bool
}

// Update changes the fields of the report id that change sets, as user,
// who must be allowed to change it; check validates the definition.
func Update(ctx context.Context, db store.DBTX, id string, user store.User, change Change, check func([]byte) error, now time.Time) (Saved, error) {
	r, err := editable(ctx, db, id, user)
	if err != nil {
		return Saved{}, err
	}
	if change.Name != nil {
		r.Name = *change.Name
	}
	if change.Description != nil {
		r.Description = *change.Description
	}
	if change.Definition != nil {
		r.Definition = change.Definition
	}
	if change.Shared != nil {
		r.Shared = *change.Shared
	}
	if err := checkSaved(r.Name, r.Description, r.Definition, check); err != nil {
		return Saved{}, err
	}
	if err := store.New(db).UpdateSavedReport(ctx, store.UpdateSavedReportParams{
		ID: r.ID, Name: r.Name, Description: r.Description, Definition: r.Definition, Shared: r.Shared, At: store.Time(now),
	}); err != nil {
		return Saved{}, fmt.Errorf("reports: update: %w", err)
	}
	return GetSaved(ctx, db, id, user)
}

// Delete deletes the report id, as user, who must be allowed to change it.
func Delete(ctx context.Context, db store.DBTX, id string, user store.User) error {
	r, err := editable(ctx, db, id, user)
	if err != nil {
		return err
	}
	if err := store.New(db).DeleteSavedReport(ctx, r.ID); err != nil {
		return fmt.Errorf("reports: delete: %w", err)
	}
	return nil
}
