package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	mrand "math/rand/v2"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound       = errors.New("no encontrado")
	ErrAlreadyClaimed = errors.New("ya apartado")
	ErrAlreadyDrawn   = errors.New("el sorteo ya se realizó")
	ErrTooFew         = errors.New("se necesitan al menos 3 participantes")
	ErrDuplicate      = errors.New("duplicado")
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
  id            INTEGER PRIMARY KEY,
  name          TEXT NOT NULL,
  budget        TEXT NOT NULL DEFAULT '',
  exchange_date TEXT NOT NULL DEFAULT '',
  admin_token   TEXT NOT NULL UNIQUE,
  drawn_at      TEXT,
  created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now'))
);
CREATE TABLE IF NOT EXISTS participants (
  id         INTEGER PRIMARY KEY,
  event_id   INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  token      TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now')),
  UNIQUE (event_id, name)
);
-- Pares que no pueden tocarse entre sí (parejas, etc.). Simétrico: a_id < b_id.
CREATE TABLE IF NOT EXISTS exclusions (
  event_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
  a_id     INTEGER NOT NULL REFERENCES participants(id) ON DELETE CASCADE,
  b_id     INTEGER NOT NULL REFERENCES participants(id) ON DELETE CASCADE,
  PRIMARY KEY (a_id, b_id),
  CHECK (a_id < b_id)
);
CREATE TABLE IF NOT EXISTS assignments (
  event_id    INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
  giver_id    INTEGER NOT NULL UNIQUE REFERENCES participants(id) ON DELETE CASCADE,
  receiver_id INTEGER NOT NULL UNIQUE REFERENCES participants(id) ON DELETE CASCADE,
  CHECK (giver_id <> receiver_id)
);
CREATE TABLE IF NOT EXISTS wish_items (
  id         INTEGER PRIMARY KEY,
  owner_id   INTEGER NOT NULL REFERENCES participants(id) ON DELETE CASCADE,
  title      TEXT NOT NULL,
  url        TEXT NOT NULL DEFAULT '',
  price      TEXT NOT NULL DEFAULT '',
  notes      TEXT NOT NULL DEFAULT '',
  deleted_at TEXT,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now'))
);
CREATE INDEX IF NOT EXISTS wish_items_owner ON wish_items(owner_id);
-- Un item sólo puede apartarlo una persona.
CREATE TABLE IF NOT EXISTS claims (
  item_id    INTEGER PRIMARY KEY REFERENCES wish_items(id) ON DELETE CASCADE,
  claimer_id INTEGER NOT NULL REFERENCES participants(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f','now'))
);
CREATE INDEX IF NOT EXISTS claims_claimer ON claims(claimer_id);
`

const now = `strftime('%Y-%m-%d %H:%M:%f','now')`

type Store struct{ db *sql.DB }

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite + volumen familiar: serializar escrituras evita SQLITE_BUSY.
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func newToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---------- Eventos y participantes ----------

type Event struct {
	ID                             int64
	Name, Budget, Date, AdminToken string
	Drawn                          bool
}

type Participant struct {
	ID, EventID int64
	Name, Token string
}

func (s *Store) CreateEvent(ctx context.Context, name, budget, date string) (Event, error) {
	e := Event{Name: name, Budget: budget, Date: date, AdminToken: newToken()}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO events(name, budget, exchange_date, admin_token) VALUES (?,?,?,?)`,
		name, budget, date, e.AdminToken)
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

const eventCols = `e.id, e.name, e.budget, e.exchange_date, e.admin_token, e.drawn_at IS NOT NULL`

func scanEvent(row interface{ Scan(...any) error }, extra ...any) (Event, error) {
	var e Event
	err := row.Scan(append([]any{&e.ID, &e.Name, &e.Budget, &e.Date, &e.AdminToken, &e.Drawn}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return e, err
}

func (s *Store) EventByAdminToken(ctx context.Context, token string) (Event, error) {
	return scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM events e WHERE e.admin_token = ?`, token))
}

func (s *Store) ParticipantByToken(ctx context.Context, token string) (Participant, Event, error) {
	p := Participant{Token: token}
	e, err := scanEvent(s.db.QueryRowContext(ctx,
		`SELECT `+eventCols+`, p.id, p.name FROM participants p JOIN events e ON e.id = p.event_id WHERE p.token = ?`, token),
		&p.ID, &p.Name)
	p.EventID = e.ID
	return p, e, err
}

func (s *Store) Participant(ctx context.Context, eventID, id int64) (Participant, error) {
	p := Participant{ID: id, EventID: eventID}
	err := s.db.QueryRowContext(ctx, `SELECT name, token FROM participants WHERE id = ? AND event_id = ?`, id, eventID).
		Scan(&p.Name, &p.Token)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

func (s *Store) Participants(ctx context.Context, eventID int64) ([]Participant, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, token FROM participants WHERE event_id = ? ORDER BY name COLLATE NOCASE`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Participant
	for rows.Next() {
		p := Participant{EventID: eventID}
		if err := rows.Scan(&p.ID, &p.Name, &p.Token); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) AddParticipant(ctx context.Context, eventID int64, name string) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO participants(event_id, name, token)
		SELECT id, ?2, ?3 FROM events WHERE id = ?1 AND drawn_at IS NULL
		ON CONFLICT(event_id, name) DO NOTHING`, eventID, name, newToken())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if s.isDrawn(ctx, eventID) {
			return ErrAlreadyDrawn
		}
		return ErrDuplicate
	}
	return nil
}

func (s *Store) RemoveParticipant(ctx context.Context, eventID, id int64) error {
	if s.isDrawn(ctx, eventID) {
		return ErrAlreadyDrawn
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM participants WHERE id = ? AND event_id = ?`, id, eventID)
	return err
}

func (s *Store) isDrawn(ctx context.Context, eventID int64) bool {
	var drawn bool
	_ = s.db.QueryRowContext(ctx, `SELECT drawn_at IS NOT NULL FROM events WHERE id = ?`, eventID).Scan(&drawn)
	return drawn
}

// ---------- Exclusiones y sorteo ----------

type Exclusion struct {
	AID, BID     int64
	AName, BName string
}

func (s *Store) Exclusions(ctx context.Context, eventID int64) ([]Exclusion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.a_id, x.b_id, a.name, b.name FROM exclusions x
		JOIN participants a ON a.id = x.a_id JOIN participants b ON b.id = x.b_id
		WHERE x.event_id = ? ORDER BY a.name, b.name`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Exclusion
	for rows.Next() {
		var x Exclusion
		if err := rows.Scan(&x.AID, &x.BID, &x.AName, &x.BName); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) AddExclusion(ctx context.Context, eventID, a, b int64) error {
	if a == b {
		return ErrDuplicate
	}
	if a > b {
		a, b = b, a
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO exclusions(event_id, a_id, b_id)
		SELECT ?1, ?2, ?3 WHERE
		  (SELECT COUNT(*) FROM participants WHERE event_id = ?1 AND id IN (?2, ?3)) = 2
		ON CONFLICT DO NOTHING`, eventID, a, b)
	return err
}

func (s *Store) RemoveExclusion(ctx context.Context, eventID, a, b int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM exclusions WHERE event_id = ? AND a_id = ? AND b_id = ?`, eventID, a, b)
	return err
}

func (s *Store) Draw(ctx context.Context, eventID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var drawn bool
	if err := tx.QueryRowContext(ctx, `SELECT drawn_at IS NOT NULL FROM events WHERE id = ?`, eventID).Scan(&drawn); err != nil {
		return err
	}
	if drawn {
		return ErrAlreadyDrawn
	}

	var ids []int64
	rows, err := tx.QueryContext(ctx, `SELECT id FROM participants WHERE event_id = ?`, eventID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) < 3 {
		return ErrTooFew
	}

	excl := map[[2]int64]bool{}
	rows, err = tx.QueryContext(ctx, `SELECT a_id, b_id FROM exclusions WHERE event_id = ?`, eventID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a, b int64
		rows.Scan(&a, &b)
		excl[[2]int64{a, b}] = true
	}
	rows.Close()

	pairs, err := Draw(ids, func(a, b int64) bool {
		if a > b {
			a, b = b, a
		}
		return excl[[2]int64{a, b}]
	}, mrand.New(mrand.NewChaCha8(seed())))
	if err != nil {
		return err
	}
	for g, r := range pairs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO assignments(event_id, giver_id, receiver_id) VALUES (?,?,?)`, eventID, g, r); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE events SET drawn_at = `+now+` WHERE id = ?`, eventID); err != nil {
		return err
	}
	return tx.Commit()
}

func seed() (s [32]byte) {
	rand.Read(s[:])
	return
}

func (s *Store) Undraw(ctx context.Context, eventID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tx.ExecContext(ctx, `DELETE FROM assignments WHERE event_id = ?`, eventID)
	tx.ExecContext(ctx, `UPDATE events SET drawn_at = NULL WHERE id = ?`, eventID)
	return tx.Commit()
}

// ReceiverOf devuelve a quién le regala giver. nil si aún no hay sorteo.
func (s *Store) ReceiverOf(ctx context.Context, giverID int64) (*Participant, error) {
	var p Participant
	err := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.event_id, p.name FROM assignments a JOIN participants p ON p.id = a.receiver_id
		WHERE a.giver_id = ?`, giverID).Scan(&p.ID, &p.EventID, &p.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// ---------- Listas de deseos ----------

type ClaimStatus int

const (
	ClaimHidden  ClaimStatus = iota // libre, o el viewer es el dueño (no debe saberlo)
	ClaimByOther                    // apartado por alguien (anónimo)
	ClaimByMe                       // apartado por el viewer
)

type ItemView struct {
	ID                       int64
	Title, URL, Price, Notes string
	Status                   ClaimStatus
	Deleted                  bool // el dueño lo quitó; sólo lo ve quien lo había apartado
	EditedAfterClaim         bool // el dueño lo cambió después de que el viewer lo apartó
}

func (i ItemView) Free() bool    { return i.Status == ClaimHidden }
func (i ItemView) ByMe() bool    { return i.Status == ClaimByMe }
func (i ItemView) ByOther() bool { return i.Status == ClaimByOther }

// ListItems es la ÚNICA lectura de una lista de deseos, y aplica la regla central:
//   - el dueño nunca recibe información de claims sobre sus propios items;
//   - los demás ven si está apartado, pero nunca por quién (si no, se deduce el sorteo);
//   - quien apartó un item que luego se borró lo sigue viendo, marcado como borrado.
func (s *Store) ListItems(ctx context.Context, viewerID, ownerID int64) ([]ItemView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT w.id, w.title, w.url, w.price, w.notes,
		  CASE
		    WHEN w.owner_id = ?1         THEN 0
		    WHEN c.claimer_id IS NULL    THEN 0
		    WHEN c.claimer_id = ?1       THEN 2
		    ELSE 1
		  END,
		  w.deleted_at IS NOT NULL,
		  COALESCE(c.claimer_id = ?1 AND w.updated_at > c.created_at, 0)
		FROM wish_items w
		LEFT JOIN claims c ON c.item_id = w.id
		WHERE w.owner_id = ?2
		  AND (w.deleted_at IS NULL OR (c.claimer_id = ?1 AND w.owner_id <> ?1))
		ORDER BY w.created_at, w.id`, viewerID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ItemView
	for rows.Next() {
		var it ItemView
		if err := rows.Scan(&it.ID, &it.Title, &it.URL, &it.Price, &it.Notes, &it.Status, &it.Deleted, &it.EditedAfterClaim); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

type MyClaim struct {
	ItemView
	OwnerID   int64
	OwnerName string
}

func (s *Store) MyClaims(ctx context.Context, viewerID int64) ([]MyClaim, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT w.id, w.title, w.url, w.price, w.deleted_at IS NOT NULL, w.updated_at > c.created_at, p.id, p.name
		FROM claims c
		JOIN wish_items w ON w.id = c.item_id
		JOIN participants p ON p.id = w.owner_id
		WHERE c.claimer_id = ?
		ORDER BY p.name, w.created_at`, viewerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MyClaim
	for rows.Next() {
		m := MyClaim{ItemView: ItemView{Status: ClaimByMe}}
		if err := rows.Scan(&m.ID, &m.Title, &m.URL, &m.Price, &m.Deleted, &m.EditedAfterClaim, &m.OwnerID, &m.OwnerName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) OwnItem(ctx context.Context, ownerID, id int64) (ItemView, error) {
	it := ItemView{ID: id}
	err := s.db.QueryRowContext(ctx,
		`SELECT title, url, price, notes FROM wish_items WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`, id, ownerID).
		Scan(&it.Title, &it.URL, &it.Price, &it.Notes)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return it, err
}

func (s *Store) AddItem(ctx context.Context, ownerID int64, title, url, price, notes string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO wish_items(owner_id, title, url, price, notes) VALUES (?,?,?,?,?)`, ownerID, title, url, price, notes)
	return err
}

func (s *Store) UpdateItem(ctx context.Context, ownerID, id int64, title, url, price, notes string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE wish_items SET title = ?, url = ?, price = ?, notes = ?, updated_at = `+now+`
		WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`, title, url, price, notes, id, ownerID)
	return notFoundIfNone(res, err)
}

// DeleteItem siempre "funciona" para el dueño, esté apartado o no: rechazarlo
// le revelaría que alguien ya lo apartó. Es soft delete para que quien lo
// apartó se entere.
func (s *Store) DeleteItem(ctx context.Context, ownerID, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE wish_items SET deleted_at = `+now+` WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`, id, ownerID)
	return notFoundIfNone(res, err)
}

func (s *Store) Claim(ctx context.Context, viewer Participant, itemID int64) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO claims(item_id, claimer_id)
		SELECT w.id, ?1 FROM wish_items w JOIN participants o ON o.id = w.owner_id
		WHERE w.id = ?2 AND w.deleted_at IS NULL AND w.owner_id <> ?1 AND o.event_id = ?3
		ON CONFLICT(item_id) DO NOTHING`, viewer.ID, itemID, viewer.EventID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists bool
		s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM claims WHERE item_id = ?)`, itemID).Scan(&exists)
		if exists {
			return ErrAlreadyClaimed
		}
		return ErrNotFound
	}
	return nil
}

func (s *Store) Unclaim(ctx context.Context, viewerID, itemID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM claims WHERE item_id = ? AND claimer_id = ?`, itemID, viewerID)
	return notFoundIfNone(res, err)
}

// ItemOwner sirve para redirigir de vuelta a la lista correcta tras un claim.
func (s *Store) ItemOwner(ctx context.Context, itemID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM wish_items WHERE id = ?`, itemID).Scan(&id)
	return id, err
}

func notFoundIfNone(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
